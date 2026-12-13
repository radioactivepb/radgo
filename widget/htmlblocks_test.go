package widget

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/web/html"
)

// blocksString describes blocks compactly for comparing in tests.
func blocksString(bs []Block) string {
	var sb strings.Builder
	var walk func(bs []Block)
	walk = func(bs []Block) {
		for _, b := range bs {
			switch b.Kind {
			case BlockParagraph:
				sb.WriteString("P(")
			case BlockHeading:
				fmt.Fprintf(&sb, "H%d(", b.Level)
			case BlockQuote:
				sb.WriteString("Q(")
			case BlockList:
				if b.Ordered {
					fmt.Fprintf(&sb, "OL%d(", b.Start)
				} else {
					sb.WriteString("UL(")
				}
			case BlockItem:
				sb.WriteString("LI(")
			case BlockCode:
				fmt.Fprintf(&sb, "CODE[%s]%q", b.Lang, b.Code)
			case BlockRule:
				sb.WriteString("HR")
			case BlockImage:
				fmt.Fprintf(&sb, "IMG[%v]", b.Image)
				if b.Link != nil {
					fmt.Fprintf(&sb, "->%v", b.Link)
				}
				sb.WriteString("(")
			}
			for _, s := range b.Spans {
				mark := ""
				switch s.Style {
				case Bold:
					mark = "*"
				case Italic:
					mark = "_"
				case BoldItalic:
					mark = "*_"
				case Mono:
					mark = "`"
				}
				if s.Strikethrough {
					mark += "~"
				}
				if s.Underline {
					mark += "+"
				}
				if s.Muted {
					mark += "."
				}
				fmt.Fprintf(&sb, "%s%q", mark, s.Text)
				if s.Link != nil {
					fmt.Fprintf(&sb, "->%v", s.Link)
				}
			}
			walk(b.Children)
			switch b.Kind {
			case BlockCode, BlockRule:
			default:
				sb.WriteString(")")
			}
		}
	}
	walk(bs)
	return sb.String()
}

