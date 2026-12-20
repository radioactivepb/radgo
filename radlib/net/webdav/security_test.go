package webdav

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
)

// An oauth2.Transport under the Client sees the redirect chain, so its
// token does not follow a redirect to another site.
func TestOAuth2RedirectChain(t *testing.T) {
	var s seen
	base := fakeClient(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "dav.example.com" {
			http.Redirect(w, r, "https://evil.example.net/x", http.StatusTemporaryRedirect)
			return
		}
		io.WriteString(w, "ok")
	}, &s)
	hc := &http.Client{Transport: &oauth2.Transport{
		Source: oauth2.StaticSource(&oauth2.Token{AccessToken: "secret", TokenType: "Bearer"}),
		Base:   base.Transport,
	}}
	c, err := New("https://dav.example.com/", &Options{Client: hc})
	if err != nil {
		t.Fatal(err)
	}
	rc, _, err := c.Get(context.Background(), "a")
	if err == nil {
		rc.Close()
	}
	if len(s.reqs) != 2 {
		t.Fatalf("%d requests", len(s.reqs))
	}
	if s.reqs[0].Header.Get("Authorization") == "" {
		t.Error("no token for the endpoint")
	}
	if a := s.reqs[1].Header.Get("Authorization"); a != "" {
		t.Errorf("token sent to %s: %s", s.reqs[1].URL, a)
	}
}

// Do accepts a request with a nil Header, and refuses a scheme-relative
// URL that would leave the endpoint.
func TestDoEdges(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/base/", func(w http.ResponseWriter, r *http.Request) {}, &s, &Options{
		Username: "me", Password: "pw", Header: http.Header{"User-Agent": {"t"}},
	})
	req, _ := http.NewRequest("GET", "https://dav.example.com/x", nil)
	req.Header = nil
	resp, err := c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req, _ = http.NewRequest("PUT", "//evil.example.net/x", strings.NewReader("data"))
	if _, err := c.Do(ctx, req); err == nil {
		t.Error("scheme-relative URL followed")
	}
	for _, bad := range []string{"a%2Fb", "a%2Fb{", "a%2F%2e%2e/x|"} {
		req, _ = http.NewRequest("GET", bad, nil)
		if _, err := c.Do(ctx, req); err == nil {
			t.Errorf("relative URL %q sent", bad)
		}
	}
	req, _ = http.NewRequest("GET", "sub/../a%20b", nil)
	resp, err = c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if r, _ := s.last(); r.URL.String() != "https://dav.example.com/base/a%20b" {
		t.Errorf("relative URL became %s", r.URL)
	}
}

// An IDN endpoint is kept in its ASCII form, so the server's own
// absolute hrefs match it.
func TestIDNEndpoint(t *testing.T) {
	ms := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>https://dav.xn--bcher-kva.example/cal/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	c := newTest(t, "https://dav.Bücher.example:8443/cal/", multistatus207(ms), nil, nil)
	if h := c.Endpoint().Host; h != "dav.xn--bcher-kva.example:8443" {
		t.Errorf("host %s", h)
	}
	c = newTest(t, "https://dav.bücher.example/cal/", multistatus207(ms), nil, nil)
	r, err := c.Stat(ctx, "")
	if err != nil || r.Path != "/cal/" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := New("https://a\u00adb\u200d.example/", nil); err == nil {
		t.Error("bad IDN accepted")
	}
}

// FS names with a backslash are refused, and Stat does not take a lone
// entry on another origin for the resource.
func TestFSAndStatEscapes(t *testing.T) {
	var s seen
	ms := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>https://p2.example.com/x</D:href><D:propstat><D:prop><D:getcontentlength>3</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	c := newTest(t, "https://p1.example.com/root/", multistatus207(ms), &s, nil)
	fsys := c.FS("")
	defer fsys.Close()
	for _, name := range []string{`..\secret`, `a\b`} {
		if _, err := fsys.Open(name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Open(%q): %v", name, err)
		}
		if _, err := fsys.Sub(name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Sub(%q): %v", name, err)
		}
	}
	if len(s.reqs) != 0 {
		t.Errorf("%d requests sent", len(s.reqs))
	}
	if r, err := c.Stat(ctx, "a.txt"); !errors.Is(err, ErrBadResponse) {
		t.Errorf("foreign lone entry: %+v %v", r, err)
	}
}

// Server text in error messages cannot carry control characters.
func TestErrorPrintable(t *testing.T) {
	e := &MultiStatusError{Method: "DELETE", Path: "x/", Failed: []PathStatus{
		{Path: "/x/\x1b]0;pwned\a", StatusCode: 423},
		{Path: "/x/\x9b[2J", StatusCode: 423},
		{Path: "/x/b", Prop: xml.Name{Space: "\x1b[2J", Local: "p"}, StatusCode: 403},
	}}
	se := &StatusError{Method: "GET", Path: "/a\u202e", StatusCode: 404, Condition: xml.Name{Local: "c\x07"}}
	for _, msg := range []string{e.Error(), se.Error()} {
		if !utf8.ValidString(msg) || strings.IndexFunc(msg, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			t.Errorf("%q", msg)
		}
	}
}
