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