func TestHTMLBlocks(t *testing.T) {
	base, _ := url.Parse("https://example.com/blog/post.html")
	for _, tc := range []struct{ in, want string }{
		{`<p>Hello   <b>bold</b>
		 and <i>it</i><em><strong>both</strong></em></p>`, `P("Hello "*"bold"" and "_"it"*_"both")`},
		{`<h2>Title <code>x</code></h2><p>a</p>`, `H2("Title "` + "`" + `"x")P("a")`},
		{`<p>a<br> b</p>`, `P("a\nb")`},
		{`<div>one<p>two</p>three</div>`, `P("one")P("two")P("three")`},
		{`<ul><li>a</li> <li><p>b</p><ol start="3"><li>c</ol></li></ul>`, `UL(LI(P("a"))LI(P("b")OL3(LI(P("c")))))`},
		{`<blockquote><p>q</p></blockquote><hr>`, `Q(P("q"))HR`},
		{"<pre class=\"language-go\">x := 1\n\tif</pre>", `CODE[go]"x := 1\n\tif"`},
		{`<pre><code class="lang-sh">a<br>b</code></pre>`, `CODE[sh]"a\nb"`},
		{`<p><a href="/x">rel</a> <a href="javascript:alert(1)">js</a> <a href="mailto:a@b.c">m</a></p>`,
			`P("rel"->https://example.com/x" js ""m"->mailto:a@b.c)`},
		{`<p>text <img src="pic.png" alt="A pic"> more</p>`, `P("text")IMG[https://example.com/blog/pic.png]("A pic")P("more")`},
		{`<p><img src="data:image/png;base64,AAAA" alt="inline"></p>`, `P(."inline")`},
		{`<h1>T <img src="a.png" alt="logo"></h1>`, `H1("T "."logo")`},
		{`<script>bad()</script><style>p{}</style><p>ok</p><form><input value=x>f</form><svg><text>s</text></svg>`, `P("ok")`},
		{`<p><s>gone</s> <u>under</u> <span>plain</span></p>`, `P(~"gone"" "+"under"" plain")`},
		{`<a href="https://y.org/"><img src="//cdn.y.org/i.jpg"></a>`, `IMG[https://cdn.y.org/i.jpg]->https://y.org/()`},
		{`<table><tr><td>a</td><td>b</td></tr></table>`, `P("a")P("b")`},
	} {
		got := blocksString(HTMLBlocks(html.ParseString(tc.in), &HTMLOptions{Base: base}))
		if got != tc.want {
			t.Errorf("%s\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
}

func TestHTMLBlocksNoBase(t *testing.T) {
	got := blocksString(HTMLBlocks(html.ParseString(`<p><a href="../a">x</a><img src="b.png"></p>`), nil))
	if want := `P("x"->../a)IMG[b.png]()`; got != want {
		t.Errorf("got %s", got)
	}
	if HTMLBlocks(nil, nil) != nil {
		t.Error("nil node")
	}
	frag := html.ParseFragment("<b>x</b> y", nil)
	if got := blocksString(HTMLBlocks(frag[0], nil)); got != `P(*"x")` {
		t.Errorf("element: %s", got)
	}
}

func TestHTMLBlocksLimits(t *testing.T) {
	deep := strings.Repeat("<div>", 200) + "deep" + strings.Repeat("</div>", 200) + "<p>after</p>"
	if got := blocksString(HTMLBlocks(html.ParseString(deep), &HTMLOptions{MaxDepth: 20})); got != `P("after")` {
		t.Errorf("depth: %s", got)
	}
	long := "<p>" + strings.Repeat("é", 1000) + "</p><p>next</p>"
	bs := HTMLBlocks(html.ParseString(long), &HTMLOptions{MaxText: 101})
	if len(bs) != 1 || len(bs[0].Spans[0].Text) != 100 {
		t.Errorf("text limit: %d blocks", len(bs))
	}
	many := strings.Repeat("<p>x</p><hr>", 1000)
	if n := len(HTMLBlocks(html.ParseString(many), &HTMLOptions{MaxBlocks: 50})); n != 50 {
		t.Errorf("block limit: %d", n)
	}
	nested := strings.Repeat("<ul><li>", 300)
	count := 0
	var walk func([]Block)
	walk = func(bs []Block) {
		for _, b := range bs {
			count++
			walk(b.Children)
		}
	}
	walk(HTMLBlocks(html.ParseString(nested), nil))
	if count > 2*DefaultHTMLMaxDepth {
		t.Errorf("nested lists: %d blocks", count)
	}
}

// TestHTMLBlocksInDocView shows converted HTML, links reaching OnLink.
func TestHTMLBlocksInDocView(t *testing.T) {
	d := NewDocView(HTMLBlocks(html.ParseString(`<h1>Hi</h1><p>see <a href="https://x.org/">this</a></p><ul><li>one</ul>`), nil)...)
	var got []any
	d.OnLink = func(x any) { got = append(got, x) }
	_, _ = newTestRoot(t, 300, 300, d)
	var links []TextLink
	Walk(d, func(w Widget) bool {
		if rt, ok := w.(*RichText); ok {
			links = append(links, rt.Links()...)
		}
		return true
	})
	if len(links) != 1 || links[0].Target != "https://x.org/" {
		t.Errorf("links: %+v", links)
	}
}

func FuzzHTMLBlocks(f *testing.F) {
	f.Add(`<p>a <b>b</b><img src=x alt=y></p><ul><li>c<pre>d</pre></ul>`)
	f.Add(`<h1><img src=x alt=y><div>z</div></h1><blockquote>q</blockquote>`)
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<14 {
			return
		}
		bs := HTMLBlocks(html.ParseString(s), &HTMLOptions{MaxText: 4096, MaxBlocks: 200, MaxDepth: 16})
		n := 0
		var walk func([]Block)
		walk = func(bs []Block) {
			for _, b := range bs {
				n++
				if b.Kind == BlockImage {
					if s, _ := b.Image.(string); strings.HasPrefix(strings.ToLower(s), "javascript:") {
						t.Fatalf("unsafe image %q", s)
					}
				}
				for _, sp := range b.Spans {
					if l, ok := sp.Link.(string); ok && strings.Contains(strings.ToLower(l), "script:") && !strings.HasPrefix(l, "http") {
						t.Fatalf("unsafe link %q", l)
					}
				}
				walk(b.Children)
			}
		}
		walk(bs)
		if n > 200 {
			t.Fatalf("%d blocks", n)
		}
	})
}
