package linkify

import (
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// linkifyShow renders the links of s as "text=url" joined by " | ".
func linkifyShow(s string, o *Options) string {
	var parts []string
	for _, l := range Find(s, o) {
		parts = append(parts, s[l.Start:l.End]+"="+l.URL)
	}
	return strings.Join(parts, " | ")
}

func TestFind(t *testing.T) {
	bare := &Options{BareDomains: true}
	gfm := &Options{GFM: true}
	tests := []struct {
		in   string
		o    *Options
		want string
	}{
		{"", nil, ""},
		{"no links here.", nil, ""},
		{"see https://example.com/a?b=c#d.", nil, "https://example.com/a?b=c#d=https://example.com/a?b=c#d"},
		{"HTTP://Example.COM", nil, "HTTP://Example.COM=HTTP://Example.COM"},
		{"ftp://x.org/f.txt, then", nil, "ftp://x.org/f.txt=ftp://x.org/f.txt"},
		{"(see https://x.org/a_(b))", nil, "https://x.org/a_(b)=https://x.org/a_(b)"},
		{"[https://x.org/a]", nil, "https://x.org/a=https://x.org/a"},
		{"{https://x.org/a}", nil, "https://x.org/a=https://x.org/a"},
		{"https://x.org/[a]", nil, "https://x.org/[a]=https://x.org/[a]"},
		{"<https://x.org/a>", nil, "https://x.org/a=https://x.org/a"},
		{`"https://x.org/a"`, nil, "https://x.org/a=https://x.org/a"},
		{"https://x.org/a;", nil, "https://x.org/a=https://x.org/a"},
		{"「https://x.org/a」。", nil, "https://x.org/a=https://x.org/a"},
		{"https://x.org/a\u00a0b", nil, "https://x.org/a=https://x.org/a"},
		{"https://[::1]:8080/x", nil, "https://[::1]:8080/x=https://[::1]:8080/x"},
		{"xhttps://x.org", nil, ""},
		{"https://", nil, ""},
		{"https://_x", nil, ""},
		{"gopher://x.org", nil, ""},
		{"gopher://x.org", &Options{Schemes: []string{"gopher"}}, "gopher://x.org=gopher://x.org"},
		{"www.example.com/docs.", nil, "www.example.com/docs=https://www.example.com/docs"},
		{"foo.www.example.com", nil, ""},
		{"www.x", nil, "www.x=https://www.x"},
		{"www.a_b.c", nil, ""},
		{"mail ann@example.org!", nil, "ann@example.org=mailto:ann@example.org"},
		{"mailto:ann@example.org", nil, "mailto:ann@example.org=mailto:ann@example.org"},
		{"xmpp:ann@example.org/phone.", nil, "xmpp:ann@example.org/phone=xmpp:ann@example.org/phone"},
		{"ann@example", nil, ""},
		{"ann@example.org-", nil, ""},
		{"a@b.co+x@c.do", nil, "a@b.co=mailto:a@b.co | +x@c.do=mailto:+x@c.do"},
		{"https://a.b www.c.d e@f.g", nil, "https://a.b=https://a.b | www.c.d=https://www.c.d | e@f.g=mailto:e@f.g"},

		{"example.com", nil, ""},
		{"go to example.com/x.", bare, "example.com/x=https://example.com/x"},
		{"www.example.co.uk", bare, "www.example.co.uk=https://www.example.co.uk"},
		{"example.co.uk", bare, "example.co.uk=https://example.co.uk"},
		{"co.uk", bare, ""},
		{"münchen.de/karte", bare, "münchen.de/karte=https://münchen.de/karte"},
		{"example.com。", bare, "example.com=https://example.com"},
		{"node.js e.g. foo.notatld", bare, ""},
		{"info.com@x.org", bare, "info.com@x.org=mailto:info.com@x.org"},
		{"a.example.com", bare, "a.example.com=https://a.example.com"},
		{"/a.example.com", bare, ""},

		{"www.commonmark.org/a.b.", gfm, "www.commonmark.org/a.b=http://www.commonmark.org/a.b"},
		{"[www.x.org]", gfm, ""},
		{"*www.x.org*", gfm, "www.x.org=http://www.x.org"},
		{"www.google.com/search?q=commonmark&hl;", gfm, "www.google.com/search?q=commonmark=http://www.google.com/search?q=commonmark"},
		{"(www.google.com/search?q=Markup+(business)))", gfm, "www.google.com/search?q=Markup+(business)=http://www.google.com/search?q=Markup+(business)"},
		{"https://x.org/a]", gfm, "https://x.org/a]=https://x.org/a]"},
		{"gopher://x.org", &Options{GFM: true, Schemes: []string{"gopher"}}, ""},
		{"example.com", &Options{GFM: true, BareDomains: true}, ""},
	}
	for _, tt := range tests {
		if got := linkifyShow(tt.in, tt.o); got != tt.want {
			t.Errorf("Find(%q, %+v):\n got %q\nwant %q", tt.in, tt.o, got, tt.want)
		}
	}
}

func TestKindString(t *testing.T) {
	for k, want := range map[Kind]string{URL: "url", Domain: "domain", Email: "email", 0: "linkify.Kind(0)", 42: "linkify.Kind(42)"} {
		if got := k.String(); got != want {
			t.Errorf("Kind(%d).String() = %q, want %q", k, got, want)
		}
	}
}

func TestFindKinds(t *testing.T) {
	s := "https://a.org www.b.org c@d.org"
	want := []Kind{URL, Domain, Email}
	got := Find(s, nil)
	if len(got) != len(want) {
		t.Fatalf("got %d links, want %d", len(got), len(want))
	}
	for i, l := range got {
		if l.Kind != want[i] {
			t.Errorf("link %d: kind %v, want %v", i, l.Kind, want[i])
		}
	}
}

// linkifyCheck checks what holds for every result: in order, not
// overlapping, inside s, not empty, and on rune boundaries.
func linkifyCheck(t *testing.T, s string, o *Options) {
	t.Helper()
	prev := 0
	for _, l := range Find(s, o) {
		if l.Start < prev || l.End <= l.Start || l.End > len(s) {
			t.Fatalf("Find(%q, %+v): bad range %d..%d after %d", s, o, l.Start, l.End, prev)
		}
		if utf8.ValidString(s) && (!utf8.ValidString(s[l.Start:l.End]) || !utf8.ValidString(l.URL) ||
			!utf8.RuneStart(s[l.Start]) || l.End < len(s) && !utf8.RuneStart(s[l.End])) {
			t.Fatalf("Find(%q, %+v): link %d..%d (URL %q) splits a rune", s, o, l.Start, l.End, l.URL)
		}
		if l.Kind < URL || l.Kind > Email || l.URL == "" {
			t.Fatalf("Find(%q, %+v): bad link %+v", s, o, l)
		}
		prev = l.End
	}
}

// TestFindMidRune checks that a bare domain never starts inside a UTF-8
// rune (#556): the start after "_" is a lead byte that is not a
// boundary, and its continuation byte must not be a candidate at all.
func TestFindMidRune(t *testing.T) {
	cases := map[string]string{
		"a_é.com":          "",
		"see a_日本語.jp now": "",
		"x_ü.de":           "",
		"see é.com now":    "é.com=https://é.com",
		"(日本語.jp)":         "日本語.jp=https://日本語.jp",
	}
	o := &Options{BareDomains: true}
	for s, want := range cases {
		linkifyCheck(t, s, o)
		if got := linkifyShow(s, o); got != want {
			t.Errorf("Find(%q) = %q, want %q", s, got, want)
		}
	}
}

var linkifyFuzzOptions = []*Options{nil, {BareDomains: true}, {GFM: true}}

func FuzzFind(f *testing.F) {
	for _, s := range []string{
		"see https://example.com/a_(b). mail a@b.org",
		"www.x.org/a)))", "xmpp:a@b.c/d@e.f.", "mailto:a@b.cd",
		"https://[::1]/", "例え.jp/パス。", "www._www._www._", "a@b@c.d",
		"http://http://x.y", "www.a.co&amp;", "\xff\xfewww.a.b",
		"a_é.com", "see a_日本語.jp now", "x_ü.de",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, o := range linkifyFuzzOptions {
			linkifyCheck(t, s, o)
		}
	})
}

