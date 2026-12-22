package webdav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func ok200(w http.ResponseWriter, r *http.Request) {}

// do sends one GET to u through c.Do, after set changed it.
func do(c *Client, u string, set func(*http.Request)) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	if set != nil {
		set(req)
	}
	resp, err := c.Do(ctx, req)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

// Credentials that a request given to Do brings itself go over plain http
// only with AllowInsecureAuth, as those of Options (#102).
func TestDoInsecureAuth(t *testing.T) {
	field := func(k, v string) func(*http.Request) {
		return func(r *http.Request) { r.Header[k] = []string{v} }
	}
	for _, tc := range []struct {
		name     string
		endpoint string
		url      string
		set      func(*http.Request)
		insecure bool // ErrInsecureAuth without AllowInsecureAuth
		sent     bool // the server sees credentials when it is allowed
	}{
		{"none", "http://dav.example.com/", "http://dav.example.com/x", nil, false, false},
		{"url", "http://dav.example.com/", "http://me:pw@dav.example.com/x", nil, true, true},
		{"url user only", "http://dav.example.com/", "http://token@dav.example.com/x", nil, true, true},
		{"url empty user", "http://dav.example.com/", "http://@dav.example.com/x", nil, false, false},
		{"header", "http://dav.example.com/", "http://dav.example.com/x", field("Authorization", "Bearer t"), true, true},
		{"header, other case", "http://dav.example.com/", "/x", field("aUTHORIZATION", "Bearer t"), true, true},
		{"cookie", "http://dav.example.com/", "/x", field("Cookie", "a=b"), true, true},
		{"proxy", "http://dav.example.com/", "/x", field("Proxy-Authorization", "Basic x"), true, true},
		{"empty header", "http://dav.example.com/", "/x", field("Authorization", ""), false, false},
		{"loopback", "http://127.0.0.1:8080/", "http://me:pw@127.0.0.1:8080/x", nil, false, true},
		{"https", "https://dav.example.com/", "https://me:pw@dav.example.com/x", nil, false, true},
		{"other host", "http://dav.example.com/", "http://me:pw@other.example.net/x", nil, false, false},
	} {
		for _, allow := range []bool{false, true} {
			var s seen
			c := newTest(t, tc.endpoint, ok200, &s, &Options{AllowInsecureAuth: allow})
			err := do(c, tc.url, tc.set)
			if tc.insecure && !allow {
				if !errors.Is(err, ErrInsecureAuth) || len(s.reqs) != 0 {
					t.Errorf("%s: %v, %d requests; want ErrInsecureAuth and none", tc.name, err, len(s.reqs))
				}
				continue
			}
			if err != nil {
				t.Errorf("%s, allow %v: %v", tc.name, allow, err)
				continue
			}
			r, _ := s.last()
			got := false
			for k, v := range r.Header {
				got = got || isCredentialHeader(k) && strings.Join(v, "") != ""
			}
			if got != tc.sent {
				t.Errorf("%s, allow %v: credentials sent %v, want %v", tc.name, allow, got, tc.sent)
			}
			if r.URL.User != nil {
				t.Errorf("%s: the transport gets the URL with its password", tc.name)
			}
		}
	}
}

// The user of a request's URL wins over Options, follows a redirect on
// the same origin, relative or not, and does not reach another site.
func TestDoURLUser(t *testing.T) {
	for _, loc := range []string{"/b", "https://dav.example.com/b", "https://evil.example.net/b"} {
		var s seen
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/a" {
				http.Redirect(w, r, loc, http.StatusTemporaryRedirect)
			}
		}, &s, &Options{Username: "bob", Password: "bpw"})
		if err := do(c, "https://alice:apw@dav.example.com/a", nil); err != nil {
			t.Fatal(err)
		}
		if len(s.reqs) != 2 {
			t.Fatalf("%s: %d requests", loc, len(s.reqs))
		}
		for i, r := range s.reqs {
			u, p, _ := r.BasicAuth()
			want := "alice apw"
			if i == 1 && strings.Contains(loc, "evil") {
				want = " "
			}
			if u+" "+p != want {
				t.Errorf("%s: request %d carries %q", loc, i, u+" "+p)
			}
		}
	}
}

