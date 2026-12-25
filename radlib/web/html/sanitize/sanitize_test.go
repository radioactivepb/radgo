package sanitize

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// sanitizeCheck asserts the safety invariants of an output string under
// p: it is a fixed point, and its parse holds only allowed HTML elements
// with allowed, clean attributes.
func sanitizeCheck(t testing.TB, p *Policy, in, out string) {
	t.Helper()
	nodes := html.ParseFragment(out, nil)
	var b strings.Builder
	for _, n := range html.ParseFragment(out, nil) {
		// The HTML serialization leaves out the newline that parsing
		// drops at the start of a pre or listing.
		for e := range n.All() {
			sanitizeRestoreNewline(e)
		}
		sanitizeRestoreNewline(n)
		b.WriteString(html.OuterHTML(n))
	}
	if b.String() != out {
		t.Fatalf("output does not round-trip\nin:  %q\nout: %q\nre:  %q", in, out, b.String())
	}
	again, err := p.Sanitize(out)
	if err != nil || again != out {
		t.Fatalf("not idempotent\nin:    %q\nout:   %q\nagain: %q (%v)", in, out, again, err)
	}
	for _, top := range nodes {
		for n := range top.All() {
			switch n.Type {
			case html.TextNode:
				continue
			case html.ElementNode:
			default:
				t.Fatalf("non-element node %v in %q (from %q)", n.Type, out, in)
			}
			if n.Namespace != html.HTMLNS || alwaysDrop[n.Data] {
				t.Fatalf("forbidden element %s %q in %q (from %q)", n.Namespace, n.Data, out, in)
			}
			allowed, ok := p.Elements[n.Data]
			// The parser may add tbody, or p for a stray </p>.
			if !ok && !(n.Data == "tbody" && p.Elements["table"] != nil) {
				if _, pok := p.Elements["p"]; !(pok && n.Data == "p") {
					t.Fatalf("element %q not allowed in %q (from %q)", n.Data, out, in)
				}
			}
			for _, a := range n.Attr {
				k := a.Key
				if a.Namespace != "" || deniedAttr(k) {
					t.Fatalf("forbidden attribute %q in %q (from %q)", k, out, in)
				}
				if k != "rel" && !slices.Contains(allowed, k) && !slices.Contains(p.GlobalAttrs, k) {
					t.Fatalf("attribute %q not allowed on %q in %q (from %q)", k, n.Data, out, in)
				}
				low := strings.ToLower(a.Val)
				if urlAttrs[k] || k == "srcset" {
					compact := strings.Map(func(r rune) rune {
						if r <= 0x20 {
							return -1
						}
						return r
					}, low)
					for _, bad := range []string{"javascript:", "vbscript:", "data:text", "data:image/svg"} {
						if strings.Contains(compact, bad) {
							t.Fatalf("dangerous URL %q in %q (from %q)", a.Val, out, in)
						}
					}
				}
				if k == "style" {
					for _, bad := range []string{"url(", "expression", "image-set", "\\", "@import", "behavior", "binding"} {
						if strings.Contains(low, bad) {
							t.Fatalf("dangerous style %q in %q (from %q)", a.Val, out, in)
						}
					}
				}
			}
		}
	}
}

func sanitizeRestoreNewline(n *html.Node) {
	if c := n.FirstChild; (n.IsHTML("pre") || n.IsHTML("listing")) && c != nil &&
		c.Type == html.TextNode && strings.HasPrefix(c.Data, "\n") {
		c.Data = "\n" + c.Data
	}
}

func sanitizeMust(t *testing.T, p *Policy, in string) string {
	t.Helper()
	out, err := p.Sanitize(in)
	if err != nil {
		t.Fatalf("Sanitize(%q): %v", in, err)
	}
	sanitizeCheck(t, p, in, out)
	return out
}

