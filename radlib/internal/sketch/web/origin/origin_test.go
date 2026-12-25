package origin

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/url"
)

// The tables below come from the URL Standard (4.7 "origin"), the HTML
// Standard (7.1 "Origin", 7.5 sandboxing), Secure Contexts, Fetch Metadata
// and RFC 6454, with the web-platform-tests directories named per test.

func mustURL(t testing.TB, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", s, err)
	}
	return u
}

func mustTuple(t testing.TB, scheme, host string, port int) Origin {
	t.Helper()
	o, ok := NewTuple(scheme, host, port)
	if !ok {
		t.Fatalf("NewTuple(%q, %q, %d) failed", scheme, host, port)
	}
	return o
}

// org parses s and returns its origin under the zero Resolver.
func org(t testing.TB, s string) Origin {
	t.Helper()
	return Resolver{}.FromURL(mustURL(t, s))
}

// mapStore is a BlobStore over a map of serialized blob URLs.
type mapStore map[string]StorageKey

func (m mapStore) BlobKey(u *url.URL) (StorageKey, bool) {
	k, ok := m[u.String()]
	return k, ok
}

// innerStore answers every blob: URL whose embedded URL is http(s) with
// that URL's origin: the store a browser would hold when each blob URL was
// created by the origin it names. It lets the WPT expectations for blob:
// URLs, which assume a live entry, run through FromBlobURL.
type innerStore struct{}

func (innerStore) BlobKey(u *url.URL) (StorageKey, bool) {
	inner, err := url.Parse(u.Pathname())
	if err != nil || inner.Scheme != "http" && inner.Scheme != "https" {
		return StorageKey{}, false
	}
	return StorageKey{Origin: Resolver{}.FromURL(inner)}, true
}

// TestSerialize: URL Standard 4.7 and HTML 7.1.1. Input is a URL, want is
// the ASCII serialization.
func TestSerialize(t *testing.T) {
	r := Resolver{Blobs: innerStore{}}
	tests := []struct {
		in, want string
		opaque   bool
		reason   Reason
	}{
		{"https://example.com/path?q#f", "https://example.com", false, 0},
		{"http://example.com:80/", "http://example.com", false, 0}, // default port dropped
		{"http://example.com:8080/", "http://example.com:8080", false, 0},
		{"https://EXAMPLE.com./", "https://example.com.", false, 0}, // host normalized, trailing dot kept
		{"http://[::1]:3000/", "http://[::1]:3000", false, 0},
		{"http://[0:0::1]/", "http://[::1]", false, 0},
		{"http://0x7f.1/", "http://127.0.0.1", false, 0},
		{"ws://example.com/", "ws://example.com", false, 0},
		{"wss://example.com:443/", "wss://example.com", false, 0},
		{"ws://example.com:443/", "ws://example.com:443", false, 0},
		{"ftp://example.com/", "ftp://example.com", false, 0},
		{"ftp://example.com:21/", "ftp://example.com", false, 0},
		{"https://user:pw@example.com/", "https://example.com", false, 0}, // credentials never serialized
		{"http://例え.jp/", "http://xn--r8jz45g.jp", false, 0},
		{"https://example.com:0/", "https://example.com:0", false, 0},
		{"data:text/html,hi", "null", true, ReasonData},
		{"about:blank", "null", true, ReasonAboutBlank},
		{"about:srcdoc", "null", true, ReasonAboutBlank},
		{"javascript:alert(1)", "null", true, ReasonOpaqueURL},
		{"mailto:a@b.example", "null", true, ReasonOpaqueURL},
		{"foo://example.com/", "null", true, ReasonOpaqueURL},
		{"file:///etc/passwd", "null", true, ReasonFile},                   // FileOpaque policy
		{"blob:https://example.com/uuid", "https://example.com", false, 0}, // store entry
		{"blob:null/uuid", "null", true, ReasonBlobUnknown},
		{"blob:ftp://example.com/uuid", "null", true, ReasonBlobUnknown}, // only http(s) inner
		{"blob:blob:https://a.example/u/u", "null", true, ReasonBlobUnknown},
	}
	for _, tt := range tests {
		o := r.FromURL(mustURL(t, tt.in))
		if got := o.Serialize(); got != tt.want {
			t.Errorf("%q: Serialize = %q, want %q", tt.in, got, tt.want)
		}
		if o.String() != o.Serialize() {
			t.Errorf("%q: String differs from Serialize", tt.in)
		}
		if !o.IsValid() || o.IsOpaque() != tt.opaque || o.Reason() != tt.reason {
			t.Errorf("%q: valid %v opaque %v reason %v, want opaque %v reason %v",
				tt.in, o.IsValid(), o.IsOpaque(), o.Reason(), tt.opaque, tt.reason)
		}
		if !tt.opaque && o.Serialize() != mustURL(t, tt.in).Origin() {
			t.Errorf("%q: disagrees with url.URL.Origin %q", tt.in, mustURL(t, tt.in).Origin())
		}
	}

	// Without a store the embedded URL is not trusted.
	if o := (Resolver{}).FromURL(mustURL(t, "blob:https://example.com/uuid")); !o.IsOpaque() || o.Reason() != ReasonBlobUnknown {
		t.Errorf("blob: without a store: %v %v, want opaque ReasonBlobUnknown", o, o.Reason())
	}
	// FileSameHost: every file: URL is the tuple ("file", "", -1).
	f := Resolver{File: FileSameHost}.FromURL(mustURL(t, "file:///etc/passwd"))
	if f.IsOpaque() || f.Serialize() != "file://" || f.Scheme() != "file" || f.Host() != "" || f.Port() != -1 {
		t.Errorf("FileSameHost: %q opaque %v", f.Serialize(), f.IsOpaque())
	}
	if o := (Resolver{}).FromURL(nil); o.IsValid() {
		t.Error("FromURL(nil) is valid")
	}
}

// TestAccessors: Scheme, Host, Port, Precursor.
func TestAccessors(t *testing.T) {
	o := org(t, "https://[::1]:8443/x")
	if o.Scheme() != "https" || o.Host() != "[::1]" || o.Port() != 8443 {
		t.Errorf("got %q %q %d", o.Scheme(), o.Host(), o.Port())
	}
	if !o.Precursor().SameOrigin(o) {
		t.Error("tuple Precursor is not itself")
	}
	op := NewOpaque(o, ReasonSandbox)
	if op.Scheme() != "" || op.Host() != "" || op.Port() != -1 {
		t.Errorf("opaque accessors: %q %q %d", op.Scheme(), op.Host(), op.Port())
	}
	if !op.Precursor().SameOrigin(o) || op.Precursor().IsOpaque() {
		t.Errorf("opaque Precursor = %v, want %v", op.Precursor(), o)
	}
	// An opaque precursor passes on its own precursor.
	op2 := NewOpaque(op, ReasonSandbox)
	if !op2.Precursor().SameOrigin(o) {
		t.Errorf("chained Precursor = %v, want %v", op2.Precursor(), o)
	}
	if p := NewOpaque(Origin{}, ReasonData).Precursor(); p.IsValid() {
		t.Errorf("Precursor of opaque without one = %v", p)
	}
	if NewOpaque(Origin{}, ReasonNone).Reason() != ReasonUnique || NewOpaque(Origin{}, 200).Reason() != ReasonUnique {
		t.Error("ReasonNone or unknown reason not normalized to ReasonUnique")
	}
	var z Origin
	if z.Precursor().IsValid() || z.Port() != -1 || z.Reason() != ReasonNone {
		t.Error("zero Origin accessors")
	}
}

