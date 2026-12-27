package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/internal/redact"
)

// Forge finds the newest release of a repository on GitHub, Forgejo or
// Gitea, for a program that only says that a newer version is out. It
// needs no manifest and no signing key.
//
// Nothing it returns is signed or otherwise verified: whoever controls
// the server, the repository or an account that may publish releases
// chooses the version, the notes and the page. Show them to the user, and
// never run or install what they point to. To install updates, use
// Updater, which verifies a signature.
//
// Set the fields and call Check, or give the Forge to NewForgeChecker for
// checks on a schedule. Check may be called from several goroutines while
// the fields are not changed.
//
// Experimental: new in 1.0. The lookup was run against GitHub, Codeberg
// and a Forgejo server, before the rule for suffixed tags changed; no
// released program uses it yet.
type Forge struct {
	// Server is the server's base URL, such as "https://codeberg.org" or
	// "https://github.com" (as app/build.Release.Server). It must be
	// https; http is allowed for localhost only. It must not hold a user
	// name or password.
	Server string
	// Repo is "owner/name".
	Repo string
	// Version is the running version, compared with Compare.
	Version string
	// TagPrefix is what stands before the version in a release's tag,
	// such as "release-" for "release-1.4.0". Empty means an optional
	// "v": "v1.4.0" and "1.4.0" are both the version 1.4.0.
	TagPrefix string
	// Client makes the requests; nil means http.DefaultClient. A redirect
	// to plain http (except between localhost addresses) is refused.
	Client *http.Client
}

// maxForgeAnswer caps the server's answer, in bytes.
const maxForgeAnswer = 1 << 20

// forgeTimeout is the longest one Check waits for the server; tests
// shorten it.
var forgeTimeout = time.Minute

var errInsecureRedirect = errors.New("redirect to plain http refused")