func TestSanitizeBasic(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<b>bold</b> and <i>it</i>`, `<b>bold</b> and <i>it</i>`},
		{`<p onclick="x()">hi</p>`, `<p>hi</p>`},
		{`<a href="https://e.com/" target=_blank>l</a>`, `<a href="https://e.com/" rel="noopener noreferrer nofollow">l</a>`},
		{`<a href="https://e.com/" rel="author noopener">l</a>`, `<a href="https://e.com/" rel="noopener noreferrer nofollow">l</a>`},
		{`<a href="https://e.com/" rel="ME Opener alternate External external">l</a>`, `<a href="https://e.com/" rel="external noopener noreferrer nofollow">l</a>`},
		// Special schemes without "//" are relative to the page.
		{`<a href="https:/account/delete">d</a>`, `<a>d</a>`},
		{`<a href="http:logout">o</a>`, `<a>o</a>`},
		{`<a href=" https:\\account">d</a>`, `<a href="https://account" rel="noopener noreferrer nofollow">d</a>`},
		{`<a href="HTTPS:\\evil.example">e</a>`, `<a href="HTTPS://evil.example" rel="noopener noreferrer nofollow">e</a>`},
		{`<a href="wss:x">w</a>`, `<a>w</a>`},
		{`<a href="ht&#9;tps://ok/">t</a>`, `<a href="https://ok/" rel="noopener noreferrer nofollow">t</a>`},
		{`<a name=x>no href</a>`, `<a>no href</a>`},
		{`<div><span>x</span></div>`, `<span>x</span>`},
		{`a<div>b</div>c`, `a b c`},
		{`<script>alert(1)</script>ok`, `ok`},
		{`<!-- c -->x`, `x`},
		{`<custom-el>text</custom-el>`, `text`},
		{`<p>a<br>b</p>`, `<p>a<br>b</p>`},
		{`<img src=x>`, ``},
		{`x &amp; &lt;y&gt; &nbsp;`, `x &amp; &lt;y&gt; &nbsp;`},
		{`<a href="/rel">r</a>`, `<a>r</a>`},
		{`<a href="mailto:a@b.c">m</a>`, `<a href="mailto:a@b.c" rel="noopener noreferrer nofollow">m</a>`},
		{`<ol start=3 onmouseover=x><li value=5>a</li></ol>`, `<ol start="3"><li value="5">a</li></ol>`},
		{`<p title="t" lang=en dir=rtl class=c id=i>x</p>`, `<p title="t" lang="en" dir="rtl">x</p>`},
	}
	p := Basic()
	for _, c := range cases {
		if got := sanitizeMust(t, p, c.in); got != c.want {
			t.Errorf("Basic(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeUGC(t *testing.T) {
	base, _ := url.Parse("https://feed.example/ep/1/")
	p := UGC()
	p.BaseURL = base
	cases := []struct{ in, want string }{
		{`<img src="cover.jpg" alt="c" onerror=x>`, `<img src="https://feed.example/ep/1/cover.jpg" alt="c">`},
		{`<a href="../2/">prev</a>`, `<a href="https://feed.example/ep/2/" rel="noopener noreferrer nofollow ugc">prev</a>`},
		{`<a href="#t">t</a>`, `<a href="https://feed.example/ep/1/#t" rel="noopener noreferrer nofollow ugc">t</a>`},
		{`<a href="//cdn.example/x">c</a>`, `<a href="https://cdn.example/x" rel="noopener noreferrer nofollow ugc">c</a>`},
		{`<img srcset="a.png 1x, b.png 2x, javascript:alert(1) 3x">`, `<img srcset="https://feed.example/ep/1/a.png 1x, https://feed.example/ep/1/b.png 2x">`},
		{`<h2 style="color: red; position: fixed; background-image: url(x)">h</h2>`, `<h2 style="color: red">h</h2>`},
		{`<span style="color: rgb(1 2 3) !important">s</span>`, `<span style="color: rgb(1 2 3) !important">s</span>`},
		{`<table><tr><td colspan=2>c</td></tr></table>`, `<table><tbody><tr><td colspan="2">c</td></tr></tbody></table>`},
		{`<p><div>x</div></p>`, `<p></p><div>x</div><p></p>`},
		{`<img alt=a srcset="x.png 1x (javascript:a), b.png 2x">`, `<img alt="a" srcset="https://feed.example/ep/1/b.png 2x">`},
		{`<a href="https:/account/delete">d</a>`, `<a href="https://feed.example/account/delete" rel="noopener noreferrer nofollow ugc">d</a>`},
		{`<a href="https:list">l</a>`, `<a href="https://feed.example/ep/1/list" rel="noopener noreferrer nofollow ugc">l</a>`},
		{`<a href="http:logout">o</a>`, `<a>o</a>`},
		{`<a href="https:\\evil.example/x">e</a>`, `<a href="https://evil.example/x" rel="noopener noreferrer nofollow ugc">e</a>`},
		{`<a href="https:javascript:alert(1)">j</a>`, `<a>j</a>`},
		{`<a href="https:a\\b">b</a>`, `<a>b</a>`},
	}
	for _, c := range cases {
		if got := sanitizeMust(t, p, c.in); got != c.want {
			t.Errorf("UGC(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	// attributionsrc is a URL attribute.
	ap := Basic()
	ap.Elements["a"] = append(ap.Elements["a"], "attributionsrc")
	if got := sanitizeMust(t, ap, `<a attributionsrc="javascript:alert(1)">a</a><a attributionsrc="https://e.com/r">b</a>`); got != `<a>a</a><a attributionsrc="https://e.com/r">b</a>` {
		t.Errorf("attributionsrc: %q", got)
	}
	// Without a base, relative URLs stay relative.
	q := UGC()
	if got := sanitizeMust(t, q, `<img src="a b.png">`); got != `<img src="a b.png">` {
		t.Errorf("relative: %q", got)
	}
}

func TestSanitizeStrictText(t *testing.T) {
	got := sanitizeMust(t, StrictText(), `<p>Hello <b>world</b></p><p>2 &lt; 3<script>x</script></p>`)
	if want := `Hello world 2 &lt; 3`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSanitizeDataImages(t *testing.T) {
	p := UGC()
	in := `<img src="data:image/png;base64,iVBORw0KGgo="><img src="data:image/svg+xml,<svg onload=alert(1)>"><a href="data:image/png;base64,AA">x</a>`
	if got := sanitizeMust(t, p, in); got != `<img><img><a>x</a>` {
		t.Errorf("default: %q", got)
	}
	p.AllowDataImages = true
	want := `<img src="data:image/png;base64,iVBORw0KGgo="><img><a>x</a>`
	if got := sanitizeMust(t, p, in); got != want {
		t.Errorf("allowed: %q", got)
	}
}

func TestSanitizeNodesDocument(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><html><head><title>T</title><style>p{}</style></head><body><p>x<script>y</script></p></body></html>`)
	before := html.OuterHTML(doc)
	got, err := Basic().SanitizeNodes(doc)
	if err != nil || got != `<p>x</p>` {
		t.Fatalf("got %q, %v", got, err)
	}
	if html.OuterHTML(doc) != before {
		t.Fatal("SanitizeNodes changed its input")
	}
}

