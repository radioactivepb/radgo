package webdav

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNewInsecureAuth(t *testing.T) {
	cases := []struct {
		url   string
		opt   Options
		fails bool
	}{
		{"http://dav.example.com/", Options{Username: "u"}, true},
		{"http://dav.example.com/", Options{Header: http.Header{"Authorization": {"Bearer x"}}}, true},
		{"http://dav.example.com/", Options{Username: "u", AllowInsecureAuth: true}, false},
		{"http://dav.example.com/", Options{}, false},
		{"http://localhost:8080/", Options{Username: "u"}, false},
		{"http://127.0.0.1/", Options{Username: "u"}, false},
		{"http://[::1]/", Options{Username: "u"}, false},
		{"http://dav.localhost/", Options{Username: "u"}, true},
		{"http://localhost./", Options{Username: "u"}, true},
		{"http://localhost.example.com/", Options{Username: "u"}, true},
		{"https://dav.example.com/", Options{Username: "u"}, false},
	}
	for _, c := range cases {
		_, err := New(c.url, &c.opt)
		if c.fails != errors.Is(err, ErrInsecureAuth) {
			t.Errorf("%s %+v: err %v", c.url, c.opt, err)
		}
	}
	for _, bad := range []string{"ftp://x/", "/path", "https://u:p@x/", "https:///nohost"} {
		if _, err := New(bad, nil); err == nil {
			t.Errorf("New(%q) accepted", bad)
		}
	}
}

func TestEndpointSlash(t *testing.T) {
	c, err := New("https://dav.example.com/files/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Endpoint().String(); got != "https://dav.example.com/files/me/" {
		t.Fatal(got)
	}
}

func TestTrustedRule(t *testing.T) {
	c, _ := New("https://caldav.icloud.com/", nil)
	gh, _ := New("https://alice.github.io/dav/", nil)
	ip, _ := New("https://192.0.2.1/", nil)
	ps, _ := New("https://co.uk/", nil)
	plain, _ := New("http://dav.example.com/", nil)
	cases := []struct {
		c    *Client
		u    string
		want bool
	}{
		{c, "https://caldav.icloud.com/123/", true},
		{c, "https://CALDAV.icloud.com./x", true},
		{c, "https://caldav.icloud.com:443/x", true},
		{c, "https://p42-caldav.icloud.com/123/calendars/", true},
		{c, "https://p42-caldav.icloud.com:8443/", false}, // other port
		{c, "http://p42-caldav.icloud.com/", false},       // downgrade
		{c, "http://caldav.icloud.com/", false},           // same host, http
		{c, "https://icloud.com.evil.example/", false},
		{c, "https://evilicloud.com/", false},
		{c, "https://icloud.com/", true}, // registrable domain itself
		{gh, "https://alice.github.io/other", true},
		{gh, "https://bob.github.io/dav/", false}, // private suffix
		{gh, "https://github.io/", false},
		{ip, "https://192.0.2.1/x", true},
		{ip, "https://192.0.2.2/x", false},
		{ps, "https://example.co.uk/", false},
		{ps, "https://co.uk/x", true},
		{plain, "http://dav.example.com/x", true},
		{plain, "http://files.example.com/", false}, // cross-host needs https
		{plain, "https://files.example.com/", false},
	}
	for _, k := range cases {
		u, _ := url.Parse(k.u)
		if got := k.c.trusted(u); got != k.want {
			t.Errorf("%s -> %s: %v, want %v", k.c.endpoint, k.u, got, k.want)
		}
	}
}

// TestLimitAuthToEndpoint: with the option only the endpoint and paths
// below it get credentials.
func TestLimitAuthToEndpoint(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/files/a%20b", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/a b/in":
			http.Redirect(w, r, "/files/a%20b/x", http.StatusMovedPermanently)
		case "/files/a b/out":
			http.Redirect(w, r, "/files/other/", http.StatusMovedPermanently)
		case "/files/a b/host":
			http.Redirect(w, r, "https://p1.example.com/files/a%20b/", http.StatusMovedPermanently)
		}
	}, &s, &Options{Username: "me", Password: "pw", Header: http.Header{"Cookie": {"sid=1"}}, LimitAuthToEndpoint: true})
	const base = "https://dav.example.com/files/"
	for _, k := range []struct {
		u    string
		want bool // the last request carries credentials
	}{
		{base + "a%20b/", true},
		{base + "a%20b", true},
		{base + "a%20b/x/y", true},
		{base + "a%20b/x..y;v=1", true},
		{base + "a%20b/in", true},
		{base + "a%20b/out", false},
		{base + "a%20b/host", false},
		{base, false},
		{base + "a%20bc/", false},
		{base + "other/", false},
		{base + "A%20B/", false},
		{"https://dav.example.com:8443/files/a%20b/", false},
		{"https://p1.example.com/files/a%20b/", false},
		{base + "a%20b/../other", false},
		{base + "a%20b/%2e%2e/other", false},
		{base + "a%20b/x%2F..%2F..%2Fother", false},
		{base + "a%20b/..%5cother", false},
		{base + "a%20b/..;/other", false},
		{base + "a%20b/%252e%252e/other", false},
		{base + "a%20b/%25zz%252f%252e%252e%252fother", false},
		{base + "a%20b/100%25", true},
		{"https://x:y@dav.example.com/files/other/", false},
	} {
		req, err := http.NewRequest("GET", k.u, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		r, _ := s.last()
		_, _, basic := r.BasicAuth()
		if cookie := r.Header.Get("Cookie") != ""; basic != k.want || cookie != k.want {
			t.Errorf("%s -> %s: password %v, cookie %v, want %v", k.u, r.URL, basic, cookie, k.want)
		}
	}
	// An opaque URL sends another path than URL.Path: Do refuses it.
	n := len(s.reqs)
	req, _ := http.NewRequest("GET", base+"a%20b/x", nil)
	req.URL.Opaque = "//dav.example.com/files/other/"
	if resp, err := c.Do(ctx, req); err == nil || len(s.reqs) != n {
		if err == nil {
			resp.Body.Close()
		}
		t.Error("opaque URL sent")
	}
}