// Check asks the server for the repository's newest release, without a
// token, so the repository must be readable by anyone. It returns nil and
// no error when the running version is current, and also when the newest
// release is marked as a draft or a pre-release. Of
// the Release, only Version, Notes, Page and Date are set; its Download
// and Install return ErrNoAsset. Page is an https URL on Server's host
// (github.com for GitHub), and Notes has no control characters but
// newlines and tabs.
//
// A version with a "-", such as a tag v0.4.0-2 or v3.0.17-radon.2, is a
// pre-release to Compare: it sorts before the version without the suffix,
// and, as with an Updater, it is offered only to a running version that is
// a pre-release too. A program that numbers its own builds of a version
// this way must give every release a suffix, the first one included, or
// those releases are never offered. Build metadata ("+2") is not compared.
//
// Only the release that the server calls the latest is read, so
// TagPrefix does not let several programs share a repository. It is an
// error if the tag is not TagPrefix followed by a version, if the page is
// not on Server's host (a server whose own public address differs from
// Server), if the answer is over 1 MiB or does not arrive within a
// minute, or if there is no release (the server then answers 404, as for
// a repository that is not public).
//
// errors.Is tells the errors apart: ErrUnavailable for trouble with the
// network or the server, ErrNoRelease for a 404, context.Canceled when
// ctx was cancelled; any other error says that something is wrong with
// Forge's fields or with what the server answered, and is worth showing.
func (f *Forge) Check(ctx context.Context) (*Release, error) {
	api, err := f.latestURL()
	if err != nil {
		return nil, err
	}
	body, err := f.get(ctx, api)
	if err != nil {
		return nil, err
	}
	var info struct {
		Tag        string    `json:"tag_name"`
		Body       string    `json:"body"`
		Page       string    `json:"html_url"`
		Published  time.Time `json:"published_at"`
		Draft      bool      `json:"draft"`
		Prerelease bool      `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		// Not the decoder's error: it quotes the server.
		return nil, fmt.Errorf("update: GET %s: the answer is not a release", redact.URL(api))
	}
	if info.Draft || info.Prerelease {
		return nil, nil
	}
	version, ok := f.tagVersion(info.Tag)
	if !ok {
		prefix := f.TagPrefix
		if prefix == "" {
			prefix = "v"
		}
		return nil, fmt.Errorf("update: GET %s: the release's tag is not %q followed by a version", redact.URL(api), prefix)
	}
	if heldBack(f.Version, version) || Compare(version, f.Version) <= 0 {
		return nil, nil
	}
	server, err := redact.Parse(f.Server)
	if err != nil {
		return nil, err
	}
	page, err := url.Parse(info.Page)
	if err != nil || page.Scheme != "https" || page.User != nil || !onServer(server, page) {
		return nil, fmt.Errorf("update: GET %s: the release's page is not an https URL on the server's host", redact.URL(api))
	}
	return &Release{Manifest: Manifest{
		Version: version,
		Date:    info.Published,
		Notes:   printable(info.Body),
		Page:    page.String(), // as checked
	}}, nil
}

// latestURL returns the API address of the repository's latest release.
func (f *Forge) latestURL() (string, error) {
	u, err := redact.Parse(f.Server)
	if err != nil {
		return "", err
	}
	if !secureURL(u) || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("update: server %q is not an https URL without user, query or fragment", redact.URL(f.Server))
	}
	owner, name, ok := strings.Cut(f.Repo, "/")
	if !ok || !repoPart(owner) || !repoPart(name) {
		return "", fmt.Errorf("update: repository %q is not \"owner/name\"", redact.URL(f.Repo))
	}
	base := strings.TrimSuffix(u.String(), "/") + "/api/v1"
	if isGitHubHost(u.Hostname()) {
		if u.Scheme != "https" {
			return "", errors.New("update: GitHub must be https")
		}
		base = "https://api.github.com"
	}
	return base + "/repos/" + owner + "/" + name + "/releases/latest", nil
}

func isGitHubHost(h string) bool {
	switch strings.ToLower(h) {
	case "github.com", "www.github.com", "api.github.com":
		return true
	}
	return false
}

// onServer reports whether page is on the server that was asked: the same
// host and, for an https server, the same port. GitHub's pages are on
// github.com.
func onServer(server, page *url.URL) bool {
	host := server.Hostname()
	if isGitHubHost(host) {
		host = "github.com"
	}
	if !strings.EqualFold(page.Hostname(), host) {
		return false
	}
	if server.Scheme != "https" {
		return true // localhost, whose http and https ports differ
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	return port(server) == port(page)
}

func (f *Forge) get(ctx context.Context, api string) ([]byte, error) {
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, forgeTimeout)
	defer cancel()
	// A failure to get an answer is the network's or the server's, unless
	// the caller gave up.
	unavailable := func(err error) error {
		if errors.Is(caller.Err(), context.Canceled) {
			return err
		}
		return &kindError{err, ErrUnavailable}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	client := http.DefaultClient
	if f.Client != nil {
		client = f.Client
	}
	c := *client
	plain := req.URL.Scheme == "http" // localhost, by latestURL
	c.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme != "https" && !(plain && secureURL(next.URL)) {
			return errInsecureRedirect
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(next, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	// Note a redirect: the client's errors about one quote where the
	// server pointed.
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	redirected, failed := false, false
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(r)
		redirected = redirected || err == nil && resp.StatusCode/100 == 3
		failed = err != nil
		return resp, err
	})
	resp, err := c.Do(req)
	if errors.Is(err, errInsecureRedirect) {
		// Not the client's error: it names where the server pointed.
		return nil, fmt.Errorf("update: GET %s: %w", redact.URL(api), errInsecureRedirect)
	}
	if err != nil {
		if redirected {
			err = &redirectError{redact.URL(api), err}
		}
		// Not an error about a redirect the client would not follow.
		if failed {
			err = unavailable(err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Not resp.Status: its words are the server's own.
		err := fmt.Errorf("update: GET %s: %d %s", redact.URL(api), resp.StatusCode, http.StatusText(resp.StatusCode))
		switch code := resp.StatusCode; {
		case code == http.StatusNotFound:
			return nil, &kindError{err, ErrNoRelease}
		case code/100 == 5 || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests,
			// GitHub's limit on requests without a token.
			code == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != ""):
			return nil, &kindError{err, ErrUnavailable}
		}
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxForgeAnswer+1))
	if err != nil {
		return nil, unavailable(err)
	}
	if len(b) > maxForgeAnswer {
		return nil, fmt.Errorf("update: %s is larger than %d bytes", redact.URL(api), maxForgeAnswer)
	}
	return b, nil
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// redirectError is a failure after a redirect. Its message leaves out the
// cause, which names an address of the server's choosing; errors.Is and
// errors.As still reach it.
type redirectError struct {
	api string
	err error
}

func (e *redirectError) Error() string {
	msg := "update: GET " + e.api + ": following the server's redirect failed"
	if errors.Is(e.err, context.DeadlineExceeded) || errors.Is(e.err, context.Canceled) {
		msg = "update: GET " + e.api + ": no answer in time after a redirect"
	}
	return msg
}

func (e *redirectError) Unwrap() error { return e.err }

// secureURL reports whether u is https, or http to this computer.
func secureURL(u *url.URL) bool {
	switch u.Scheme {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		ip := net.ParseIP(h)
		return strings.EqualFold(h, "localhost") || ip != nil && ip.IsLoopback()
	}
	return false
}

// repoPart reports whether s can be an owner's or a repository's name.
func repoPart(s string) bool {
	return s != "." && s != ".." && alnumOr(s, "-_.")
}

// alnumOr reports whether s is not empty and holds only ASCII letters,
// digits and the bytes of extra.
func alnumOr(s, extra string) bool {
	for i := range len(s) {
		c := s[i]
		if !('a' <= c|0x20 && c|0x20 <= 'z' || '0' <= c && c <= '9' || strings.IndexByte(extra, c) >= 0) {
			return false
		}
	}
	return s != ""
}

// tagVersion returns the version a release's tag names: dot-separated
// numbers, then optionally "-" and a pre-release, and "+" and build
// metadata.
func (f *Forge) tagVersion(tag string) (string, bool) {
	v, ok := strings.CutPrefix(tag, f.TagPrefix)
	if !ok || len(v) > 128 {
		return "", false
	}
	if f.TagPrefix == "" {
		v = strings.TrimPrefix(v, "v")
	}
	rest, build, hasBuild := strings.Cut(v, "+")
	core, pre, hasPre := strings.Cut(rest, "-")
	if hasBuild && !alnumOr(build, "-.") || hasPre && !alnumOr(pre, "-.") {
		return "", false
	}
	for n := range strings.SplitSeq(core, ".") {
		if n == "" || strings.Trim(n, "0123456789") != "" {
			return "", false
		}
	}
	return v, true
}

// printable removes the control characters but newline and tab.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}