// TestFindLinear checks that hostile texts take time linear in their
// length.
func TestFindLinear(t *testing.T) {
	r := strings.Repeat
	cases := map[string]func(n int) string{
		"www underscores": func(n int) string { return r("www._", n) },
		"many www":        func(n int) string { return r("www.a.co ", n) },
		"close parens":    func(n int) string { return "http://a.b/" + r(")", n*4) },
		"close brackets":  func(n int) string { return "http://a.b/" + r("]}", n*2) },
		"long scheme":     func(n int) string { return r("a", n) + r("://", n) },
		"schemes":         func(n int) string { return r("http:", n) },
		"at signs":        func(n int) string { return r("a.a.a@", n) },
		"local parts":     func(n int) string { return r("a", n*4) + r("@", n) },
		"dotted":          func(n int) string { return r("a.", n*2) },
		"bare domains":    func(n int) string { return r("a.com ", n) },
		"unicode punct":   func(n int) string { return "http://a.b/" + r("。", n) },
		"semicolons":      func(n int) string { return "http://a.b/" + r("&a;", n) },
		"xmpp":            func(n int) string { return "xmpp:a@b.c/" + r("@.", n) },
		"nested":          func(n int) string { return r("(http://a.b/", n) },
	}
	for name, gen := range cases {
		t.Run(name, func(t *testing.T) {
			testutil.CheckGrowth(t, 2000, 16000, 1.6, func(n int) func() {
				s := gen(n)
				return func() {
					for _, o := range linkifyFuzzOptions {
						Find(s, o)
					}
				}
			})
		})
	}
}