// Once a host that gets no credentials was in between, the request's own
// ones are gone: they may have been meant for it. The Client's do not
// take their place, or the host could have its user do things.
func TestDoCredentialsEnd(t *testing.T) {
	for _, own := range []func(*http.Request){
		func(r *http.Request) { r.URL.User = url.UserPassword("alice", "apw") },
		func(r *http.Request) { r.Header["authorization"] = []string{"Bearer alice"} },
		func(r *http.Request) { r.Header.Set("Cookie", "alice") },
	} {
		var s seen
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Host == "other.example.net" {
				w.Header().Set("Location", "https://dav.example.com/victim")
				w.WriteHeader(307)
			}
		}, &s, &Options{Username: "bob", Password: "bpw"})
		if err := do(c, "https://other.example.net/x", own); err != nil {
			t.Fatal(err)
		}
		if len(s.reqs) != 2 || len(s.reqs[0].Header) != 0 || len(s.reqs[1].Header) != 0 {
			t.Fatalf("%d requests, %v", len(s.reqs), s.reqs[len(s.reqs)-1].Header)
		}
		// A request without credentials of its own is the Client's.
		s.reqs = nil
		if err := do(c, "https://other.example.net/x", nil); err != nil {
			t.Fatal(err)
		}
		if u, _, _ := s.reqs[1].BasicAuth(); u != "bob" {
			t.Errorf("back at the endpoint with %v", s.reqs[1].Header)
		}
	}
}

// URLs whose parts net/http would write so that a proxy or a server reads
// another host are refused.
func TestDoOddURLs(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/", ok200, &s, &Options{Username: "me", Password: "pw"})
	for _, u := range []*url.URL{
		{Scheme: "https", Host: "dav.example.com", Opaque: "//evil.example.net/x"},
		{Scheme: "https", Host: "dav.example.com", Path: ".evil.example.net/x"},
		{Scheme: "https", Host: "dav.example.com", Path: "@evil.example.net/x"},
		{Scheme: "https", Opaque: "dav.example.com/x"},
		{Scheme: "https", Host: "dav.example.com", Path: "/@evil.example/x", RawPath: "%2F@evil.example/x"},
		{Scheme: "https", Host: "dav.example.com", Path: "*"},
		{Path: "/a/b", RawPath: "/a%2Fb"},
		{Scheme: "https", Host: "a\u00adb\u200d.example", Path: "/x"},
	} {
		body := &closeCounter{}
		resp, err := c.Do(ctx, &http.Request{Method: "PUT", URL: u, Body: body})
		if body.n == 0 {
			t.Errorf("%#v: body left open", u)
		}
		if err == nil {
			resp.Body.Close()
		}
		if err == nil || len(s.reqs) != 0 {
			t.Errorf("%#v sent: %v", u, err)
		}
	}
	resp, err := c.Do(ctx, &http.Request{Method: "OPTIONS", URL: &url.URL{Scheme: "https", Host: "dav.example.com", Path: "*"}})
	if err != nil {
		t.Fatalf("OPTIONS *: %v", err)
	}
	resp.Body.Close()
}

type closeCounter struct{ n int }

func (*closeCounter) Read([]byte) (int, error) { return 0, io.EOF }
func (c *closeCounter) Close() error           { c.n++; return nil }

// A Location that net/http cannot parse is not quoted in the error.
func TestLocationHidesPassword(t *testing.T) {
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://me:s3cr3t@h:bad/")
		w.WriteHeader(302)
	}, nil, nil)
	_, _, err := c.Get(ctx, "x")
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("error: %v", err)
	}
}

