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
	// also stops at the first <body start tag. Zero means
	// DefaultMaxBytes; a negative value means no limit. A page cut off
	// by the limit is not an error.
	MaxBytes int64
	// Encoding is the page's character encoding from the transport
	// layer (the Content-Type charset). Parse uses it; Fetch sets it
	// from the response. Empty means sniff, as web/html does.
	Encoding string

	// Client makes Fetch's requests; nil means http.DefaultClient. Its
	// Timeout and CheckRedirect apply; use ctx to bound the whole call.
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
// tag; only read errors are returned.
func Parse(r io.Reader, pageURL *url.URL, opts *Options) (*Page, error) {
	b, err := readHead(r, opts.maxBytes())
	if err != nil {
		return nil, err
	}
	var hp html.Parser
	if opts != nil {
		hp.Encoding = opts.Encoding
	}
	doc, _ := hp.DecodeAndParse(b)
	return FromDocument(doc, pageURL), nil
}

// readHead reads r until max bytes, EOF or a "<body" start tag (which
// is cut off with what follows).
func readHead(r io.Reader, max int64) ([]byte, error) {
	var buf []byte
	chunk := make([]byte, 32<<10)
	scanned := 0
	for int64(len(buf)) < max {
		n := len(chunk)
		if rest := max - int64(len(buf)); rest < int64(n) {
			n = int(rest)
		}
		m, err := r.Read(chunk[:n])
		buf = append(buf, chunk[:m]...)
		if i := bodyStart(buf, scanned); i >= 0 {
			return buf[:i], nil
		}
		// "<body" plus the byte after it may straddle two reads.
		scanned = max0(len(buf) - 5)
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// bodyStart returns the offset of the first "<body" followed by white
// space, "/" or ">" (ASCII case-insensitive) at or after from, or -1.
func bodyStart(b []byte, from int) int {
	for i := from; i+5 < len(b); i++ {
		if b[i] != '<' {
			j := bytes.IndexByte(b[i:], '<')
			if j < 0 {
				return -1
			}
			i += j
			if i+5 >= len(b) {
				return -1
			}
		}
		if !bytes.EqualFold(b[i+1:i+5], []byte("body")) {
			continue
		}
		switch b[i+5] {
		case ' ', '\t', '\n', '\f', '\r', '/', '>':
			return i
		}
	}
	return -1
}

// Fetch gets rawURL with an HTTP GET and returns its metadata, as Parse
// does for the response body. Relative URLs resolve against the URL
// after redirects. A non-2xx status gives a *StatusError; a response
// that is not HTML gives ErrNotHTML.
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
		return nil, fmt.Errorf("pagemeta: %w", err)
	}
	if o.FollowManifest && page.Manifest != "" {
		icons, err := fetchManifest(ctx, page.Manifest, &o)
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

// StatusError is returned by Fetch for a response status outside 2xx.
type StatusError struct {
	URL        string
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("pagemeta: %s: HTTP status %d", redact.URL(e.URL), e.StatusCode)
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
		return nil, &StatusError{URL: u.String(), StatusCode: resp.StatusCode}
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
func ParseManifest(data []byte, manifestURL *url.URL) ([]Icon, error) {
	var m struct {
		Icons []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("pagemeta: manifest: %w", err)
	}
	c := collector{base: manifestURL}
	var icons []Icon
	for _, mi := range m.Icons {
		if len(icons) >= MaxItems {
			break
		}
		u := c.resolve(mi.Src)
		if u == "" {
			continue
		}
		ic := Icon{URL: u, Rel: "manifest", Type: clean(strings.ToLower(mi.Type)), Purpose: clean(strings.ToLower(mi.Purpose))}
		ic.Sizes, ic.Scalable = ParseSizes(mi.Sizes)
		icons = append(icons, ic)
	}
	return icons, nil
}