func TestCredentialsFollowRule(t *testing.T) {
	var s seen
	h := func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "dav.example.com":
			if r.URL.Path == "/start/" {
				http.Redirect(w, r, "https://p1-dav.example.com/home/", http.StatusMovedPermanently)
				return
			}
			if r.URL.Path == "/away/" {
				http.Redirect(w, r, "https://evil.example.net/steal/", http.StatusTemporaryRedirect)
				return
			}
			if r.URL.Path == "/down/" {
				http.Redirect(w, r, "http://dav.example.com/plain/", http.StatusMovedPermanently)
				return
			}
		}
		multistatus207(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>`+r.URL.Path+`</D:href><D:propstat><D:prop><D:getetag>"1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)(w, r)
	}
	c := newTest(t, "https://dav.example.com/", h, &s, &Options{
		Username: "me", Password: "pw",
		Header: http.Header{"Cookie": {"sid=1"}, "User-Agent": {"radgo-test"}},
	})
	auth := func(r *http.Request) bool { _, _, ok := r.BasicAuth(); return ok || r.Header.Get("Cookie") != "" }

	if _, err := c.Stat(ctx, "start/"); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.reqs {
		if !auth(r) {
			t.Errorf("%s %s: no credentials", r.Method, r.URL)
		}
		if r.Method != "PROPFIND" {
			t.Errorf("method became %s", r.Method)
		}
	}
	if len(s.reqs) != 2 || s.body[1] != s.body[0] {
		t.Fatalf("redirect did not resend the body: %d requests", len(s.reqs))
	}

	s = seen{}
	_, err := c.Stat(ctx, "away/")
	// The other site's answer names /steal/, an origin we do not trust.
	if !errors.Is(err, ErrBadResponse) {
		t.Fatalf("away: %v", err)
	}
	if len(s.reqs) != 2 || !auth(s.reqs[0]) || auth(s.reqs[1]) {
		t.Fatalf("credentials went to the other site: %v", s.reqs[1].Header)
	}
	if s.reqs[1].Header.Get("User-Agent") != "radgo-test" {
		t.Error("plain header not sent")
	}

	s = seen{}
	_, err = c.Stat(ctx, "down/")
	var se *StatusError
	if !errors.As(err, &se) || se.StatusCode != 301 || len(s.reqs) != 1 {
		t.Fatalf("downgrade followed: %v, %d requests", err, len(s.reqs))
	}

	// Do strips the caller's own credentials on an untrusted host.
	s = seen{}
	req, _ := http.NewRequest("GET", "https://other.example.org/x", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if r, _ := s.last(); r.Header.Get("Authorization") != "" {
		t.Fatal("Do sent Authorization to an untrusted host")
	}
	// Also when the caller set the key in another case.
	req, _ = http.NewRequest("GET", "https://other.example.org/x", nil)
	req.Header["authorization"] = []string{"Bearer secret"}
	req.Header["COOKIE"] = []string{"sid=2"}
	resp, err = c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if r, _ := s.last(); len(r.Header["authorization"]) != 0 || len(r.Header["COOKIE"]) != 0 {
		t.Fatalf("Do sent a non-canonical credential header: %v", r.Header)
	}
	// On a trusted host the caller's own Authorization wins, in any case.
	req, _ = http.NewRequest("GET", "https://dav.example.com/x", nil)
	req.Header["authorization"] = []string{"Bearer mine"}
	resp, err = c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if r, _ := s.last(); fmt.Sprint(r.Header.Values("Authorization")) != "[Bearer mine]" || len(r.Header["authorization"]) != 0 {
		t.Fatalf("trusted host: %v", r.Header)
	}
}