// The caller's request is not changed.
func TestDoKeepsRequest(t *testing.T) {
	c := newTest(t, "https://dav.bücher.example/", ok200, nil, nil)
	req, err := http.NewRequest("GET", "https://me:pw@dav.bücher.example/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	host := req.Host
	resp, err := c.Do(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if req.URL.User.String() != "me:pw" || req.URL.Host != "dav.bücher.example" || req.Host != host || len(req.Header) != 0 {
		t.Errorf("request changed: %v %q %v", req.URL, req.Host, req.Header)
	}
}

// A Host field set by the caller is sent, but credentials go only when
// the rule gives them to that host too.
func TestDoHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		auth bool
	}{
		{"", true},
		{"dav.example.com", true},
		{"DAV.example.com:8443", true},
		{"p2.example.com", true}, // the same site
		{"other.example.net", false},
		{"other.example.net:8443", false},
		{"evil.example.net/.example.com", false}, // net/http once cut it at the "/"
		{"evil.example.net .example.com", false},
		{"127.0.0.1", false},
		{"dav.example.com:9999", false},
		{"evil.example.net:x.example.com", false},
		{"evil.example.net:80:.example.com:8443", false},
	} {
		var s seen
		c := newTest(t, "https://dav.example.com:8443/", ok200, &s, &Options{Username: "me", Password: "pw"})
		if err := do(c, "https://dav.example.com:8443/x", func(r *http.Request) { r.Host = tc.host }); err != nil {
			t.Fatalf("%q: %v", tc.host, err)
		}
		r, _ := s.last()
		if got := r.Header.Get("Authorization") != ""; got != tc.auth {
			t.Errorf("Host %q: credentials sent %v, want %v", tc.host, got, tc.auth)
		}
		if r.Host != tc.host {
			t.Errorf("Host %q became %q", tc.host, r.Host)
		}
	}
	// Also with a relative URL, and never beyond the first hop.
	var s seen
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			w.Header().Set("Location", "/b")
			w.WriteHeader(307)
		}
	}, &s, &Options{Username: "me", Password: "pw"})
	if err := do(c, "/a", func(r *http.Request) { r.Host = "other.example.net" }); err != nil {
		t.Fatal(err)
	}
	if a, b := s.reqs[0], s.reqs[1]; a.Host != "other.example.net" || a.Header.Get("Authorization") != "" || b.Host != "" || b.Header.Get("Authorization") == "" {
		t.Errorf("hosts %q and %q, credentials %q and %q", a.Host, b.Host, a.Header.Get("Authorization"), b.Header.Get("Authorization"))
	}
}

// A full URL, a redirect and an href with a non-ASCII host are the same
// origin as the endpoint in either form, and a request goes to the ASCII
// form.
func TestIDNHosts(t *testing.T) {
	const ascii = "dav.xn--bcher-kva.example"
	for _, endpoint := range []string{"https://dav.bücher.example/", "https://" + ascii + "/"} {
		var s seen
		c := newTest(t, endpoint, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/a" {
				w.Header().Set("Location", "https://dav.B\u00fccher.example/b")
				w.WriteHeader(307)
			}
		}, &s, &Options{Username: "me", Password: "pw"})
		for _, u := range []string{"https://dav.bücher.example/a", "https://dav.xn--bcher-kva.example/a", "https://p2.bücher.example/b"} {
			s.reqs = nil
			if err := do(c, u, nil); err != nil {
				t.Fatalf("%s: %v", u, err)
			}
			for _, r := range s.reqs {
				if r.Header.Get("Authorization") == "" || !isASCII(r.URL.Host) || !isASCII(r.Host) {
					t.Errorf("%s: %s, Host %q, credentials %q", u, r.URL, r.Host, r.Header.Get("Authorization"))
				}
			}
			rc, _, err := c.Get(ctx, u)
			if err != nil {
				t.Fatalf("Get %s: %v", u, err)
			}
			rc.Close()
			if r, _ := s.last(); r.Header.Get("Authorization") == "" {
				t.Errorf("Get %s: no credentials", u)
			}
		}
		if u, err := c.URL("https://dav.bücher.example:443/x"); err != nil || u.Host != ascii+":443" {
			t.Errorf("URL: %v %v", u, err)
		}
		if u, ok := c.resolveHref(c.endpoint, "https://dav.bücher.example/x"); !ok || c.refOf(u) != "/x" {
			t.Errorf("href: %v %v", u, ok)
		}
		s.reqs = nil
		if err := do(c, "https://bücher.example.net/x", nil); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.last(); r.Header.Get("Authorization") != "" {
			t.Error("credentials sent to another site")
		}
		if err := do(c, "https://a\u00adb\u200d.example/x", nil); err == nil {
			t.Error("bad IDN sent")
		}
		if _, err := c.URL("https://a\u00adb\u200d.example/x"); err == nil {
			t.Error("bad IDN accepted")
		}
	}
}

