package webdav

import (
	"bytes"
	"net/url"
	"testing"
)

func FuzzMultistatus(f *testing.F) {
	f.Add([]byte(propfindAll))
	f.Add([]byte(propfindNamed))
	f.Add([]byte(`<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a b</D:href><D:status>HTTP/1.1 404 x</D:status></D:response><D:sync-token>t</D:sync-token></D:multistatus>`))
	c, _ := New("https://dav.example.com/dir/", nil)
	base, _ := url.Parse("https://dav.example.com/dir/")
	f.Fuzz(func(t *testing.T, b []byte) {
		lim := limits{body: 1 << 16, responses: 100, prop: 4096, depth: 32}
		ms, err := parseMultistatus(bytes.NewReader(b), &lim)
		if err != nil {
			return
		}
		rs, err := c.resources(ms, base)
		if err != nil {
			return
		}
		for _, r := range rs {
			r.Info().Name()
			for i := range r.Props {
				r.Props[i].Text()
				var v struct{}
				r.Props[i].Decode(&v)
			}
			if _, err := c.url(r.Path); err != nil {
				t.Fatalf("Path %q not accepted back: %v", r.Path, err)
			}
		}
	})
}

func FuzzErrorBody(f *testing.F) {
	f.Add([]byte(`<D:error xmlns:D="DAV:"><D:lock-token-submitted><D:href>/x</D:href></D:lock-token-submitted></D:error>`))
	f.Add([]byte(`<error xmlns="DAV:"><valid-sync-token/></error>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		parseErrorBody(b)
	})
}

func FuzzHref(f *testing.F) {
	for _, s := range []string{"/a b", "%zz", "https://p1.example.com/x", "//evil.example.org/", "../../x", "/%2F/", "javascript:x", "?q#f", "/dav/é%2Fsecret", "/dav/é/%2e%2e/b", "/a b%2Fc"} {
		f.Add(s)
	}
	c, _ := New("https://dav.example.com/dir/", nil)
	base, _ := url.Parse("https://dav.example.com/dir/sub/")
	f.Fuzz(func(t *testing.T, href string) {
		u, ok := c.resolveHref(base, href)
		if !ok {
			return
		}
		if !c.trusted(u) {
			t.Fatalf("%q resolved to untrusted %s", href, u)
		}
		ref := c.refOf(u)
		v, err := c.url(ref)
		if err != nil {
			t.Fatalf("%q: ref %q not accepted: %v", href, ref, err)
		}
		if !c.trusted(v) {
			t.Fatalf("%q: ref %q goes to untrusted %s", href, ref, v)
		}
		if v.Host != u.Host || v.Path != u.Path {
			t.Fatalf("%q: resolved to %s but its ref %q goes to %s", href, u, ref, v)
		}
	})
}