// TestNewTuple: construction and validation.
func TestNewTuple(t *testing.T) {
	tests := []struct {
		scheme, host string
		port         int
		want         string // "" means rejected
	}{
		{"https", "a.example", 443, "https://a.example"},
		{"https", "a.example", -1, "https://a.example"},
		{"https", "a.example", 8443, "https://a.example:8443"},
		{"http", "a.example", 0, "http://a.example:0"},
		{"http", "a.example", 65535, "http://a.example:65535"},
		{"http", "127.0.0.1", 80, "http://127.0.0.1"},
		{"http", "[::1]", -1, "http://[::1]"},
		{"ws", "a.example", 80, "ws://a.example"},
		{"file", "", -1, "file://"},
		{"file", "server", -1, "file://server"},
		{"chrome-extension", "abcdef", -1, "chrome-extension://abcdef"},
		{"x+y.z-1", "", -1, "x+y.z-1://"},
		{"", "a.example", -1, ""},
		{"https", "", -1, ""},          // special scheme needs a host
		{"HTTPS", "a.example", -1, ""}, // not lowercase
		{"1http", "a.example", -1, ""}, // scheme starts with a digit
		{"ht tp", "a.example", -1, ""},
		{"https", "A.example", -1, ""}, // not serialized
		{"https", "例え.jp", -1, ""},     // not serialized (Punycode is)
		{"https", "xn--r8jz45g.jp", -1, "https://xn--r8jz45g.jp"},
		{"https", "a.example:80", -1, ""}, // port in host
		{"https", "a.example/", -1, ""},
		{"https", "u@a.example", -1, ""},
		{"https", "0x7f.1", -1, ""}, // IPv4 not in dotted decimal
		{"https", "[0::1]", -1, ""}, // IPv6 not compressed
		{"https", "::1", -1, ""},
		{"https", "a.example", -2, ""},
		{"https", "a.example", 65536, ""},
		{"https", "a.example", math.MaxInt, ""}, // int32 of it is -1 on 64-bit
		{"https", "a.example", math.MinInt, ""},
		{"file", "", 8080, ""},
		{strings.Repeat("a", maxScheme+1), "", -1, ""},
		{"https", strings.Repeat("a", maxHost+1), -1, ""},
		{"https", strings.Repeat("a", maxHost), -1, "https://" + strings.Repeat("a", maxHost)},
	}
	if strconv.IntSize == 64 {
		shift := 32
		// Would be the default port 443 if truncated to int32.
		tests = append(tests, struct {
			scheme, host string
			port         int
			want         string
		}{"https", "a.example", 1<<shift + 443, ""})
	}
	for _, tt := range tests {
		o, ok := NewTuple(tt.scheme, tt.host, tt.port)
		if tt.want == "" {
			if ok || o.IsValid() {
				t.Errorf("NewTuple(%q, %q, %d) = %q, want rejection", tt.scheme, tt.host, tt.port, o)
			}
			continue
		}
		if !ok || o.Serialize() != tt.want || o.IsOpaque() {
			t.Errorf("NewTuple(%q, %q, %d) = %q, %v, want %q", tt.scheme, tt.host, tt.port, o, ok, tt.want)
		}
	}
}

// TestSameOrigin: HTML 7.1.1 "same origin". WPT html/browsers/origin
// and url/origin tests.
func TestSameOrigin(t *testing.T) {
	same := [][2]string{
		{"https://a.example/", "https://a.example:443/"},
		{"https://a.example/", "https://A.EXAMPLE/"}, // host lowercased by the URL parser
		{"https://a.example/x?y", "https://u:p@a.example/z#w"},
		{"http://[::1]/", "http://[0:0:0:0:0:0:0:1]:80/"},
		{"http://127.0.0.1/", "http://2130706433/"},
		{"http://xn--r8jz45g.jp/", "http://例え.jp/"},
	}
	diff := [][2]string{
		{"https://a.example/", "http://a.example/"},       // scheme
		{"https://a.example/", "https://a.example:8443/"}, // port
		{"https://a.example/", "https://www.a.example/"},  // host
		{"https://a.example/", "https://a.example./"},     // trailing dot
		{"http://a.example/", "ws://a.example/"},
		{"data:,", "data:,"}, // distinct opaque origins
		{"about:blank", "about:blank"},
		{"https://a.example/", "data:,"},
	}
	for _, p := range same {
		a, b := org(t, p[0]), org(t, p[1])
		if !a.SameOrigin(b) || !b.SameOrigin(a) || a.Key() != b.Key() {
			t.Errorf("%q vs %q: not same origin", p[0], p[1])
		}
	}
	for _, p := range diff {
		a, b := org(t, p[0]), org(t, p[1])
		if a.SameOrigin(b) || b.SameOrigin(a) || a.Key() == b.Key() {
			t.Errorf("%q vs %q: same origin", p[0], p[1])
		}
	}

	o := NewOpaque(Origin{}, ReasonUnique)
	cp := o
	if !o.SameOrigin(cp) || !o.SameOrigin(o) {
		t.Error("opaque origin not same-origin with its copy")
	}
	if NewOpaque(Origin{}, ReasonUnique).SameOrigin(NewOpaque(Origin{}, ReasonUnique)) {
		t.Error("two NewOpaque origins are same-origin")
	}
	// Same nonce, different precursor and reason: same origin and key; == differs.
	other := NewOpaqueFromNonce(o.nonce, org(t, "https://a.example/"), ReasonSandbox)
	if !o.SameOrigin(other) || o.Key() != other.Key() || o == other {
		t.Errorf("same-nonce copy: SameOrigin %v, Key equal %v, == %v", o.SameOrigin(other), o.Key() == other.Key(), o == other)
	}
	if NewOpaqueFromNonce([16]byte{}, org(t, "https://a.example/"), ReasonSandbox).IsValid() {
		t.Error("zero nonce gave a valid origin")
	}
	tup := org(t, "https://a.example/")
	if (Origin{}).SameOrigin(tup) || tup.SameOrigin(Origin{}) || o.SameOrigin(tup) || tup.SameOrigin(o) {
		t.Error("zero or opaque origin same-origin with a tuple")
	}
	// IPC keeps identity.
	b, err := o.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var back Origin
	if err := back.UnmarshalBinary(b); err != nil || !back.SameOrigin(o) {
		t.Errorf("opaque origin after IPC: %v, SameOrigin %v", err, back.SameOrigin(o))
	}
	// file: policy.
	fa, fb := mustURL(t, "file:///a"), mustURL(t, "file:///b")
	if r := (Resolver{File: FileOpaque}); r.FromURL(fa).SameOrigin(r.FromURL(fb)) {
		t.Error("FileOpaque: file:///a same origin as file:///b")
	}
	if r := (Resolver{File: FileSameHost}); !r.FromURL(fa).SameOrigin(r.FromURL(fb)) {
		t.Error("FileSameHost: file:///a not same origin as file:///b")
	}
}

