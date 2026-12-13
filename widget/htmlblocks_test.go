package widget

import (
	"fmt"
	"net/url"
	"runtime"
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

// safeRef reports whether s is an address HTMLBlocks may hand out:
// relative (no scheme, not opaque), http or https with a host, or, for
// links, mailto.
func safeRef(s string, link bool) bool {
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" && u.Scheme != "mailto" {
		return false
	}
	switch u.Scheme {
	case "":
		return true
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return link
	}
	return false
}

// TestHTMLBlocksUnsafeURLs: none of these get through as a link or an
// image address, with or without a Base.
func TestHTMLBlocksUnsafeURLs(t *testing.T) {
	base, _ := url.Parse("https://example.com/blog/post.html")
	for _, bad := range []string{
		"javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,x", "DATA:image/png;base64,AAAA",
		"vbscript:msgbox(1)", "VBScript:msgbox(1)", "file:///etc/passwd",
		" javascript:alert(1)", "\tjavascript:alert(1)", "\x01javascript:alert(1)",
		"\u00a0javascript:alert(1)", "\u200bjavascript:alert(1)",
		"java\tscript:alert(1)", "java\nscript:alert(1)", "javascript\x00:alert(1)",
		"jav%61script:alert(1)", "jav&#x61;script:alert(1)", "&#106;avascript:alert(1)",
		"javascript&colon;alert(1)", "&#x6A&#x61vascript:alert(1)",
		"http:javascript:alert(1)", "https:evil.com", "http:", "https:///x",
	} {
		in := `<p><a href="` + bad + `">l</a><img src="` + bad + `" alt="i"></p>` +
			`<p><a href="` + bad + `"><img src="https://ok.org/p.png"></a></p>`
		for _, o := range []*HTMLOptions{nil, {Base: base}} {
			var walk func([]Block)
			walk = func(bs []Block) {
				for _, b := range bs {
					if b.Kind == BlockImage && b.Image != "https://ok.org/p.png" {
						t.Errorf("%q (base %v): image %v", bad, o != nil, b.Image)
					}
					if b.Link != nil {
						t.Errorf("%q (base %v): image link %v", bad, o != nil, b.Link)
					}
					for _, sp := range b.Spans {
						if sp.Link != nil {
							t.Errorf("%q (base %v): link %v", bad, o != nil, sp.Link)
						}
					}
					walk(b.Children)
				}
			}
			walk(HTMLBlocks(html.ParseString(in), o))
		}
	}
	// Backslashes are path characters, not a host.
	for _, s := range []string{`\\evil.com/x`, `/\evil.com/x`} {
		bs := HTMLBlocks(html.ParseString(`<p><a href="`+s+`">l</a></p>`), &HTMLOptions{Base: base})
		l, _ := bs[0].Spans[0].Link.(string)
		u, err := url.Parse(l)
		if err != nil || u.Host != "example.com" {
			t.Errorf("%s -> %q", s, l)
		}
	}
}

func TestHTMLBlocksSpanLimit(t *testing.T) {
	in := "<p>" + strings.Repeat("<b>x</b>y", 1000) + "</p><p>next</p>"
	count := func(bs []Block) (n int) {
		for _, b := range bs {
			n += len(b.Spans)
		}
		return n
	}
	bs := HTMLBlocks(html.ParseString(in), &HTMLOptions{MaxSpans: 100})
	if n := count(bs); n != 100 || len(bs) != 1 {
		t.Errorf("span limit: %d spans in %d blocks", n, len(bs))
	}
	if testing.Short() {
		return
	}
	in = "<p>" + strings.Repeat("<b>x</b>y", DefaultHTMLMaxSpans) + "</p>"
	if n := count(HTMLBlocks(html.ParseString(in), nil)); n != DefaultHTMLMaxSpans {
		t.Errorf("default span limit: %d spans", n)
	}
}

func FuzzHTMLBlocks(f *testing.F) {
	f.Add(`<p>a <b>b</b><img src=x alt=y></p><ul><li>c<pre>d</pre></ul>`)
	f.Add(`<h1><img src=x alt=y><div>z</div></h1><blockquote>q</blockquote>`)
	f.Add(`<a href="http:javascript:x"><img src="https:evil.com"></a><a href=mailto:a@b.c>m</a>`)
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<14 {
			return
		}
		base, _ := url.Parse("https://example.com/a/")
		for _, o := range []*HTMLOptions{
			{MaxText: 4096, MaxBlocks: 200, MaxDepth: 16},
			{MaxText: 4096, MaxBlocks: 200, MaxDepth: 16, Base: base},
		} {
			bs := HTMLBlocks(html.ParseString(s), o)
			n := 0
			var walk func([]Block)
			walk = func(bs []Block) {
				for _, b := range bs {
					n++
					if b.Kind == BlockImage {
						if s, ok := b.Image.(string); !ok || !safeRef(s, false) {
							t.Fatalf("unsafe image %q", b.Image)
						}
					}
					if b.Link != nil {
						if l, ok := b.Link.(string); !ok || !safeRef(l, true) {
							t.Fatalf("unsafe image link %q", b.Link)
						}
					}
					for _, sp := range b.Spans {
						if sp.Link == nil {
							continue
						}
						if l, ok := sp.Link.(string); !ok || !safeRef(l, true) {
							t.Fatalf("unsafe link %q", sp.Link)
						}
					}
					walk(b.Children)
				}
			}
			walk(bs)
			if n > 200 {
				t.Fatalf("%d blocks", n)
			}
		}
	})
}

// TestHTMLBlocksMergeLinear checks that merging many text nodes of one
// style into one span costs memory in proportion to the text, not its
// square: separators that end a text node without changing the style
// (an empty element, a comment, a plain span) used to copy the whole
// span on every merge (#91 re-review B2).
func TestHTMLBlocksMergeLinear(t *testing.T) {
	const n = 200000
	for _, tc := range []struct {
		name, unit string
		text       int // bytes of text in unit
	}{
		{"empty element", "a<i></i>", 1},
		{"comment", "a<!---->", 1},
		{"span", "a<span>a</span>", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := html.ParseString("<p>" + strings.Repeat(tc.unit, n) + "</p>")
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			bs := HTMLBlocks(doc, nil)
			runtime.ReadMemStats(&after)
			want := tc.text * n
			if len(bs) != 1 || len(bs[0].Spans) != 1 || len(bs[0].Spans[0].Text) != want {
				t.Fatalf("got %d blocks, want 1 paragraph of one %d-byte span", len(bs), want)
			}
			// The quadratic merge allocated gigabytes here; the linear
			// one allocates a few small strings per node.
			const limit = 32 << 20
			if got := after.TotalAlloc - before.TotalAlloc; got > limit {
				t.Errorf("HTMLBlocks allocated %d MiB for %d bytes of input, want at most %d MiB",
					got>>20, len(tc.unit)*n, limit>>20)
			}
		})
	}
}