func TestRedirects(t *testing.T) {
	var s seen
	h := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "/b", http.StatusSeeOther)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/slash":
			http.Redirect(w, r, "/x%2Fy/", http.StatusMovedPermanently)
		case "/put":
			http.Redirect(w, r, "/put2", http.StatusTemporaryRedirect)
		case "/put2":
			w.Header().Set("ETag", `"p2"`)
			w.WriteHeader(201)
		default:
			io.WriteString(w, r.Method)
		}
	}
	c := newTest(t, "https://dav.example.com/", h, &s, &Options{MaxRedirects: 3})
	req, _ := http.NewRequest("GET", "/a", nil)
	resp, err := c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "GET" {
		t.Errorf("303 gave %q", b)
	}
	// A 303 to DELETE is not followed as a GET whose 200 looks like success.
	var se *StatusError
	if err := c.Delete(ctx, "/a", nil); !errors.As(err, &se) || se.StatusCode != 303 {
		t.Errorf("303 delete: %v", err)
	}
	if _, err := c.Stat(ctx, "/loop"); err == nil || !strings.Contains(err.Error(), "redirects") {
		t.Errorf("loop: %v", err)
	}
	if _, err := c.Stat(ctx, "/slash"); !errors.As(err, &se) || se.StatusCode != 301 {
		t.Errorf("redirect to an encoded slash followed: %v", err)
	}
	for _, bad := range []string{"https://dav.example.com/a%2Fb/", "https://dav.example.com/a/%2e%2e/b"} {
		if err := c.Delete(ctx, bad, nil); err == nil {
			t.Errorf("full URL %q accepted", bad)
		}
		if _, err := New(bad, nil); err == nil {
			t.Errorf("endpoint %q accepted", bad)
		}
	}
	if etag, err := c.Put(ctx, "/put", strings.NewReader("data"), nil); err != nil || etag != `"p2"` {
		t.Errorf("replayable put: %q %v", etag, err)
	}
	_, body := s.last()
	if body != "data" {
		t.Errorf("put body after redirect %q", body)
	}
	// A streamed body cannot be replayed: the 307 comes back.
	_, err = c.Put(ctx, "/put", io.MultiReader(strings.NewReader("data")), nil)
	if !errors.As(err, &se) || se.StatusCode != 307 {
		t.Errorf("streamed put: %v", err)
	}
	c2 := newTest(t, "https://dav.example.com/", h, nil, &Options{MaxRedirects: -1})
	if _, err := c2.Stat(ctx, "/a"); !errors.As(err, &se) || se.StatusCode != 303 {
		t.Errorf("MaxRedirects -1: %v", err)
	}
}

// propfindAll is RFC 4918 section 9.1.5's allprop answer, trimmed to one
// response and with the host replaced. Source: RFC 4918 (IETF Trust,
// code components under the Simplified BSD License).
const propfindAll = `<?xml version="1.0" encoding="utf-8" ?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/container/</D:href>
    <D:propstat>
      <D:prop xmlns:R="http://ns.example.com/boxschema/">
        <R:bigbox><R:BoxType>Box type A</R:BoxType></R:bigbox>
        <R:author><R:Name>Hadrian</R:Name></R:author>
        <D:creationdate>1997-12-01T17:42:21-08:00</D:creationdate>
        <D:displayname>Example collection</D:displayname>
        <D:resourcetype><D:collection/></D:resourcetype>
        <D:supportedlock>
          <D:lockentry>
            <D:lockscope><D:exclusive/></D:lockscope>
            <D:locktype><D:write/></D:locktype>
          </D:lockentry>
        </D:supportedlock>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
  <D:response>
    <D:href>/container/front.html</D:href>
    <D:propstat>
      <D:prop xmlns:R="http://ns.example.com/boxschema/">
        <R:bigbox><R:BoxType>Box type B</R:BoxType></R:bigbox>
        <D:creationdate>1997-12-01T18:27:21-08:00</D:creationdate>
        <D:displayname>Example HTML resource</D:displayname>
        <D:getcontentlength>4525</D:getcontentlength>
        <D:getcontenttype>text/html</D:getcontenttype>
        <D:getetag>"zzyzx"</D:getetag>
        <D:getlastmodified>Mon, 12 Jan 1998 09:25:56 GMT</D:getlastmodified>
        <D:resourcetype/>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`

