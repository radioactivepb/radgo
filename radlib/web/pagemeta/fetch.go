package pagemeta

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// DefaultMaxBytes is the page read limit, in bytes, when
// Options.MaxBytes is zero (1 MiB). Some sites put hundreds of KiB of
// inline script and style in the head before their metadata.
const DefaultMaxBytes = 1 << 20

// DefaultMaxManifestBytes is how much of a web app manifest Fetch reads
// (256 KiB). A longer manifest is ignored.
const DefaultMaxManifestBytes = 256 << 10

// Options configures Parse and Fetch. A nil *Options means the zero
// value.
type Options struct {
	// MaxBytes caps how much of the page is read, in bytes; reading
	// also stops at the first <body start tag outside a <template>.
	// Zero means DefaultMaxBytes; a negative value means no limit. A
	// page cut off by the limit is not an error.
	MaxBytes int64
	// Encoding is the page's character encoding from the transport
	// layer (the Content-Type charset). Parse uses it; Fetch sets it
	// from the response. Empty means sniff, as web/html does.
	Encoding string

	// Client makes Fetch's requests; nil means http.DefaultClient. Its
	// Timeout and CheckRedirect apply; use ctx to bound the whole call.
	// A server that fetches URLs its users give should set a Client
	// whose dialer refuses private and loopback addresses.
	Client *http.Client
	// UserAgent is sent by Fetch when not empty; otherwise the
	// Client's default is used.
	UserAgent string
	// FollowManifest makes Fetch also read the web app manifest, when
	// the page links one, and append its icons to Page.Icons. Errors
	// reading the manifest are ignored (it is optional metadata), except
	// that a cancelled ctx is returned. The page chooses the manifest
	// URL, so this is a second request to a host the page names: a
	// server that previews untrusted URLs should give Client a dialer
	// that refuses private and loopback addresses (Client is used for
	// redirects too).
	FollowManifest bool
}

func (o *Options) maxBytes() int64 {
	if o == nil || o.MaxBytes == 0 {
		return DefaultMaxBytes
	}
	if o.MaxBytes < 0 {
		return math.MaxInt64
	}
	return o.MaxBytes
}

// Parse reads the head of a page from r and returns its metadata.
// pageURL resolves relative URLs, as for FromDocument (nil is allowed).
// It reads at most Options.MaxBytes and stops at the first <body start
// tag outside a <template>; only read errors are returned.
func Parse(r io.Reader, pageURL *url.URL, opts *Options) (*Page, error) {
	b, err := readHead(r, opts.maxBytes())
	if err != nil {
		return nil, fmt.Errorf("pagemeta: %w", err)
	}
	var hp html.Parser
	if opts != nil {
		hp.Encoding = opts.Encoding
	}
	doc, _ := hp.DecodeAndParse(b)
	return FromDocument(doc, pageURL), nil
}