// TestSameSite: HTML 7.1.1 "schemelessly same site" / "same site", RFC
// 6265bis 5.2, web-platform-tests cookies/samesite and fetch/metadata
// (sec-fetch-site). Registrable domains come from net/psl.
func TestSameSite(t *testing.T) {
	tests := []struct {
		a, b                 string
		sameSite, schemeless bool
	}{
		{"https://a.example.com", "https://b.example.com", true, true}, // eTLD+1 example.com
		{"https://a.example.com", "http://a.example.com", false, true}, // scheme
		{"https://a.example.com:8443", "https://a.example.com", true, true},
		{"https://example.com", "https://www.example.com", true, true},
		{"https://foo.github.io", "https://bar.github.io", false, false}, // private-section suffix
		{"https://x.foo.github.io", "https://foo.github.io", true, true},
		{"https://a.blogspot.com", "https://b.blogspot.com", false, false}, // private section
		{"https://a.co.uk", "https://b.co.uk", false, false},               // ICANN suffix
		{"https://x.a.co.uk", "https://y.a.co.uk", true, true},
		{"https://a.ck", "https://b.ck", false, false},                   // *.ck wildcard
		{"https://www.ck", "https://x.www.ck", true, true},               // !www.ck exception
		{"https://a.kawasaki.jp", "https://b.kawasaki.jp", false, false}, // *.kawasaki.jp
		{"https://city.kawasaki.jp", "https://x.city.kawasaki.jp", true, true},
		{"https://localhost", "https://localhost:3000", true, true},  // host itself
		{"https://a.localhost", "https://b.localhost", false, false}, // implicit * rule: localhost is a suffix
		{"https://127.0.0.1", "https://127.0.0.1:8080", true, true},
		{"https://127.0.0.1", "https://127.0.0.2", false, false}, // IPs: whole address
		{"https://1.2.3.4", "https://5.2.3.4", false, false},
		{"https://[::1]", "https://[::1]:1", true, true},
		{"https://[::1]", "https://[::2]", false, false},
		{"https://com", "https://com", true, true}, // public suffix itself: host compared
		{"https://com", "https://example.com", false, false},
		{"https://github.io", "https://github.io:1", true, true},
		{"https://example.com", "https://example.com.", false, false}, // trailing dot differs
		{"https://a.example.com.", "https://b.example.com.", true, true},
		{"https://xn--r8jz45g.jp", "https://例え.jp", true, true}, // IDN: same after parsing
		{"https://xn--r8jz45g.jp", "http://例え.jp", false, true}, // scheme differs
		{"https://a.xn--r8jz45g.jp", "https://b.例え.jp", true, true},
		{"https://a.xn--fiqs8s", "https://b.中国", false, false}, // IDN public suffix
		{"https://x.a.xn--fiqs8s", "https://y.a.中国", true, true},
		{"https://a.example", "wss://a.example", false, true},
	}
	for _, tt := range tests {
		a, b := org(t, tt.a), org(t, tt.b)
		if got := a.SameSite(b); got != tt.sameSite || b.SameSite(a) != got {
			t.Errorf("%q vs %q: SameSite %v, want %v", tt.a, tt.b, got, tt.sameSite)
		}
		if got := a.SameSiteSchemeless(b); got != tt.schemeless || b.SameSiteSchemeless(a) != got {
			t.Errorf("%q vs %q: SameSiteSchemeless %v, want %v", tt.a, tt.b, got, tt.schemeless)
		}
		if got := a.Site() == b.Site(); got != tt.sameSite {
			t.Errorf("%q vs %q: Site equality %v, want %v", tt.a, tt.b, got, tt.sameSite)
		}
	}

	d := org(t, "data:,")
	tup := org(t, "https://example.com")
	if d.SameSite(tup) || tup.SameSite(d) || d.SameSiteSchemeless(tup) || tup.SameSiteSchemeless(d) {
		t.Error("opaque origin same-site with a tuple")
	}
	if !d.SameSite(d) || !d.SameSiteSchemeless(d) {
		t.Error("opaque origin not same-site with itself")
	}
	if d.SameSite(org(t, "data:,")) {
		t.Error("two opaque origins same-site")
	}
	var z Origin
	if z.SameSiteSchemeless(z) || z.SameSiteSchemeless(tup) || tup.SameSiteSchemeless(z) {
		t.Error("zero origin schemelessly same-site")
	}

	// Empty hosts: only an empty-host tuple of the same scheme.
	file := Resolver{File: FileSameHost}.FromURL(mustURL(t, "file:///x"))
	foo := mustTuple(t, "foo", "", -1)
	bar := mustTuple(t, "bar", "", -1)
	emptyHost := []struct {
		a, b Origin
		want bool
	}{
		{file, file, true},
		{file, Resolver{File: FileSameHost}.FromURL(mustURL(t, "file:///y")), true},
		{foo, foo, true},
		{file, foo, false},
		{foo, bar, false},
		{file, mustTuple(t, "file", "server", -1), false},
		{foo, mustTuple(t, "foo", "x", -1), false},
	}
	for _, tt := range emptyHost {
		if got := tt.a.SameSiteSchemeless(tt.b); got != tt.want || tt.b.SameSiteSchemeless(tt.a) != got {
			t.Errorf("%q vs %q: SameSiteSchemeless %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := tt.a.SameSite(tt.b); got != tt.want {
			t.Errorf("%q vs %q: SameSite %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}

	// Hosts net/psl cannot judge (empty labels) are their own site.
	x := mustTuple(t, "https", "x..example.com", -1)
	if x.SameSite(org(t, "https://example.com")) || x.SameSite(mustTuple(t, "https", "y..example.com", -1)) ||
		!x.SameSite(mustTuple(t, "https", "x..example.com", 8443)) || x.Site().Serialize() != "https://x..example.com" {
		t.Errorf("empty-label host: site %q", x.Site())
	}
}

// TestSiteKey: Site is comparable and stable.
func TestSiteKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://a.example.com/", "https://example.com"},
		{"https://a.b.example.co.uk:8443/", "https://example.co.uk"},
		{"https://foo.github.io/", "https://foo.github.io"},
		{"https://x.foo.github.io/", "https://foo.github.io"},
		{"https://github.io/", "https://github.io"},
		{"http://127.0.0.1:8080/", "http://127.0.0.1"},
		{"http://[::1]/", "http://[::1]"},
		{"http://localhost/", "http://localhost"},
		{"http://a.b.例え.jp/", "http://xn--r8jz45g.jp"},
		{"http://a.b.中国/", "http://b.xn--fiqs8s"},
		{"https://a.example.com./", "https://example.com."},
		{"https://com./", "https://com."},
		{"data:,", "null"},
	}
	for _, tt := range tests {
		s := org(t, tt.in).Site()
		if got := s.Serialize(); got != tt.want || s.String() != got {
			t.Errorf("%q: Site = %q, want %q", tt.in, got, tt.want)
		}
	}
	a, b := org(t, "https://a.example.com").Site(), org(t, "https://b.example.com").Site()
	if a != b || !a.Same(b) || a.Scheme() != "https" || a.IsOpaque() || !a.IsValid() {
		t.Error("tuple sites of one registrable domain differ")
	}
	m := map[Site]int{a: 1}
	if m[b] != 1 {
		t.Error("Site does not work as a map key")
	}
	o1, o2 := org(t, "data:,"), org(t, "data:,")
	if o1.Site() == o2.Site() || o1.Site().Same(o2.Site()) || !o1.Site().Same(o1.Site()) || !o1.Site().IsOpaque() || o1.Site().Scheme() != "" {
		t.Error("opaque sites")
	}
	if (Origin{}).Site().IsValid() || (Site{}).Serialize() != "null" {
		t.Error("zero Origin has a valid Site")
	}

	hosts := []struct{ scheme, host, want string }{
		{"https", "a.example.com", "https://example.com"},
		{"https", "A.Example.COM", "https://example.com"},
		{"https", "a.例え.jp", "https://xn--r8jz45g.jp"},
		{"https", "a.b.中国", "https://b.xn--fiqs8s"},
		{"http", "127.0.0.1", "http://127.0.0.1"},
		{"http", "0x7f.0.0.1", "http://127.0.0.1"},
		{"http", "[::1]", "http://[::1]"},
		{"http", "[0::1]", "http://[::1]"},
		{"https", "a.example:443", "null"},
		{"https", "", "null"},
		{"", "a.example", "null"},
		{"HTTPS", "a.example", "null"},
		{"https", "a b", "null"},
		{"http", "a..example.com", "http://a..example.com"}, // empty label: the list cannot judge it
		{"http", "000000000..", "http://000000000.."},       // found by FuzzUnmarshalBinary
	}
	for _, tt := range hosts {
		s := SiteFromHost(tt.scheme, tt.host)
		if got := s.Serialize(); got != tt.want {
			t.Errorf("SiteFromHost(%q, %q) = %q, want %q", tt.scheme, tt.host, got, tt.want)
		}
		if tt.want == "null" && s.IsValid() {
			t.Errorf("SiteFromHost(%q, %q) is valid", tt.scheme, tt.host)
		}
	}
	if SiteFromHost("https", "a.example.com") != org(t, "https://b.example.com").Site() {
		t.Error("SiteFromHost disagrees with Origin.Site")
	}
}

// TestInherit: HTML 7.1.2 and 7.3.1 (navigating) / about:blank handling.
func TestInherit(t *testing.T) {
	creator := org(t, "https://a.example")
	blobURL := "blob:https://a.example/uuid"
	store := mapStore{blobURL: {Origin: creator}}
	r := Resolver{Blobs: store}

	for _, in := range []string{"about:blank", "about:srcdoc", "about:blank?x#y", "about:blank#frag"} {
		if got := r.Inherit(mustURL(t, in), creator); !got.SameOrigin(creator) {
			t.Errorf("%q from %v: got %v", in, creator, got)
		}
	}
	op := NewOpaque(creator, ReasonSandbox)
	if got := r.Inherit(mustURL(t, "about:blank"), op); !got.SameOrigin(op) {
		t.Error("about:blank does not inherit an opaque creator")
	}
	if got := r.Inherit(mustURL(t, "about:blank"), Origin{}); !got.IsOpaque() || got.Reason() != ReasonAboutBlank {
		t.Errorf("about:blank with zero creator: %v %v", got, got.Reason())
	}
	for _, in := range []string{"about:blanks", "about:foo", "about://h/blank"} {
		if got := r.Inherit(mustURL(t, in), creator); got.SameOrigin(creator) {
			t.Errorf("%q inherited", in)
		}
	}
	if got := r.Inherit(mustURL(t, "data:text/html,x"), creator); !got.IsOpaque() || got.SameOrigin(creator) || got.Reason() != ReasonData {
		t.Errorf("data: inherited: %v", got)
	}
	if got := r.Inherit(mustURL(t, blobURL), Origin{}); !got.SameOrigin(creator) {
		t.Errorf("blob with entry: %v", got)
	}
	revoked := Resolver{Blobs: mapStore{}}
	if got := revoked.Inherit(mustURL(t, blobURL), creator); !got.IsOpaque() || got.Reason() != ReasonBlobUnknown {
		t.Errorf("revoked blob: %v %v", got, got.Reason())
	}
	if got := r.Inherit(mustURL(t, "blob:https://victim.example/forged"), creator); !got.IsOpaque() || got.Reason() != ReasonBlobUnknown {
		t.Errorf("forged blob: %v", got)
	}
	if got := r.Inherit(mustURL(t, "https://b.example/"), creator); !got.SameOrigin(org(t, "https://b.example")) {
		t.Errorf("https: %v", got)
	}
	// A store entry with an invalid creator fails closed.
	bad := Resolver{Blobs: mapStore{blobURL: {}}}
	if got := bad.FromBlobURL(mustURL(t, blobURL)); !got.IsOpaque() {
		t.Errorf("entry with zero origin: %v", got)
	}
	if got := r.FromBlobURL(mustURL(t, "https://a.example/uuid")); !got.IsOpaque() {
		t.Errorf("FromBlobURL on https: %v", got)
	}
	if got := r.FromBlobURL(nil); !got.IsOpaque() {
		t.Errorf("FromBlobURL(nil): %v", got)
	}
}

// TestSandbox: HTML 7.5 sandboxing. WPT html/browsers/sandboxing.
func TestSandbox(t *testing.T) {
	parent := org(t, "https://a.example")
	if got := ForSandbox(parent, 0); !got.SameOrigin(parent) {
		t.Error("no flags changed the origin")
	}
	if got := ForSandbox(parent, SandboxScripts|SandboxForms|SandboxPopups|SandboxTopNav|SandboxDownloads); !got.SameOrigin(parent) {
		t.Error("non-origin flags changed the origin")
	}
	s1 := ForSandbox(parent, SandboxOrigin)
	s2 := ForSandbox(parent, SandboxOrigin|SandboxScripts)
	if !s1.IsOpaque() || s1.Reason() != ReasonSandbox || !s1.Precursor().SameOrigin(parent) {
		t.Errorf("sandboxed: %v %v precursor %v", s1, s1.Reason(), s1.Precursor())
	}
	if s1.SameOrigin(s2) {
		t.Error("two sandboxed loads share an origin")
	}
	if s1.SameOrigin(parent) || s1.SameSite(parent) || Relate(parent, s1) != RelCrossSite {
		t.Error("sandboxed origin not cross-origin and cross-site to its parent")
	}
	if ForSandbox(Origin{}, 0).IsValid() {
		t.Error("ForSandbox made the zero origin valid")
	}
}

// TestFromHeader: Origin request header grammar (RFC 6454 7.1, Fetch
// "serializing a request origin").
func TestFromHeader(t *testing.T) {
	ok := []string{
		"https://a.example",
		"https://a.example:8443",
		"http://a.example",
		"http://127.0.0.1:8080",
		"http://[::1]",
		"ws://a.example",
		"wss://a.example:8443",
		"ftp://a.example",
		"https://xn--r8jz45g.jp",
		"https://a.example.",
	}
	bad := []string{
		"",
		"Null",
		"NULL",
		" null",
		"null ",
		"https://a.example/",    // path
		"https://a.example/x",   // path
		"https://a.example?q",   // query
		"https://a.example#f",   // fragment
		"https://u@a.example",   // userinfo
		"https://u:p@a.example", // userinfo
		"a.example",             // no scheme
		"//a.example",
		"https://a.example https://b.example", // list
		"https://a.example,https://b.example",
		"https://A.example",       // not serialized
		"HTTPS://a.example",       // not serialized
		"https://a.example:443",   // default port
		"https://a.example:08443", // not serialized
		"https://a.example:",
		"https://a.example:99999",
		"https://例え.jp",
		"https://[0::1]",
		"https://0x7f.1",
		" https://a.example",
		"https://a.example\t",
		"https://a.ex\nample",
		"https:/a.example",
		"https:a.example",
		"https://",
		"file://",
		"file:///etc",
		"data:,",
		"blob:https://a.example/uuid",
		"javascript:1",
		"chrome-extension://abc",
		"foo://a.example",
		"https://a.example\x00",
		"https://" + strings.Repeat("a", maxHeader),
	}
	for _, v := range ok {
		o, good := FromHeader(v)
		if !good || o.IsOpaque() || o.Serialize() != v {
			t.Errorf("FromHeader(%q) = %q, %v", v, o, good)
		}
		if want := org(t, v); !o.SameOrigin(want) {
			t.Errorf("FromHeader(%q) not same origin as the URL's origin", v)
		}
	}
	for _, v := range bad {
		if o, good := FromHeader(v); good || o.IsValid() {
			t.Errorf("FromHeader(%q) = %q, %v, want failure", v, o, good)
		}
	}
	n1, ok1 := FromHeader("null")
	n2, ok2 := FromHeader("null")
	if !ok1 || !ok2 || !n1.IsOpaque() || n1.SameOrigin(n2) || n1.Serialize() != "null" {
		t.Error(`"null": want distinct opaque origins`)
	}
	for _, v := range []string{"https://a.example", "null"} {
		o, _ := FromHeader(v)
		if o.SameOrigin(Origin{}) || o.SameOrigin(org(t, "data:,")) {
			t.Errorf("FromHeader(%q) same-origin with zero or unrelated opaque", v)
		}
	}
	// The longest accepted header still marshals.
	long := "https://" + strings.Repeat("a", maxHost) + ":65535"
	if o, good := FromHeader(long); !good {
		t.Error("longest valid header rejected")
	} else if _, err := o.MarshalBinary(); err != nil {
		t.Errorf("longest header does not marshal: %v", err)
	}
}

// TestPotentiallyTrustworthy: Secure Contexts 3.1.
func TestPotentiallyTrustworthy(t *testing.T) {
	yes := []string{
		"https://a.example", "wss://a.example",
		"http://localhost", "http://foo.localhost", "http://localhost.", "ws://a.b.localhost.",
		"http://LOCALHOST",
		"http://127.0.0.1", "http://[::1]", "http://127.1.2.3", "http://127.255.255.255:8080",
	}
	no := []string{
		"http://a.example", "ws://a.example", "ftp://a.example",
		"http://localhost.example", "http://localhostx", "http://xlocalhost",
		"http://128.0.0.1", "http://126.0.0.1", "http://[::2]", "http://[::ffff:127.0.0.1]",
		"http://0.0.0.0",
		"data:,", "about:blank", "javascript:1",
	}
	for _, s := range yes {
		if !org(t, s).IsPotentiallyTrustworthy() {
			t.Errorf("%q not trustworthy", s)
		}
	}
	for _, s := range no {
		if org(t, s).IsPotentiallyTrustworthy() {
			t.Errorf("%q trustworthy", s)
		}
	}
	if o := org(t, "file:///x"); !o.IsPotentiallyTrustworthy() || o.Reason() != ReasonFile {
		t.Error("file: origin (ReasonFile) not trustworthy")
	}
	if !(Resolver{File: FileSameHost}).FromURL(mustURL(t, "file:///x")).IsPotentiallyTrustworthy() {
		t.Error("file: tuple not trustworthy")
	}
	if NewOpaque(org(t, "https://a.example"), ReasonSandbox).IsPotentiallyTrustworthy() {
		t.Error("sandboxed opaque origin trustworthy")
	}
	if (Origin{}).IsPotentiallyTrustworthy() {
		t.Error("zero origin trustworthy")
	}
}

// TestPotentiallyTrustworthyURL: Secure Contexts "potentially trustworthy
// URL".
func TestPotentiallyTrustworthyURL(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"about:blank", true},
		{"about:srcdoc", true},
		{"about:blank#x", true},
		{"about:config", false},
		{"data:text/html,hi", true},
		{"file:///x", true},
		{"blob:https://a.example/uuid", true}, // embedded https
		{"blob:http://a.example/uuid", false},
		{"blob:http://localhost/uuid", true},
		{"blob:file:///x/uuid", true},
		{"blob:null/uuid", false},
		{"blob:data:,x", false},
		{"blob:blob:https://a.example/u", false},
		{"blob:wss://a.example/u", false}, // blob: origins are http(s) only
		{"filesystem:https://a.example/temporary/x", true},
		{"filesystem:http://a.example/temporary/x", false},
		{"https://a.example/", true},
		{"wss://a.example/", true},
		{"http://localhost/", true},
		{"http://[::1]/", true},
		{"http://127.0.0.1/", true},
		{"http://a.example/", false},
		{"ws://a.example/", false},
		{"ftp://a.example/", false},
		{"javascript:1", false},
		{"foo://localhost/", false},
	}
	for _, tt := range tests {
		if got := IsPotentiallyTrustworthyURL(mustURL(t, tt.in)); got != tt.want {
			t.Errorf("%q: %v, want %v", tt.in, got, tt.want)
		}
	}
	if IsPotentiallyTrustworthyURL(nil) {
		t.Error("nil URL trustworthy")
	}
}