func TestRFC4918Allprop(t *testing.T) {
	var s seen
	c := newTest(t, "https://www.example.com/", multistatus207(propfindAll), &s, nil)
	rs, err := c.PropFind(ctx, "/container/", Depth1, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, body := s.last()
	if r.Header.Get("Depth") != "1" || !strings.Contains(body, "<D:allprop/>") {
		t.Errorf("request: depth %q body %s", r.Header.Get("Depth"), body)
	}
	if len(rs) != 2 {
		t.Fatalf("%d resources", len(rs))
	}
	dir, f := rs[0], rs[1]
	if !dir.Collection || dir.Path != "/container/" || dir.DisplayName != "Example collection" || dir.Size != -1 {
		t.Errorf("dir %+v", dir)
	}
	want := time.Date(1998, 1, 12, 9, 25, 56, 0, time.UTC)
	if f.Collection || f.Size != 4525 || f.ETag != `"zzyzx"` || f.ContentType != "text/html" || !f.Modified.Equal(want) {
		t.Errorf("file %+v", f)
	}
	box := f.Prop(xml.Name{Space: "http://ns.example.com/boxschema/", Local: "bigbox"})
	if box == nil || box.StatusCode != 200 {
		t.Fatal("bigbox missing")
	}
	var v struct {
		BoxType string `xml:"http://ns.example.com/boxschema/ BoxType"`
	}
	if err := box.Decode(&v); err != nil || v.BoxType != "Box type B" {
		t.Errorf("Decode: %+v %v (value %s)", v, err, box.Value)
	}
	if got := box.Text(); got != "Box type B" {
		t.Errorf("Text %q", got)
	}
	lk := dir.Prop(xml.Name{Space: NS, Local: "supportedlock"})
	if lk == nil || !bytes.Contains(lk.Value, []byte(`<exclusive xmlns="DAV:"></exclusive>`)) && !bytes.Contains(lk.Value, []byte(`<lockentry xmlns="DAV:">`)) {
		t.Errorf("supportedlock value %s", lk.Value)
	}
	fi := f.Info()
	if fi.Name() != "front.html" || fi.Size() != 4525 || fi.Mode() != 0o444 || fi.Sys() != f {
		t.Errorf("Info %v", fi)
	}
	if di := dir.Info(); !di.IsDir() || di.Mode() != fs.ModeDir|0o555 || di.Name() != "container" {
		t.Errorf("dir Info %v %v", di.Name(), di.Mode())
	}
}

// propfindNamed is RFC 4918 section 9.1.3's answer to a PROPFIND for
// named properties, host replaced. Source as propfindAll.
const propfindNamed = `<?xml version="1.0" encoding="utf-8" ?>
<D:multistatus xmlns:D="DAV:">
  <D:response xmlns:R="http://ns.example.com/boxschema/">
    <D:href>https://www.example.com/file</D:href>
    <D:propstat>
      <D:prop>
        <R:bigbox><R:BoxType>Box type A</R:BoxType></R:bigbox>
        <R:author><R:Name>J.J. Johnson</R:Name></R:author>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
    <D:propstat>
      <D:prop><R:DingALing/><R:Random/></D:prop>
      <D:status>HTTP/1.1 403 Forbidden</D:status>
      <D:responsedescription> The user does not have access to the DingALing property.
      </D:responsedescription>
    </D:propstat>
  </D:response>
  <D:responsedescription> There has been an access violation error.
  </D:responsedescription>
</D:multistatus>`

func TestRFC4918Named(t *testing.T) {
	var s seen
	c := newTest(t, "https://www.example.com/", multistatus207(propfindNamed), &s, nil)
	R := "http://ns.example.com/boxschema/"
	names := []xml.Name{{Space: R, Local: "bigbox"}, {Space: R, Local: "author"}, {Space: R, Local: "DingALing"}, {Space: R, Local: "Random"}}
	rs, err := c.PropFind(ctx, "file", Depth0, names)
	if err != nil {
		t.Fatal(err)
	}
	_, body := s.last()
	wantBody := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<D:propfind xmlns:D="DAV:" xmlns:x0="http://ns.example.com/boxschema/"><D:prop><x0:bigbox/><x0:author/><x0:DingALing/><x0:Random/></D:prop></D:propfind>`
	if body != wantBody {
		t.Errorf("body\n%s\nwant\n%s", body, wantBody)
	}
	if len(rs) != 1 || rs[0].Path != "/file" {
		t.Fatalf("%+v", rs)
	}
	if p := rs[0].Prop(names[2]); p == nil || p.StatusCode != 403 {
		t.Errorf("DingALing %+v", p)
	}
	if p := rs[0].Prop(names[1]); p.Text() != "J.J. Johnson" {
		t.Errorf("author %q", p.Text())
	}
}

func TestListDropsSelf(t *testing.T) {
	for _, self := range []string{"/dir/", "/dir", "https://dav.example.com/dir/", "/%64ir/"} {
		body := `<D:multistatus xmlns:D="DAV:">
<D:response><D:href>` + self + `</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dir/b%20c.txt</D:href><D:propstat><D:prop><D:getcontentlength>3</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dir/a b.txt</D:href><D:propstat><D:prop><D:getcontentlength>3</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dir/sub</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>https://elsewhere.example.org/x</D:href><D:status>HTTP/1.1 200 OK</D:status></D:response>
</D:multistatus>`
		c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
		rs, err := c.List(ctx, "dir/")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rs {
			got = append(got, r.Path)
		}
		if fmt.Sprint(got) != "[/dir/a b.txt /dir/b c.txt /dir/sub/]" {
			t.Errorf("self %s: %q", self, got)
		}
	}
}

func TestPathEscaping(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/files/me/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
	}, &s, nil)
	for ref, want := range map[string]string{
		"a b#1?.txt":         "/files/me/a%20b%231%3F.txt",
		"/abs/x;y":           "/abs/x%3By",
		"sub/../up":          "/files/me/up",
		"https://h.example/": "https://h.example/",
		"Ünï/":               "/files/me/%C3%9Cn%C3%AF/",
		"//evil.example/x":   "//evil.example/x",
		"a:b":                "/files/me/a:b",
		"https:evil.example": "/files/me/https:evil.example",
		"../../../../x":      "/x",
		".":                  "/files/me/",
	} {
		if _, err := c.Put(ctx, ref, nil, nil); err != nil {
			t.Fatal(err)
		}
		r, _ := s.last()
		got := r.URL.EscapedPath()
		if r.URL.Host != "dav.example.com" {
			got = r.URL.String()
		}
		if got != want {
			t.Errorf("%q: %s, want %s", ref, got, want)
		}
	}
	if _, err := c.Put(ctx, "a\x00b", nil, nil); err == nil {
		t.Error("NUL accepted")
	}
}

func TestStatusErrors(t *testing.T) {
	code, body := 0, ""
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		io.WriteString(w, body)
	}, nil, nil)
	check := func(err error, want ...error) {
		t.Helper()
		for _, w := range want {
			if !errors.Is(err, w) {
				t.Errorf("%d: %v is not %v", code, err, w)
			}
		}
	}
	code = 404
	_, err := c.Stat(ctx, "x")
	check(err, ErrNotFound, fs.ErrNotExist)
	code = 405
	check(c.Mkdir(ctx, "x/"), ErrExists, fs.ErrExist)
	_, err = c.Stat(ctx, "x")
	check(err, ErrNotDAV)
	code = 409
	check(c.Mkdir(ctx, "x/y/"), ErrNotFound)
	code = 412
	_, err = c.Put(ctx, "x", nil, &PutOptions{Cond: Conditions{IfMatch: `"1"`}})
	check(err, ErrPreconditionFailed)
	code, body = 423, `<?xml version="1.0"?><D:error xmlns:D="DAV:"><D:lock-token-submitted><D:href>/x</D:href></D:lock-token-submitted></D:error>`
	err = c.Delete(ctx, "x", nil)
	check(err, ErrLocked)
	var se *StatusError
	if !errors.As(err, &se) || se.Condition != (xml.Name{Space: NS, Local: "lock-token-submitted"}) || !strings.Contains(se.Error(), "DAV:lock-token-submitted") {
		t.Errorf("condition: %v", err)
	}
	code, body = 403, `<D:error xmlns:D="DAV:"><D:supported-report/></D:error>`
	_, err = c.Report(ctx, "x", Depth1, []byte("<x/>"))
	check(err, ErrNotDAV)
	code, body = 401, ""
	_, err = c.Stat(ctx, "x")
	check(err, ErrUnauthorized, fs.ErrPermission)
	code = 507
	_, err = c.Put(ctx, "x", nil, nil)
	check(err, ErrInsufficientStorage)
	code = 200
	_, err = c.Stat(ctx, "x")
	check(err, ErrNotDAV)
}

func TestMultiStatusError(t *testing.T) {
	// RFC 4918 section 9.6.2.
	body := `<?xml version="1.0" encoding="utf-8" ?>
<d:multistatus xmlns:d="DAV:">
  <d:response>
    <d:href>http://www.example.com/container/resource3</d:href>
    <d:status>HTTP/1.1 423 Locked</d:status>
    <d:error><d:lock-token-submitted/></d:error>
  </d:response>
</d:multistatus>`
	c := newTest(t, "http://www.example.com/", multistatus207(body), nil, nil)
	err := c.Delete(ctx, "/container/", nil)
	var me *MultiStatusError
	if !errors.As(err, &me) || len(me.Failed) != 1 || me.Failed[0].Path != "/container/resource3" || me.Failed[0].StatusCode != 423 {
		t.Fatalf("%v", err)
	}
	if !errors.Is(err, ErrLocked) || errors.Is(err, ErrNotFound) {
		t.Error("Is mapping")
	}
	bad := strings.Replace(body, "http://www.example.com/container/resource3", "/container/%2e%2e/secret", 1)
	c = newTest(t, "http://www.example.com/", multistatus207(bad), nil, nil)
	err = c.Delete(ctx, "/container/", nil)
	if !errors.As(err, &me) || len(me.Failed) != 1 || me.Failed[0].Path != "" || me.Failed[0].Href != "/container/%2e%2e/secret" {
		t.Fatalf("rejected href: %v", err)
	}
}

func TestPropPatch(t *testing.T) {
	var s seen
	// RFC 4918 section 9.2.2.
	body := `<?xml version="1.0" encoding="utf-8" ?>
<D:multistatus xmlns:D="DAV:" xmlns:Z="http://ns.example.com/standards/z39.50/">
  <D:response>
    <D:href>http://www.example.com/bar.html</D:href>
    <D:propstat>
      <D:prop><Z:Authors/></D:prop>
      <D:status>HTTP/1.1 424 Failed Dependency</D:status>
    </D:propstat>
    <D:propstat>
      <D:prop><Z:Copyright-Owner/></D:prop>
      <D:status>HTTP/1.1 409 Conflict</D:status>
    </D:propstat>
    <D:responsedescription> Copyright Owner cannot be deleted or altered.</D:responsedescription>
  </D:response>
</D:multistatus>`
	c := newTest(t, "http://www.example.com/", multistatus207(body), &s, nil)
	Z := "http://ns.example.com/standards/z39.50/"
	err := c.PropPatch(ctx, "bar.html",
		[]Prop{{Name: xml.Name{Space: Z, Local: "Authors"}, Value: []byte(`<Author xmlns="` + Z + `">Jim Whitehead</Author>`)}, TextProp(xml.Name{Space: NS, Local: "displayname"}, "a<b")},
		[]xml.Name{{Space: Z, Local: "Copyright-Owner"}}, nil)
	var me *MultiStatusError
	if !errors.As(err, &me) || len(me.Failed) != 2 || me.Failed[1].StatusCode != 409 || me.Failed[1].Prop.Local != "Copyright-Owner" {
		t.Fatalf("%v", err)
	}
	_, got := s.last()
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<D:propertyupdate xmlns:D="DAV:" xmlns:x0="http://ns.example.com/standards/z39.50/"><D:set><D:prop><x0:Authors><Author xmlns="http://ns.example.com/standards/z39.50/">Jim Whitehead</Author></x0:Authors><D:displayname>a&lt;b</D:displayname></D:prop></D:set><D:remove><D:prop><x0:Copyright-Owner/></D:prop></D:remove></D:propertyupdate>`
	if got != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
}

func TestPutGetHeaders(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			w.Header().Set("ETag", `"v2"`)
			w.WriteHeader(204)
		case "GET":
			if rg := r.Header.Get("Range"); rg != "" {
				switch rg {
				case "bytes=2-4":
					w.Header().Set("Content-Range", "bytes 2-4/10")
					w.WriteHeader(206)
					io.WriteString(w, "23456789") // more than asked
				case "bytes=5-":
					w.Header().Set("Content-Range", "bytes 0-9/10")
					w.WriteHeader(206)
				default:
					io.WriteString(w, "0123456789")
				}
				return
			}
			w.Header().Set("ETag", `"v2"`)
			w.Header().Set("Last-Modified", "Mon, 12 Jan 1998 09:25:56 GMT")
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Length", "5")
			io.WriteString(w, "hello")
		default:
			w.WriteHeader(201)
		}
	}, &s, nil)
	etag, err := c.Put(ctx, "f.txt", bytes.NewReader([]byte("hello")), &PutOptions{ContentType: "text/plain", Cond: Conditions{IfMatch: `"v1"`, LockToken: "urn:uuid:1"}})
	if err != nil || etag != `"v2"` {
		t.Fatal(etag, err)
	}
	r, b := s.last()
	if r.Header.Get("If-Match") != `"v1"` || r.Header.Get("If") != "(<urn:uuid:1>)" || r.Header.Get("Content-Type") != "text/plain" || r.ContentLength != 5 || b != "hello" {
		t.Errorf("put headers %v len %d", r.Header, r.ContentLength)
	}
	c.Put(ctx, "f.txt", io.MultiReader(strings.NewReader("abc")), &PutOptions{Size: 3, Cond: Conditions{MustNotExist: true}})
	r, _ = s.last()
	if r.Header.Get("If-None-Match") != "*" || r.ContentLength != 3 {
		t.Errorf("create headers %v %d", r.Header, r.ContentLength)
	}
	rc, res, err := c.Get(ctx, "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" || res.ETag != `"v2"` || res.Size != 5 || res.ContentType != "text/plain" || res.Path != "/f.txt" || res.Modified.IsZero() {
		t.Errorf("get %q %+v", data, res)
	}
	rc, err = c.GetRange(ctx, "f.txt", 2, 3, `"v2"`)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(rc)
	rc.Close()
	if string(data) != "234" {
		t.Errorf("range %q", data)
	}
	if r, _ := s.last(); r.Header.Get("If-Match") != `"v2"` {
		t.Error("range If-Match")
	}
	if _, err := c.GetRange(ctx, "f.txt", 5, 0, ""); !errors.Is(err, ErrBadResponse) {
		t.Errorf("wrong start: %v", err)
	}
	if _, err := c.GetRange(ctx, "f.txt", 1, 1, ""); !errors.Is(err, ErrNoRange) {
		t.Errorf("200: %v", err)
	}
}