func TestSanitizeParseFragment(t *testing.T) {
	p := UGC()
	in := `<p><div>a</div><a href="javascript:x">b</a>`
	s, _ := p.Sanitize(in)
	nodes, err := p.ParseFragment(in)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, n := range nodes {
		b.WriteString(html.OuterHTML(n))
	}
	if b.String() != s {
		t.Fatalf("ParseFragment renders %q, Sanitize gave %q", b.String(), s)
	}
}

func TestSanitizeBudgets(t *testing.T) {
	p := Basic()
	p.MaxBytes = 10
	if _, err := p.Sanitize(strings.Repeat("x", 11)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxBytes: %v", err)
	}
	p = Basic()
	p.MaxNodes = 100
	if _, err := p.Sanitize(strings.Repeat("<b>x</b>", 100)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxNodes: %v", err)
	}
	p = Basic()
	p.MaxDepth = 3
	got := sanitizeMust(t, p, strings.Repeat("<span>", 10)+"x")
	if want := "<span><span><span>x</span></span></span>"; got != want {
		t.Errorf("MaxDepth: %q", got)
	}
	// Deep input within the parser's limits is fine.
	sanitizeMust(t, Basic(), strings.Repeat("<blockquote>", 2000)+"deep")
	// Expansion past MaxBytes in the output is refused.
	p = Basic()
	p.MaxBytes = 100
	if _, err := p.Sanitize(strings.Repeat("&", 90)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("output budget: %v", err)
	}
	// Long style attributes are dropped.
	q := UGC()
	if got := sanitizeMust(t, q, `<b style="color:red;`+strings.Repeat(" ", 2000)+`">x</b>`); got != `<b>x</b>` {
		t.Errorf("style budget: %q", got)
	}
}

func TestSanitizePolicyCannotAllowDangerous(t *testing.T) {
	p := &Policy{
		Elements: map[string][]string{
			"script": nil, "style": nil, "iframe": {"src", "srcdoc"}, "svg": nil,
			"b": {"onclick", "is", "ping"}, "body": nil, "template": nil,
		},
		URLSchemes: []string{"https"},
	}
	in := `<script>a</script><style>b</style><iframe srcdoc="<script>c</script>"></iframe><svg><b>d</b></svg><b onclick=x is=y ping=z>e</b><template>f</template>`
	// <b> inside <svg> breaks out of foreign content: it is an HTML b.
	if got := sanitizeMust(t, p, in); got != `<b>d</b><b>e</b>` {
		t.Errorf("got %q", got)
	}
}