// TestRelate: Fetch Metadata 3.1 Sec-Fetch-Site.
func TestRelate(t *testing.T) {
	a := org(t, "https://a.example")
	tests := []struct {
		target string
		want   Relation
	}{
		{"https://a.example/x", RelSameOrigin},
		{"https://sub.a.example", RelSameSite},
		{"https://a.example:8443", RelSameSite},
		{"http://a.example", RelCrossSite},
		{"https://b.example", RelCrossSite},
		{"data:,", RelCrossSite},
	}
	for _, tt := range tests {
		if got := Relate(a, org(t, tt.target)); got != tt.want {
			t.Errorf("Relate(a, %q) = %v, want %v", tt.target, got, tt.want)
		}
	}
	op := NewOpaque(a, ReasonSandbox)
	if Relate(op, op) != RelSameOrigin || Relate(op, a) != RelCrossSite || Relate(a, op) != RelCrossSite {
		t.Error("opaque relations")
	}
	if Relate(Origin{}, a) != RelInvalid || Relate(a, Origin{}) != RelInvalid {
		t.Error("invalid origin did not give RelInvalid")
	}
	names := map[Relation]string{RelInvalid: "", RelSameOrigin: "same-origin", RelSameSite: "same-site", RelCrossSite: "cross-site", RelNone: "none", 99: ""}
	for r, want := range names {
		if r.String() != want {
			t.Errorf("Relation(%d).String() = %q, want %q", r, r.String(), want)
		}
	}
}

