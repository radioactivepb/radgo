package sanitize

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/html"
)

func TestPlainText(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<p>Hello   <b>world</b></p><p>Second
		paragraph</p>`, "Hello world\n\nSecond paragraph"},
		{`a<br>b<br><br>c`, "a\nb\n\nc"},
		{`<h1>Title</h1>text<div>block</div>more`, "Title\n\ntext\nblock\nmore"},
		{`<ul><li>one</li><li>two<ul><li>inner</li></ul></li></ul>after`, "- one\n- two\n  - inner\n\nafter"},
		{`<ol start=3><li>c</li><li value=9>i</li><li>j</li></ol>`, "3. c\n9. i\n10. j"},
		{`<pre>  keep
  this</pre>x`, "  keep\n  this\n\nx"},
		{`<table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>`, "a\tb\n1\t2"},
		{`x<script>bad()</script><style>p{}</style><template>t</template><svg><text>s</text></svg>y<!-- c -->`, "xy"},
		{`  lead and trail  `, "lead and trail"},
		{`a&amp;b &lt;c&gt;`, "a&b <c>"},
	}
	for _, c := range cases {
		if got := PlainText(html.ParseFragment(c.in, nil)...); got != c.want {
			t.Errorf("PlainText(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	// Deep lists are indented 16 levels at most, so the text grows with
	// the input, not with its square.
	deep := strings.Repeat("<ul>", 300) + strings.Repeat("<li>x", 20000)
	got := PlainText(html.ParseFragment(deep, nil)...)
	if len(got) > 10*len(deep) {
		t.Errorf("deep list: %d bytes of text from %d of HTML", len(got), len(deep))
	}
	if want := strings.Repeat("  ", 16) + "- x"; !strings.HasSuffix(got, "\n"+want) {
		t.Errorf("deep list ends %q", got[max(0, len(got)-60):])
	}
	doc := html.ParseString(`<title>T</title><p>body`)
	if got := PlainText(doc); got != "body" {
		t.Errorf("document: %q", got)
	}
}