// readHead reads r until max bytes, EOF or the page's <body start tag
// (which is cut off with what follows).
func readHead(r io.Reader, max int64) ([]byte, error) {
	var buf []byte
	var scan headScanner
	chunk := make([]byte, 32<<10)
	for int64(len(buf)) < max {
		n := len(chunk)
		if rest := max - int64(len(buf)); rest < int64(n) {
			n = int(rest)
		}
		m, err := r.Read(chunk[:n])
		buf = append(buf, chunk[:m]...)
		if i := scan.bodyStart(buf); i >= 0 {
			return buf[:i], nil
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}

// Fetch gets rawURL with an HTTP GET and returns its metadata, as Parse
// does for the response body. Relative URLs resolve against the URL
// after redirects. A user name and password in rawURL are sent to the
// page's server, for the page and a manifest there, and are not in the
// Page. A non-2xx status gives a *StatusError; a response that is not HTML
// gives ErrNotHTML.
func Fetch(ctx context.Context, rawURL string, opts *Options) (*Page, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	resp, err := get(ctx, rawURL, &o, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if ct != "" {
		mt, params, err := mime.ParseMediaType(ct)
		if err == nil && mt != "text/html" && mt != "application/xhtml+xml" {
			return nil, fmt.Errorf("%w (%s)", ErrNotHTML, mt)
		}
		if params["charset"] != "" {
			o.Encoding = params["charset"]
		}
	}
	page, err := Parse(resp.Body, resp.Request.URL, &o)
	if err != nil {
		return nil, err
	}
	if o.FollowManifest && page.Manifest != "" {
		icons, err := fetchManifest(ctx, withUser(page.Manifest, resp.Request.URL), &o)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, ic := range icons {
			if len(page.Icons) >= MaxItems {
				break
			}
			page.Icons = append(page.Icons, ic)
		}
	}
	return page, nil
}

// withUser gives manifest the user name and password of page when it is on
// the same origin, which may ask for them too; the links of a Page have none.
func withUser(manifest string, page *url.URL) string {
	u, err := url.Parse(manifest)
	if err != nil || page.User == nil || u.User != nil {
		return manifest
	}
	if a, b := standardURL(u), standardURL(page); a == nil || b == nil || a.Origin() != b.Origin() {
		return manifest
	}
	u.User = page.User
	return u.String()
}

// StatusError is returned by Fetch for a response status outside 2xx.
type StatusError struct {
	// URL is the URL asked for, with "xxxxx" for a password in it.
	URL        string
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("pagemeta: %s: HTTP status %d", e.URL, e.StatusCode)
}

func get(ctx context.Context, rawURL string, o *Options, accept string) (*http.Response, error) {
	u, err := redact.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("pagemeta: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("pagemeta: unsupported URL scheme %q", u.Scheme)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("pagemeta: %w", err)
	}
	req.Header.Set("Accept", accept)
	if o.UserAgent != "" {
		req.Header.Set("User-Agent", o.UserAgent)
	}
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("pagemeta: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, &StatusError{URL: redact.URL(u.String()), StatusCode: resp.StatusCode}
	}
	return resp, nil
}

func fetchManifest(ctx context.Context, manifestURL string, o *Options) ([]Icon, error) {
	resp, err := get(ctx, manifestURL, o, "application/manifest+json,application/json;q=0.9,*/*;q=0.1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, DefaultMaxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > DefaultMaxManifestBytes {
		return nil, fmt.Errorf("pagemeta: manifest over %d bytes", DefaultMaxManifestBytes)
	}
	return ParseManifest(data, resp.Request.URL)
}

// ParseManifest returns the icons of a web app manifest (the "icons"
// member), with Rel "manifest". Icon URLs resolve against manifestURL,
// as the Web App Manifest specification says (nil keeps them as
// written). At most MaxItems icons are returned. The caller bounds the
// size of data.
//
// As browsers do, it accepts a byte order mark, reads member names
// case-sensitively and ignores what has the wrong type (a number for
// sizes, an entry that is not an object) rather than the whole manifest.
// Only data that is not a JSON object is an error.
//
// Experimental: it returns only the icons; it may come to return a
// manifest with the name and colors too.
func ParseManifest(data []byte, manifestURL *url.URL) ([]Icon, error) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("pagemeta: manifest: %w", err)
	}
	var list []json.RawMessage
	if json.Unmarshal(m["icons"], &list) != nil {
		return nil, nil // no icons, or not a list of them
	}
	c := collector{base: standardURL(manifestURL)}
	var icons []Icon
	for _, raw := range list {
		if len(icons) >= MaxItems {
			break
		}
		var mi map[string]json.RawMessage
		if json.Unmarshal(raw, &mi) != nil {
			continue
		}
		member := func(name string) (s string) {
			if json.Unmarshal(mi[name], &s) != nil {
				return ""
			}
			return s
		}
		u := c.resolveImage(member("src"))
		if u == "" {
			continue
		}
		ic := Icon{URL: u, Rel: "manifest", Type: clean(strings.ToLower(member("type"))), Purpose: clean(strings.ToLower(member("purpose")))}
		ic.Sizes, ic.Scalable = ParseSizes(member("sizes"))
		icons = append(icons, ic)
	}
	return icons, nil
}
