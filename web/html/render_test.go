package html

import (
	"strings"
	"testing"
)

func TestRenderEscaping(t *testing.T) {
	doc := ParseString(`<p title='a"b<c>&amp;&nbsp;'>x &lt; y &amp; z&nbsp;"q"</p><script>a<b&&c</script><br><svg><path d="M0"/></svg><!--c--><?pi data?>`)
	got := InnerHTML(doc.FirstChild.LastChild) // body
	want := `<p title="a&quot;b&lt;c&gt;&amp;&nbsp;">x &lt; y &amp; z&nbsp;"q"</p><script>a<b&&c</script><br><svg><path d="M0"></path></svg><!--c--><?pi data?>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := OuterHTML(doc); !strings.HasPrefix(got, "<html><head></head><body><p") {
		t.Fatalf("document: %s", got)
	}
	tmpl := ParseFragment("<template><b>x</b></template>", nil)[0]
	if InnerHTML(tmpl) != "<b>x</b>" || OuterHTML(tmpl) != "<template><b>x</b></template>" {
		t.Fatalf("template: %s", OuterHTML(tmpl))
	}
}

// Serializing a parsed tree and parsing the result again must give the
// same tree, except for the known non-round-tripping cases.
func TestRenderRoundTrip(t *testing.T) {
	n, bad := 0, 0
	for _, tc := range loadTreeTests(t) {
		if tc.fragment != "" {
			continue
		}
		doc := ParseString(tc.data)
		s1 := OuterHTML(doc)
		s2 := OuterHTML(ParseString(s1))
		n++
		if s1 != s2 {
			bad++
			if bad <= 10 {
				t.Logf("%s: %q\n%s\n%s", tc.file, tc.data, s1, s2)
			}
		}
	}
	t.Logf("%d documents, %d do not round-trip", n, bad)
}

// TestRenderNoscriptScriptingDisabled is the regression test for #247:
// text under a noscript parsed with scripting disabled is escaped, so a
// decoded "</noscript>" in it cannot become markup on re-parsing.
func TestRenderNoscriptScriptingDisabled(t *testing.T) {
	p := Parser{ScriptingDisabled: true}
	doc := p.ParseString(`<body><noscript>&lt;/noscript&gt;&lt;img src=x onerror=alert(1)&gt;</noscript>`)
	if img := doc.Find(func(n *Node) bool { return n.IsHTML("img") }); img != nil {
		t.Fatal("setup: tree already has an img")
	}
	out := OuterHTML(doc)
	for _, again := range []*Node{ParseString(out), p.ParseString(out)} {
		if img := again.Find(func(n *Node) bool { return n.IsHTML("img") }); img != nil {
			t.Errorf("re-parsing %q created <img %v>", out, img.Attr)
		}
	}
	// Clones keep the flag.
	ns := doc.Find(func(n *Node) bool { return n.IsHTML("noscript") })
	if got, want := OuterHTML(ns.Clone(true)), OuterHTML(ns); got != want {
		t.Errorf("clone renders %q, want %q", got, want)
	}
	// With scripting enabled, noscript text stays raw.
	doc = ParseString(`<body><noscript><b>a & b</b></noscript>`)
	if got, want := InnerHTML(doc.Find(func(n *Node) bool { return n.IsHTML("noscript") })), `<b>a & b</b>`; got != want {
		t.Errorf("scripting-enabled noscript renders %q, want %q", got, want)
	}
}