// TestRelateChain: Sec-Fetch-Site over the URL list, with the
// browser-initiated flag (Fetch Metadata 2.4; WPT fetch/metadata redirect
// tests).
func TestRelateChain(t *testing.T) {
	a := org(t, "https://a.example")
	tests := []struct {
		name      string
		initiator Origin
		browser   bool
		chain     []string
		want      Relation
	}{
		{"browser-initiated cross-site redirect", a, true, []string{"https://a.example", "https://b.example"}, RelNone},
		{"browser-initiated, invalid initiator", Origin{}, true, []string{"https://b.example"}, RelNone},
		{"same origin", a, false, []string{"https://a.example"}, RelSameOrigin},
		{"same origin twice", a, false, []string{"https://a.example", "https://a.example/x"}, RelSameOrigin},
		{"same-site hop", a, false, []string{"https://a.example", "https://sub.a.example"}, RelSameSite},
		{"stays raised to same-site", a, false, []string{"https://a.example", "https://sub.a.example", "https://a.example"}, RelSameSite},
		{"stays raised to cross-site", a, false, []string{"https://a.example", "https://b.example", "https://a.example"}, RelCrossSite},
		{"cross-site after same-site", a, false, []string{"https://sub.a.example", "https://b.example"}, RelCrossSite},
		{"schemeful", a, false, []string{"https://a.example", "http://a.example"}, RelCrossSite},
		{"invalid initiator", Origin{}, false, []string{"https://a.example"}, RelCrossSite},
		{"empty list", a, false, nil, RelCrossSite},
	}
	for _, tt := range tests {
		var list []Origin
		for _, s := range tt.chain {
			list = append(list, org(t, s))
		}
		if got := RelateChain(tt.initiator, tt.browser, list); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	if got := RelateChain(a, false, []Origin{a, {}}); got != RelCrossSite {
		t.Errorf("invalid hop: %v, want cross-site", got)
	}
}

// TestZeroValues: fail-closed behaviour.
func TestZeroValues(t *testing.T) {
	var z Origin
	tup := org(t, "https://a.example")
	switch {
	case z.IsValid(), z.IsOpaque():
		t.Error("zero Origin valid or opaque")
	case z.SameOrigin(z), z.SameSite(z), z.SameSiteSchemeless(z):
		t.Error("zero Origin matches itself")
	case z.SameOrigin(tup), tup.SameOrigin(z), z.SameSite(tup), tup.SameSite(z):
		t.Error("zero Origin matches a tuple")
	case z.Serialize() != "null", z.String() != "null":
		t.Error("zero Origin does not serialize as null")
	case z.IsPotentiallyTrustworthy():
		t.Error("zero Origin trustworthy")
	case z.Key() != OriginKey{}:
		t.Error("zero Origin has a non-zero key")
	case (Site{}).Same(Site{}), z.Site().Same(z.Site()), (Site{}).IsValid():
		t.Error("zero Site matches itself")
	case Relation(0) != RelInvalid, Relation(0).String() != "":
		t.Error("zero Relation")
	case Relate(z, tup) != RelInvalid:
		t.Error("Relate(zero, tuple)")
	case RelateChain(z, false, []Origin{tup}) != RelCrossSite:
		t.Error("RelateChain(zero, false, [tuple])")
	case (StorageKey{}).Equal(StorageKey{}):
		t.Error("zero StorageKey equals itself")
	case (StorageKey{Origin: tup}).Equal(StorageKey{Origin: tup}):
		t.Error("StorageKey with zero site equals itself")
	}
	var r Resolver
	if r.File != FileOpaque || r.BlobAccessible(mustURL(t, "blob:https://a.example/u"), StorageKey{Origin: tup, TopLevelSite: tup.Site()}) {
		t.Error("zero Resolver")
	}
}

// TestBlobStorageKey: blob URL access is keyed on storage key, not on the
// serialized origin string.
func TestBlobStorageKey(t *testing.T) {
	a := org(t, "https://a.example")
	top := org(t, "https://t.example").Site()
	o1 := NewOpaque(a, ReasonSandbox)
	o2 := NewOpaque(a, ReasonSandbox)
	u1, u2 := "blob:https://a.example/1", "blob:null/2"
	store := mapStore{
		u1: {Origin: a, TopLevelSite: top},
		u2: {Origin: o1, TopLevelSite: top},
	}
	r := Resolver{Blobs: store}
	tests := []struct {
		name   string
		u      string
		client StorageKey
		want   bool
	}{
		{"same key", u1, StorageKey{a, top}, true},
		{"same key via sub.t.example top site", u1, StorageKey{a, org(t, "https://sub.t.example").Site()}, true},
		{"other partition", u1, StorageKey{a, org(t, "https://other.example").Site()}, false},
		{"other origin", u1, StorageKey{org(t, "https://b.example"), top}, false},
		{"zero top site", u1, StorageKey{a, Site{}}, false},
		{"opaque creator, other opaque client", u2, StorageKey{o2, top}, false},
		{"opaque creator, its own copy", u2, StorageKey{NewOpaqueFromNonce(o1.nonce, Origin{}, ReasonUnique), top}, true},
		{"unknown URL", "blob:https://a.example/3", StorageKey{a, top}, false},
		{"not a blob URL", "https://a.example/1", StorageKey{a, top}, false},
	}
	for _, tt := range tests {
		if got := r.BlobAccessible(mustURL(t, tt.u), tt.client); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	if o1.Serialize() != o2.Serialize() {
		t.Error("opaque serializations differ; the test premise is gone")
	}
	if !r.FromBlobURL(mustURL(t, u2)).SameOrigin(o1) {
		t.Error("FromBlobURL lost the opaque creator")
	}
	delete(store, u1) // revoked
	if r.BlobAccessible(mustURL(t, u1), StorageKey{a, top}) {
		t.Error("revoked entry accessible")
	}
	if got := r.FromBlobURL(mustURL(t, u1)); !got.IsOpaque() || got.Reason() != ReasonBlobUnknown {
		t.Errorf("revoked FromBlobURL: %v %v", got, got.Reason())
	}
	if r.BlobAccessible(nil, StorageKey{a, top}) {
		t.Error("nil URL accessible")
	}
}

// ipcCases returns every kind of origin the tables use.
func ipcCases(t testing.TB) []Origin {
	t.Helper()
	var cases []Origin
	for _, s := range []string{
		"https://example.com/", "http://example.com:8080/", "https://example.com./",
		"http://[::1]:3000/", "http://127.0.0.1/", "ws://a.example/", "wss://a.example:8443/",
		"ftp://example.com/", "http://例え.jp/", "https://a.example:0/",
		"data:,", "about:blank", "javascript:1", "file:///x", "blob:null/u",
	} {
		cases = append(cases, org(t, s))
	}
	tup := org(t, "https://a.example/")
	cases = append(cases,
		Origin{},
		Resolver{File: FileSameHost}.FromURL(mustURL(t, "file:///x")),
		mustTuple(t, "chrome-extension", "abcdef", -1),
		mustTuple(t, "foo", "", -1),
		mustTuple(t, "https", strings.Repeat("a", maxHost), 65535),
		mustTuple(t, strings.Repeat("a", maxScheme), strings.Repeat("b", maxHost), 65535),
		NewOpaque(tup, ReasonSandbox),
		NewOpaque(Origin{}, ReasonUnique),
		NewOpaqueFromNonce([16]byte{0: 1}, Origin{}, ReasonBlobUnknown),
		NewOpaqueFromNonce([16]byte{15: 0xff}, mustTuple(t, strings.Repeat("a", maxScheme), strings.Repeat("b", maxHost), 65535), ReasonFile),
	)
	for r := ReasonUnique; r <= maxReason; r++ {
		cases = append(cases, NewOpaque(tup, r))
	}
	return cases
}

// TestIPC: MarshalBinary round trip for every kind of origin; decode
// errors leave the zero Origin.
func TestIPC(t *testing.T) {
	for _, o := range ipcCases(t) {
		b, err := o.MarshalBinary()
		if err != nil {
			t.Fatalf("%v: %v", o, err)
		}
		if len(b) > maxBinary {
			t.Errorf("%v: %d bytes, limit %d", o, len(b), maxBinary)
		}
		back := NewOpaque(Origin{}, ReasonUnique) // must be overwritten
		if err := back.UnmarshalBinary(b); err != nil {
			t.Fatalf("%v: unmarshal: %v", o, err)
		}
		if back != o || back.Key() != o.Key() || back.Reason() != o.Reason() || back.Precursor() != o.Precursor() {
			t.Errorf("round trip: got %#v, want %#v", back, o)
		}
		if o.IsValid() != back.SameOrigin(o) {
			t.Errorf("%v: SameOrigin after round trip = %v", o, back.SameOrigin(o))
		}
		b2, _ := back.MarshalBinary()
		if !bytes.Equal(b, b2) {
			t.Errorf("%v: re-encoding differs", o)
		}
	}

	valid, _ := NewOpaque(org(t, "https://a.example"), ReasonData).MarshalBinary()
	tupleEnc, _ := org(t, "https://a.example").MarshalBinary()
	bad := map[string][]byte{
		"empty":           nil,
		"version only":    {encodingVersion},
		"version 0":       {0, kindInvalid},
		"version 2":       {2, kindInvalid},
		"unknown kind":    {encodingVersion, 3},
		"trailing byte":   append(append([]byte{}, tupleEnc...), 0),
		"zero nonce":      append([]byte{encodingVersion, kindOpaque}, make([]byte, 18)...),
		"too long":        make([]byte, maxBinary+1),
		"invalid + extra": {encodingVersion, kindInvalid, 0},
	}
	for i := 1; i < len(valid); i++ {
		bad["truncated opaque "+string(rune('a'+i%26))+string(rune('0'+i/26))] = valid[:i]
	}
	for i := 2; i < len(tupleEnc); i++ {
		bad["truncated tuple "+string(rune('a'+i%26))] = tupleEnc[:i]
	}
	mut := func(f func(b []byte)) []byte { b := append([]byte{}, valid...); f(b); return b }
	bad["reason none"] = mut(func(b []byte) { b[18] = byte(ReasonNone) })
	bad["reason unknown"] = mut(func(b []byte) { b[18] = byte(maxReason + 1) })
	bad["precursor flag 2"] = mut(func(b []byte) { b[19] = 2 })
	noPrec, _ := NewOpaque(Origin{}, ReasonData).MarshalBinary()
	noPrec[19] = 2
	bad["precursor flag 2, no precursor"] = noPrec
	bad["precursor flag 0 with tuple"] = mut(func(b []byte) { b[19] = 0 })
	encTuple := func(scheme, host string, port int32) []byte {
		b, err := tuple{scheme, host, port}.append([]byte{encodingVersion, kindTuple})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	bad["default port"] = encTuple("https", "a.example", 443)
	bad["port too big"] = encTuple("https", "a.example", 65536)
	bad["port -2"] = encTuple("https", "a.example", -2)
	bad["upper-case host"] = encTuple("https", "A.example", -1)
	bad["upper-case scheme"] = encTuple("HTTPS", "a.example", -1)
	bad["empty scheme"] = encTuple("", "a.example", -1)
	bad["empty https host"] = encTuple("https", "", -1)
	bad["host with path"] = encTuple("https", "a.example/x", -1)
	bad["long length prefix"] = []byte{encodingVersion, kindTuple, 0xff, 0xff, 'h'}

	for name, b := range bad {
		o := org(t, "https://a.example")
		err := o.UnmarshalBinary(b)
		if !errors.Is(err, ErrEncoding) {
			t.Errorf("%s: err = %v, want ErrEncoding", name, err)
		}
		if o.IsValid() || o != (Origin{}) {
			t.Errorf("%s: result %#v, want zero Origin", name, o)
		}
	}

	// A tuple beyond the limits, which only FromURL can make, does not marshal.
	huge := org(t, "https://"+strings.Repeat("a", maxHost+1)+"/")
	if _, err := huge.MarshalBinary(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized host: err = %v, want ErrTooLarge", err)
	}
	// An opaque origin drops an oversized precursor (it is informational)
	// and so always marshals.
	op := NewOpaque(huge, ReasonSandbox)
	if op.Precursor().IsValid() {
		t.Errorf("oversized precursor kept: %v", op.Precursor())
	}
	if op2 := NewOpaque(NewOpaque(huge, ReasonData), ReasonSandbox); op2.Precursor().IsValid() {
		t.Error("oversized precursor kept through an opaque precursor")
	}
	roundTrip(t, op)
	// The largest precursor that fits is kept.
	fits := org(t, "https://"+strings.Repeat("a", maxHost)+"/")
	if op := NewOpaque(fits, ReasonSandbox); !op.Precursor().SameOrigin(fits) {
		t.Error("precursor at the host limit dropped")
	} else {
		roundTrip(t, op)
	}
}

// TestWPTURLOrigin checks the origin of every case in the Web Platform
// Tests file url/resources/urltestdata.json that has an "origin" field,
// using the copy vendored by net/url (net/url/testdata/urltestdata.json).
// blob: cases there assume a live blob URL entry created by the origin the
// URL names, which innerStore models.
func TestWPTURLOrigin(t *testing.T) {
	data, err := os.ReadFile("../../../../net/url/testdata/urltestdata.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	r := Resolver{Blobs: innerStore{}}
	n := 0
	for _, m := range raw {
		var c struct {
			Input  string  `json:"input"`
			Base   *string `json:"base"`
			Origin *string `json:"origin"`
		}
		if json.Unmarshal(m, &c) != nil || c.Origin == nil {
			continue // comment, failure case, or no origin given
		}
		var base *url.URL
		if c.Base != nil {
			if base, err = url.Parse(*c.Base); err != nil {
				t.Errorf("base %q: %v", *c.Base, err)
				continue
			}
		}
		u, err := url.ParseRef(c.Input, base)
		if err != nil {
			t.Errorf("%+q: %v", c.Input, err)
			continue
		}
		n++
		o := r.FromURL(u)
		if got := o.Serialize(); got != *c.Origin {
			t.Errorf("%+q (base %v): origin %q, want %q", c.Input, c.Base, got, *c.Origin)
			continue
		}
		if o.IsOpaque() != (*c.Origin == "null") {
			t.Errorf("%+q: opaque %v for origin %q", c.Input, o.IsOpaque(), *c.Origin)
		}
		// The same origin survives IPC and, for tuples, the Origin header.
		if b, err := o.MarshalBinary(); err != nil {
			t.Errorf("%+q: marshal: %v", c.Input, err)
		} else {
			var back Origin
			if err := back.UnmarshalBinary(b); err != nil || !back.SameOrigin(o) {
				t.Errorf("%+q: IPC round trip: %v", c.Input, err)
			}
		}
		if !o.IsOpaque() {
			if h, ok := FromHeader(*c.Origin); !ok || !h.SameOrigin(o) {
				t.Errorf("%+q: FromHeader(%q) = %v, %v", c.Input, *c.Origin, h, ok)
			}
		}
	}
	if n < 400 {
		t.Errorf("only %d cases with an origin; testdata changed?", n)
	}
	t.Logf("%d WPT origin cases", n)
}

// FuzzFromHeader: FromHeader never panics, accepts only canonical
// serializations, and what it accepts survives IPC.
func FuzzFromHeader(f *testing.F) {
	for _, s := range []string{
		"null", "https://a.example", "https://a.example:8443", "http://[::1]", "http://127.0.0.1:80",
		"https://xn--r8jz45g.jp", "https://例え.jp", "https://a.example/", "https://u@a.example",
		"ws://a.example", "ftp://a.example", "file://", "data:,", "https://a.example.", "",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		o, ok := FromHeader(v)
		if !ok {
			if o.IsValid() {
				t.Fatalf("%q: rejected but valid", v)
			}
			return
		}
		if !o.IsValid() || o.Serialize() != v {
			t.Fatalf("%q: accepted as %q", v, o.Serialize())
		}
		if o.IsOpaque() != (v == "null") {
			t.Fatalf("%q: opaque %v", v, o.IsOpaque())
		}
		if !o.IsOpaque() {
			if again, ok := NewTuple(o.Scheme(), o.Host(), o.Port()); !ok || !again.SameOrigin(o) {
				t.Fatalf("%q: NewTuple rejects its parts", v)
			}
		}
		roundTrip(t, o)
	})
}

// FuzzUnmarshalBinary: decoding never panics, failures leave the zero
// Origin, and whatever decodes re-encodes to the same bytes.
func FuzzUnmarshalBinary(f *testing.F) {
	for _, o := range ipcCases(f) {
		b, err := o.MarshalBinary()
		if err == nil && len(b) < 512 {
			f.Add(b)
		}
	}
	f.Add([]byte{})
	f.Add([]byte{encodingVersion, kindTuple, 0, 5, 'h', 't', 't', 'p', 's', 0, 1, 'a', 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		o := org(t, "https://seed.example")
		if err := o.UnmarshalBinary(b); err != nil {
			if o != (Origin{}) {
				t.Fatalf("error %v left %#v", err, o)
			}
			return
		}
		out, err := o.MarshalBinary()
		if err != nil || !bytes.Equal(out, b) {
			t.Fatalf("decoded %#v re-encodes to %x, %v; input %x", o, out, err, b)
		}
		if o.isTuple() {
			if again, ok := NewTuple(o.Scheme(), o.Host(), o.Port()); !ok || again != o {
				t.Fatalf("decoded tuple %#v not constructible", o)
			}
			if p := o.Precursor(); p != o {
				t.Fatal("tuple precursor")
			}
		}
		roundTrip(t, o)
	})
}

// FuzzRoundTrip: any origin built from parts by the constructors survives
// IPC unchanged.
func FuzzRoundTrip(f *testing.F) {
	f.Add("https", "a.example", 443, []byte{}, uint8(0))
	f.Add("http", "[::1]", 8080, []byte{1, 2, 3}, uint8(ReasonSandbox))
	f.Add("file", "", -1, []byte{9}, uint8(ReasonFile))
	f.Add("foo", "x%20y", -1, []byte{}, uint8(0))
	f.Add("https", strings.Repeat("a", maxHost+1), -1, []byte{7}, uint8(ReasonSandbox))
	f.Add("https", strings.Repeat("a", maxHost), 65535, []byte{7}, uint8(ReasonData))
	f.Add("http", "a.例え.jp", 81, []byte{8}, uint8(ReasonSandbox))
	f.Fuzz(func(t *testing.T, scheme, host string, port int, nonce []byte, reason uint8) {
		var n [16]byte
		copy(n[:], nonce)
		tup, ok := NewTuple(scheme, host, port)
		if ok {
			roundTrip(t, tup)
		}
		// A precursor from FromURL is not bounded by NewTuple's limits; the
		// opaque origin built on it must still round-trip.
		if u, err := url.Parse(scheme + "://" + host + "/"); err == nil && n != ([16]byte{}) {
			from := Resolver{}.FromURL(u)
			if _, err := from.MarshalBinary(); err != nil && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("FromURL(%q): %v", u, err)
			}
			roundTrip(t, NewOpaqueFromNonce(n, from, Reason(reason)))
		}
		op := NewOpaqueFromNonce(n, tup, Reason(reason))
		if op.IsValid() != (n != [16]byte{}) {
			t.Fatalf("nonce %x: valid %v", n, op.IsValid())
		}
		if op.IsValid() && (op.Reason() == ReasonNone || op.Reason() > maxReason) {
			t.Fatalf("reason %d kept as %d", reason, op.Reason())
		}
		roundTrip(t, op)
	})
}

func roundTrip(t *testing.T, o Origin) {
	t.Helper()
	b, err := o.MarshalBinary()
	if err != nil {
		t.Fatalf("%#v: marshal: %v", o, err)
	}
	var back Origin
	if err := back.UnmarshalBinary(b); err != nil {
		t.Fatalf("%#v: unmarshal %x: %v", o, b, err)
	}
	if back != o || back.Key() != o.Key() {
		t.Fatalf("round trip: got %#v, want %#v", back, o)
	}
}