func TestCopyMoveHeaders(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/base/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) }, &s, nil)
	if err := c.Copy(ctx, "a/", "b c/", &CopyOptions{Shallow: true, NoOverwrite: true}); err != nil {
		t.Fatal(err)
	}
	r, _ := s.last()
	if r.Method != "COPY" || r.Header.Get("Destination") != "https://dav.example.com/base/b%20c/" || r.Header.Get("Depth") != "0" || r.Header.Get("Overwrite") != "F" {
		t.Errorf("copy %v", r.Header)
	}
	if err := c.Move(ctx, "a", "/x", nil); err != nil {
		t.Fatal(err)
	}
	r, _ = s.last()
	if r.Method != "MOVE" || r.Header.Get("Destination") != "https://dav.example.com/x" || r.Header.Get("Depth") != "" || r.Header.Get("Overwrite") != "T" {
		t.Errorf("move %v", r.Header)
	}
}

func TestMkcol(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) }, &s, nil)
	if err := c.Mkdir(ctx, "d/"); err != nil {
		t.Fatal(err)
	}
	if r, b := s.last(); r.Method != "MKCOL" || b != "" {
		t.Errorf("mkcol %s %q", r.Method, b)
	}
	CR := "urn:ietf:params:xml:ns:carddav"
	err := c.Mkcol(ctx, "ab/", &MkcolOptions{Props: []Prop{
		{Name: xml.Name{Space: NS, Local: "resourcetype"}, Value: []byte(`<collection xmlns="DAV:"/><addressbook xmlns="` + CR + `"/>`)},
		TextProp(xml.Name{Space: NS, Local: "displayname"}, "Friends"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, b := s.last()
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:mkcol xmlns:D="DAV:"><D:set><D:prop><D:resourcetype><collection xmlns="DAV:"/><addressbook xmlns="urn:ietf:params:xml:ns:carddav"/></D:resourcetype><D:displayname>Friends</D:displayname></D:prop></D:set></D:mkcol>`
	if b != want {
		t.Errorf("extended mkcol\n%s\nwant\n%s", b, want)
	}
	c.Mkcol(ctx, "cal/", &MkcolOptions{Calendar: true})
	// Cyrus 3.8 fails on an empty mkcalendar element, so none is sent.
	if r, b := s.last(); r.Method != "MKCALENDAR" || b != "" || r.Header.Get("Content-Type") != "" {
		t.Errorf("mkcalendar %s %q", r.Method, b)
	}
}

func TestLimits(t *testing.T) {
	old := minPropLimit
	minPropLimit = 0
	t.Cleanup(func() { minPropLimit = old })
	many := `<D:multistatus xmlns:D="DAV:">` + strings.Repeat(`<D:response><D:href>/a</D:href><D:status>HTTP/1.1 200 OK</D:status></D:response>`, 5) + `</D:multistatus>`
	hrefs := `<D:multistatus xmlns:D="DAV:"><D:response>` + strings.Repeat(`<D:href>/a</D:href>`, 5) + `<D:status>HTTP/1.1 200 OK</D:status></D:response></D:multistatus>`
	props := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:propstat><D:prop>` + strings.Repeat(`<a/>`, 41) + `</D:prop></D:propstat></D:response></D:multistatus>`
	deep := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:propstat><D:prop><x>` + strings.Repeat("<y>", 50) + strings.Repeat("</y>", 50) + `</x></D:prop></D:propstat></D:response></D:multistatus>`
	big := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:propstat><D:prop><x>` + strings.Repeat("z", 2000) + `</x></D:prop></D:propstat></D:response></D:multistatus>`
	cases := []struct {
		body string
		opt  Options
	}{
		{many, Options{MaxResponses: 4}},
		{hrefs, Options{MaxResponses: 4}},
		{props, Options{MaxResponses: 4}},
		{deep, Options{MaxDepth: 20}},
		{big, Options{MaxPropSize: 1000}},
		{big, Options{MaxResponseSize: 500}},
	}
	for i, k := range cases {
		c := newTest(t, "https://dav.example.com/", multistatus207(k.body), nil, &k.opt)
		if _, err := c.PropFind(ctx, "/", Depth1, nil); !errors.Is(err, ErrTooLarge) {
			t.Errorf("case %d: %v", i, err)
		}
		k.opt = Options{MaxResponses: -1, MaxDepth: -1, MaxPropSize: -1, MaxResponseSize: -1}
		c = newTest(t, "https://dav.example.com/", multistatus207(k.body), nil, &k.opt)
		if _, err := c.PropFind(ctx, "/", Depth1, nil); err != nil {
			t.Errorf("case %d no limits: %v", i, err)
		}
	}
	// Failed entries in a MultiStatusError are limited too.
	failed := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:href>/b</D:href><D:propstat><D:prop><x/><y/><z/></D:prop><D:status>HTTP/1.1 403 Forbidden</D:status></D:propstat></D:response></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(failed), nil, &Options{MaxResponses: 4})
	if err := c.PropPatch(ctx, "/a", nil, []xml.Name{{Local: "x"}}, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("failed entries: %v", err)
	}
	c = newTest(t, "https://dav.example.com/", multistatus207(failed), nil, &Options{MaxResponses: 6})
	var me *MultiStatusError
	if err := c.PropPatch(ctx, "/a", nil, []xml.Name{{Local: "x"}}, nil); !errors.As(err, &me) || len(me.Failed) != 6 {
		t.Errorf("failed entries at limit: %v", err)
	}
	// Exactly at the size limit is fine.
	c = newTest(t, "https://dav.example.com/", multistatus207(big), nil, &Options{MaxResponseSize: int64(len(big))})
	if _, err := c.PropFind(ctx, "/", Depth1, nil); err != nil {
		t.Errorf("at limit: %v", err)
	}
}

func TestBadXML(t *testing.T) {
	for _, body := range []string{
		``, `<x/>`, `<D:multistatus xmlns:D="DAV:"><D:response>`,
		`<D:multistatus xmlns:D="DAV:"><D:response><D:status>HTTP/1.1 200 OK</D:status></D:response></D:multistatus>`,
		`<!DOCTYPE m [<!ENTITY e "x">]><D:multistatus xmlns:D="DAV:"><D:response><D:href>&e;</D:href></D:response></D:multistatus>`,
	} {
		c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
		if _, err := c.PropFind(ctx, "/", Depth1, nil); !errors.Is(err, ErrBadResponse) {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestCharsetAndBOM(t *testing.T) {
	body := "\xEF\xBB\xBF" + `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:propstat><D:prop><D:displayname>caf` + "\xc3\xa9" + `</D:displayname></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	latin := `<?xml version="1.0" encoding="ISO-8859-1"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href><D:propstat><D:prop><D:displayname>caf` + "\xe9" + `</D:displayname></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	for _, b := range []string{body, latin} {
		c := newTest(t, "https://dav.example.com/", multistatus207(b), nil, nil)
		rs, err := c.PropFind(ctx, "/a", Depth0, nil)
		if err != nil || len(rs) != 1 || rs[0].DisplayName != "café" {
			t.Errorf("%v %+v", err, rs)
		}
	}
}

func TestHrefs(t *testing.T) {
	body := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/</D:href><D:propstat><D:prop>
<D:current-user-principal><D:href>/principals/me/</D:href></D:current-user-principal>
<C:calendar-home-set xmlns:C="urn:ietf:params:xml:ns:caldav"><D:href>https://p1-dav.example.com/home/</D:href><D:href>https://evil.example.org/</D:href><D:href>rel/</D:href></C:calendar-home-set>
</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
	rs, err := c.PropFind(ctx, "/", Depth0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := rs[0].Hrefs(xml.Name{Space: NS, Local: "current-user-principal"}); fmt.Sprint(got) != "[/principals/me/]" {
		t.Error(got)
	}
	if got := rs[0].Hrefs(xml.Name{Space: "urn:ietf:params:xml:ns:caldav", Local: "calendar-home-set"}); fmt.Sprint(got) != "[https://p1-dav.example.com/home/ /rel/]" {
		t.Error(got)
	}
}

func TestEscapeHref(t *testing.T) {
	for in, want := range map[string]string{
		"/a b/c":   "/a%20b/c",
		"/50%/x":   "/50%25/x",
		"/ok%20/":  "/ok%20/",
		"/q{x}|^`": "/q%7Bx%7D%7C%5E%60",
		"/é":       "/%C3%A9",
	} {
		if got := escapeHref(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

func TestPropValueSelfContained(t *testing.T) {
	body := `<D:multistatus xmlns:D="DAV:" xmlns:X="urn:x" xmlns:Y="urn:y"><D:response><D:href>/a</D:href><D:propstat><D:prop>
<X:p><X:in Y:attr="1" plain="&quot;2&quot;" xml:lang="en">t&amp;u<![CDATA[<v>]]><!-- c --><Y:deep/></X:in></X:p>
</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
	rs, err := c.PropFind(ctx, "/a", Depth0, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := rs[0].Prop(xml.Name{Space: "urn:x", Local: "p"})
	want := `<in xmlns="urn:x" xmlns:a0="urn:y" a0:attr="1" plain="&quot;2&quot;" xml:lang="en">t&amp;u&lt;v&gt;<deep xmlns="urn:y"></deep></in>`
	if string(p.Value) != want {
		t.Errorf("value\n%s\nwant\n%s", p.Value, want)
	}
	if p.Text() != "t&u<v>" {
		t.Errorf("text %q", p.Text())
	}
}

func TestDotAndSlashHrefsDropped(t *testing.T) {
	body := `<D:multistatus xmlns:D="DAV:">
<D:response><D:href>/dav/me/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/%2e%2e/%2e%2e/other</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/a%2Fb</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/é%2Fsecret</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/é/%2e%2e/b</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/a b%2Fc</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>https://dav.example.com/dav/me/x/%2E/y</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/ok</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
<D:response><D:href>/dav/me/gone</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>
</D:multistatus>`
	c := newTest(t, "https://dav.example.com/dav/me/", multistatus207(body), nil, nil)
	rs, err := c.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].Path != "/dav/me/ok" {
		t.Errorf("%v", rs)
	}
}

func TestStatNotFoundIn207(t *testing.T) {
	body := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/missing</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
	if _, err := c.Stat(ctx, "/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%v", err)
	}
}

func TestPropstatCondition(t *testing.T) {
	body := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a</D:href>
<D:propstat><D:prop><D:getetag/></D:prop><D:status>HTTP/1.1 403 Forbidden</D:status><D:error><D:cannot-modify-protected-property/></D:error><D:responsedescription> protected </D:responsedescription></D:propstat>
<D:propstat><D:prop><D:displayname/></D:prop></D:propstat>
</D:response></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
	err := c.PropPatch(ctx, "/a", []Prop{TextProp(xml.Name{Space: NS, Local: "getetag"}, "x"), TextProp(xml.Name{Space: NS, Local: "displayname"}, "y")}, nil, nil)
	var me *MultiStatusError
	if !errors.As(err, &me) || len(me.Failed) != 1 {
		t.Fatalf("%v", err)
	}
	f := me.Failed[0]
	if f.Condition.Local != "cannot-modify-protected-property" || f.Description != "protected" || !errors.Is(err, ErrForbidden) {
		t.Errorf("%+v", f)
	}
}