func TestDiscoverIDN(t *testing.T) {
	var s seen
	opt := &Options{Username: "me", Password: "pw", Client: fakeClient(func(w http.ResponseWriter, r *http.Request) {
		multistatus207(`<D:multistatus xmlns:D="DAV:"><D:response><D:href>/dav/</D:href><D:propstat><D:prop><D:current-user-principal><D:href>/p/</D:href></D:current-user-principal></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)(w, r)
	}, &s), resolver: noDNS{}}
	c, err := DiscoverService(ctx, "caldav", "me@Bücher.example", opt)
	if err != nil {
		t.Fatal(err)
	}
	if h := c.Endpoint().Host; h != "xn--bcher-kva.example" {
		t.Errorf("host %q", h)
	}
}

type noDNS struct{}

func (noDNS) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if !isASCII(name) {
		panic("non-ASCII name looked up")
	}
	return "", nil, errors.New("none")
}
func (noDNS) LookupTXT(context.Context, string) ([]string, error) { return nil, errors.New("none") }

// No error message shows the password of a URL.
func TestErrorsHidePassword(t *testing.T) {
	const pw = "s3cr3t"
	failing := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "dial", URL: r.URL.String(), Err: io.ErrUnexpectedEOF}
	})}
	c, err := New("https://dav.example.com/", &Options{Client: failing})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := New("http://dav.example.com/", &Options{Client: failing})
	if err != nil {
		t.Fatal(err)
	}
	loop := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/again")
		w.WriteHeader(307)
	}, nil, nil)
	for _, u := range []string{
		"https://me:s3cr3t@dav.example.com/x",
		"HTTPS://me:s3cr3t@dav.example.com/x",
		"Https://me:s3cr3t@dav.example.com/x",
		"https://me:s3cr3t@dav.example.com/%zz",
		"https://me:s3cr3t%zz@dav.example.com/",
		"https://me:s3cr3t/x@dav.example.com/", // the port "s3cr3t" is quoted by net/url
		"https://me:a@s3cr3t@dav.example.com/x/../a%2Fb",
		"https://me:s3cr3t@dav.example.com:bad/",
		"https://me:s3cr3t@a\u00adb\u200d.example/",
		"http://me:s3cr3t@dav.example.com/x",
		"ftp://me:s3cr3t@dav.example.com/x",
		"https:me:s3cr3t@dav.example.com/x",
		"//me:s3cr3t@dav.example.com/x",
		"//me:s3cr3t@/x",
		"me:s3cr3t@dav.example.com",
		"me:s3cr3t@dav.example.com/x y",
		"me:s3cr3t://x@h/",
	} {
		_, e1 := New(u, nil)
		_, e2 := DiscoverService(ctx, "caldav", u, &Options{Client: failing, resolver: noDNS{}})
		errs := []error{e1, e2}
		if isFullURL(u) {
			_, e := c.URL(u)
			errs = append(errs, e)
			_, e = c.Stat(ctx, u)
			errs = append(errs, e)
			errs = append(errs, c.Copy(ctx, u, "/y", nil), c.Copy(ctx, "/y", u, nil))
		}
		if req, err := http.NewRequest("GET", u, nil); err == nil {
			for _, c := range []*Client{c, plain, loop} {
				resp, err := c.Do(ctx, req)
				if err == nil {
					resp.Body.Close()
				} else {
					errs = append(errs, err)
				}
			}
		}
		for i, err := range errs {
			if err == nil {
				t.Errorf("%q: error %d is nil", u, i)
				continue
			}
			check := func(err error) {
				if s := fmt.Sprintf("%v %+v", err, err); strings.Contains(s, pw) {
					t.Errorf("%q: error %d shows the password: %s", u, i, s)
				}
			}
			check(err)
			var ue *url.Error
			for e := err; errors.As(e, &ue); e = ue.Err {
				check(errors.New(ue.URL))
			}
		}
	}
	// net/url reads these as a host and a fragment or query.
	for _, u := range []string{
		"ftp://me:2024#s3cr3t@h/x",
		"https://me:#s3cr3t@h/",
		"https://me:?s3cr3t@h/",
		"https://me@example.com:123#s3cr3t@h/",
		"https://me:1@2#s3cr3t@h/",
		"https://jörg_m:12#s3cr3t@h/",
	} {
		failing := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF })}
		_, err := DiscoverService(ctx, "caldav", u, &Options{Client: failing, resolver: noDNS{}})
		errs := []error{err}
		if _, err := New(u, nil); err != nil {
			errs = append(errs, err)
		}
		if req, err := http.NewRequest("GET", u, nil); err == nil {
			c, _ := New("https://dav.example.com/", &Options{Client: failing})
			_, err = c.Do(ctx, req)
			errs = append(errs, err)
		}
		for _, err := range errs {
			if err == nil || strings.Contains(err.Error(), pw) {
				t.Errorf("%q: %v", u, err)
			}
		}
	}
	// What is no password stays readable.
	for _, u := range []string{"https://h:8080/cal/me@example.com/", "me@example.com", "Notes/a b@c", "https://me@h/"} {
		if r := redactRef(u); r != u {
			t.Errorf("redactRef(%q) = %q", u, r)
		}
	}
	if _, err := New("https://me:pw@h/%zz", nil); !strings.Contains(err.Error(), "me:xxxxx@h/%zz") {
		t.Errorf("%v", err)
	}
}
