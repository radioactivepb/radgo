package sanitize

import (
	"net/url"
	"runtime"
	"strings"
	"testing"
)

// Script URLs never pass, even from a Policy that lists their scheme.
func TestSanitizeScriptSchemeNeverPasses(t *testing.T) {
	p := Basic()
	p.URLSchemes = []string{"https", "javascript", "vbscript"}
	p.BaseURL, _ = url.Parse("javascript:alert(1)")
	for _, in := range []string{
		`<a href="javascript:alert(1)">x</a>`,
		`<a href="JaVa&#9;Script:alert(1)">x</a>`,
		`<a href="vbscript:msgbox(1)">x</a>`,
		`<a href="#top">x</a>`,
	} {
		if got := sanitizeMust(t, p, in); got != "<a>x</a>" {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

// BaseURL resolves as a browser does, by the URL Standard.
func TestSanitizeBaseURLResolvesAsBrowsers(t *testing.T) {
	p := UGC()
	p.LinkRel = nil
	p.BaseURL, _ = url.Parse("https://base.example/dir/page")
	for in, want := range map[string]string{
		"///other.example/p":        "https://other.example/p",
		`\\other.example\p`:         "https://other.example/p",
		`/\other.example/p`:         "https://other.example/p",
		"https:&#1;//other.example": "https://base.example/dir/%01//other.example",
		"https:&#31;x":              "https://base.example/dir/%1Fx",
		"a/../b c":                  "https://base.example/dir/b%20c",
	} {
		got := sanitizeMust(t, p, `<a href="`+in+`">x</a>`)
		if want := `<a href="` + want + `">x</a>`; got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

// Input that unwraps into many pieces of text is sanitized in linear
// time and memory: joining the pieces one by one once copied gigabytes.
func TestSanitizeManyTextPiecesLinear(t *testing.T) {
	for _, unit := range []string{"<x>aaaaaaaaaaaaaaaa</x>", "aaaaaaaaaaaaaaaa<!>", "<nav>aaaaaaaaaaaaaaaa</nav>"} {
		in := strings.Repeat(unit, (256<<10)/len(unit))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		sanitizeMust(t, UGC(), in)
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
			t.Errorf("%q repeated, %d bytes in: %d MiB allocated", unit, len(in), n>>20)
		}
	}
}

// Elements a browser shows as blocks separate words when they go.
func TestSanitizeUnwrappedBlocksKeepWordsApart(t *testing.T) {
	for _, name := range []string{"center", "dialog", "dir", "form", "hgroup", "legend", "listing", "menu", "search"} {
		in := "a<" + name + ">b</" + name + ">c"
		if got := sanitizeMust(t, StrictText(), in); got != "a b c" {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

// A long BaseURL, which may come from a feed, and many relative URLs
// stay within bounds.
func TestSanitizeLongBaseIsBounded(t *testing.T) {
	p := UGC()
	p.BaseURL, _ = url.Parse("https://e.example/" + strings.Repeat("a/", 50000))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out := sanitizeMust(t, p, strings.Repeat("<a href=/x>y</a>", 5000))
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 2<<30 {
		t.Errorf("%d MiB allocated", n>>20)
	}
	if !strings.HasPrefix(out, `<a href="https://e.example/x"`) {
		t.Errorf("the first link was not resolved: %.100s", out)
	}
}

// A newline that starts the text of a pre or listing is written twice,
// as parsing drops one: the output is stable and the newlines stay.
func TestSanitizeKeepsLeadingNewlinesInPre(t *testing.T) {
	ugc := UGC()
	ugc.LinkRel = nil
	listing := &Policy{Elements: map[string][]string{"listing": nil, "pre": nil}}
	for _, c := range []struct {
		p        *Policy
		in, want string
	}{
		{ugc, "<h1>T</h1><p><a href=https://a/>l</a></p><pre>\n\n\n\n\n\ncode</pre>",
			"<h1>T</h1><p><a href=\"https://a/\">l</a></p><pre>\n\n\n\n\n\ncode</pre>"},
		{ugc, "<pre>\n\ncode</pre>", "<pre>\n\ncode</pre>"},
		{ugc, "<pre>\ncode</pre>", "<pre>code</pre>"},
		{ugc, "<pre>&#10;code</pre>", "<pre>code</pre>"},
		{ugc, "<pre>&#13;code</pre>", "<pre>\n\ncode</pre>"},
		{ugc, "<pre><!---->\ncode</pre>", "<pre>\n\ncode</pre>"},
		{ugc, "<pre><x>\ncode</x></pre>", "<pre>\n\ncode</pre>"},
		{ugc, "<pre><b>\ncode</b></pre>", "<pre><b>\ncode</b></pre>"},
		{listing, "<listing>\n\n\n\n\n\n\ncode</listing>", "<listing>\n\n\n\n\n\n\ncode</listing>"},
	} {
		if got := sanitizeMust(t, c.p, c.in); got != c.want {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
}
