package webdav

import (
	"bytes"
	"net/url"
	"strings"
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

// refSegs decodes the segments of a raw path the way the Client should.
func refSegs(raw string) []string {
	segs := strings.Split(raw, "/")
	for i, s := range segs {
		d, err := url.PathUnescape(s)
		if err != nil {
			d, _ = url.PathUnescape(escapeHref(s))
		}
		segs[i] = d
	}
	return segs
}

// dropDots is RFC 3986 remove_dot_segments on a segment list that
// starts with "" (an absolute path).
func dropDots(in []string) []string {
	out := []string{}
	for i, s := range in[1:] {
		last := i == len(in)-2
		switch s {
		case ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, s)
			continue
		}
		if last {
			out = append(out, "")
		}
	}
	return append([]string{""}, out...)
}

// FuzzHref checks that an href the Client accepts gives a Path that leads
// back to the same resource: the decoded segments of the Path are those of
// the href resolved by hand against the base.
func FuzzHref(f *testing.F) {
	for _, s := range []string{"/a b", "%zz", "https://p1.example.com/x", "//evil.example.org/", "../../x", "/%2F/", "javascript:x", "?q#f", "/dav/é%2Fsecret", "/dav/é/%2e%2e/b", "/a b%2Fc", "x", "", "."} {
		f.Add("dir/sub/", s)
		f.Add("dav/me/a%2Fb/", s)
	}
	c, _ := New("https://dav.example.com/dir/", nil)
	f.Fuzz(func(t *testing.T, baseRaw, href string) {
		// A base is a URL the Client built or a redirect target it
		// accepted; both pass rawSegmentsOK.
		if !rawSegmentsOK("/"+baseRaw) || strings.ContainsAny(baseRaw, "?#") {
			return
		}
		base, err := url.Parse("https://dav.example.com/" + baseRaw)
		if err != nil || !plainPath(base) {
			return
		}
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
		if !c.trusted(v) || v.Host != u.Host {
			t.Fatalf("%q: ref %q goes to %s", href, ref, v)
		}
		p := href
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
		if strings.HasPrefix(p, "//") || strings.Contains(strings.SplitN(p, "/", 2)[0], ":") {
			return // other authority or scheme: not resolved by hand here
		}
		var want []string
		switch {
		case strings.HasPrefix(p, "/"):
			want = refSegs(p)
		case p == "":
			want = refSegs(base.EscapedPath())
		default:
			b := refSegs(base.EscapedPath())
			want = append(b[:len(b)-1], refSegs(p)...)
		}
		want = dropDots(want)
		if got := strings.Split(v.Path, "/"); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("base %q href %q: Path %q leads to segments %q, want %q", baseRaw, href, ref, got, want)
		}
	})
}

func FuzzLockDiscovery(f *testing.F) {
	f.Add([]byte(rfc4918Lock))
	f.Add([]byte(`<D:prop xmlns:D="DAV:"><D:lockdiscovery><D:activelock><D:timeout>Second-99999999999999999999</D:timeout></D:activelock></D:lockdiscovery></D:prop>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		lim := limits{body: 1 << 16, responses: 100, prop: 4096, depth: 32}
		parseLockDiscovery(b, &lim)
	})
}
