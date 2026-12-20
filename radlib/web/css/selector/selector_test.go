package selector

import (
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/html"
)

func TestSpecificity(t *testing.T) {
	tests := []struct {
		sel  string
		want Specificity
	}{
		{"*", Specificity{}},
		{"li", Specificity{0, 0, 1}},
		{"ul li", Specificity{0, 0, 2}},
		{"ul ol+li", Specificity{0, 0, 3}},
		{"h1 + *[rel=up]", Specificity{0, 1, 1}},
		{"ul ol li.red", Specificity{0, 1, 3}},
		{"li.red.level", Specificity{0, 2, 1}},
		{"#x34y", Specificity{1, 0, 0}},
		{"#s12:not(FOO)", Specificity{1, 0, 1}},
		{".foo :is(.bar, #baz)", Specificity{1, 1, 0}},
		{":where(#a, .b) p", Specificity{0, 0, 1}},
		{":not(em, strong#foo)", Specificity{1, 0, 1}},
		{":has(> img.x)", Specificity{0, 1, 1}},
		{":nth-child(2n+1 of li.x, #y)", Specificity{1, 1, 0}},
		{":nth-child(2n)", Specificity{0, 1, 0}},
		{"p::before", Specificity{0, 0, 2}},
		{"p:first-line", Specificity{0, 0, 2}},
		{"::part(x):hover", Specificity{0, 1, 1}},
		{"&", Specificity{0, 1, 0}},
	}
	for _, tt := range tests {
		l, err := Parse(tt.sel, nil)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.sel, err)
			continue
		}
		if got := l[0].Specificity(); got != tt.want {
			t.Errorf("%q: specificity %v, want %v", tt.sel, got, tt.want)
		}
	}
	// Nesting: & counts as the parent's most specific selector.
	parent := MustParse(".a, #b")
	l, err := Parse("& > p", &Options{Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	if got := l[0].Specificity(); got != (Specificity{1, 0, 1}) {
		t.Errorf("& > p in .a, #b: %v", got)
	}
	if (Specificity{0, 2, 0}).Compare(Specificity{0, 1, 9}) != 1 || (Specificity{}).Compare(Specificity{}) != 0 {
		t.Error("Compare")
	}
}

const nestDoc = `<!DOCTYPE html><div class=card id=c1><h2 id=t1>T</h2><p id=p1>a</p><div id=inner><p id=p2>b</p></div></div><p id=p3>c</p>`

func ids(ns []*html.Node) string {
	var s []string
	for _, n := range ns {
		id, _ := n.Attrib("id")
		s = append(s, id)
	}
	return strings.Join(s, " ")
}

func TestNesting(t *testing.T) {
	doc := html.ParseString(nestDoc)
	parent := MustParse(".card")
	tests := []struct{ sel, want, text string }{
		{"p", "p1 p2", "& p"},
		{"> p", "p1", "& > p"},
		{"& > p", "p1", "& > p"},
		{"+ p", "p3", "& + p"},
		{"~ p, h2", "t1 p3", "& ~ p, & h2"},
		{".x &, & #p2", "p2", ".x &, & #p2"},
		{":is(&) p", "p1 p2", ":is(&) p"},
	}
	for _, tt := range tests {
		l, err := Parse(tt.sel, &Options{Parent: parent})
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.sel, err)
			continue
		}
		if got := ids(l.QueryAll(doc)); got != tt.want {
			t.Errorf("%q: %q, want %q", tt.sel, got, tt.want)
		}
		if got := l.String(); got != tt.text {
			t.Errorf("%q serializes as %q, want %q", tt.sel, got, tt.text)
		}
	}
	// Without a parent, a relative selector needs Options.Relative and
	// matches against the scope.
	if _, err := Parse("> p", nil); !errors.Is(err, ErrSyntax) {
		t.Errorf("> p without Relative: %v", err)
	}
	l, err := Parse("> p", &Options{Relative: true})
	if err != nil {
		t.Fatal(err)
	}
	inner := HTML(must(Query(doc, "#inner")))
	p2 := HTML(must(Query(doc, "#p2")))
	p1 := HTML(must(Query(doc, "#p1")))
	ctx := &Context{HTML: true, Scope: inner}
	if !l[0].Match(p2, ctx) || l[0].Match(p1, ctx) {
		t.Error("relative > p against scope #inner")
	}
}

func must(n *html.Node, err error) *html.Node {
	if err != nil || n == nil {
		panic("no match")
	}
	return n
}

func TestNamespaces(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><svg id=s><a id=sa xlink:href=x></a><rect id="r"/></svg><a id=ha href=y></a>`)
	opts := &Options{Namespaces: map[string]string{"svg": html.SVGNS, "h": html.HTMLNS, "xl": html.XLinkNS}}
	tests := []struct{ sel, want, text string }{
		{"svg|a", "sa", "svg|a"},
		{"h|a", "ha", "h|a"},
		{"svg|*", "s sa r", "svg|*"},
		{"[xl|href]", "sa", "[xl|href]"},
		{"[*|href]", "sa ha", "[*|href]"},
		{"[href]", "ha", "[href]"},
		{"|a", "", "|a"},
	}
	for _, tt := range tests {
		l, err := Parse(tt.sel, opts)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.sel, err)
			continue
		}
		if got := ids(l.QueryAll(doc)); got != tt.want {
			t.Errorf("%q: %q, want %q", tt.sel, got, tt.want)
		}
		if got := l.String(); got != tt.text {
			t.Errorf("%q serializes as %q, want %q", tt.sel, got, tt.text)
		}
	}
	if _, err := Parse("foo|a", opts); !errors.Is(err, ErrPrefix) {
		t.Errorf("undeclared prefix: %v", err)
	}
	// A default namespace applies to compounds without a type selector
	// too, but not to attributes.
	l, err := Parse("a, *|rect, [href], [*|href]", &Options{DefaultNamespace: html.SVGNS})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(l.QueryAll(doc)); got != "sa r" {
		t.Errorf("default namespace: %q", got)
	}
}

func TestPseudoClassHook(t *testing.T) {
	doc := html.ParseString(`<!DOCTYPE html><p id=a>x</p><p id=b>y</p>`)
	l, err := Parse("p:hover, p:--fancy, p:x-state(on)", &Options{PseudoClasses: []string{"--fancy", "x-state("}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := HTMLContext(doc)
	ctx.PseudoClass = func(e Element, s *Simple) (bool, bool) {
		id, _ := e.(HTMLElement).Node.Attrib("id")
		switch s.Name {
		case "hover":
			return id == "a", true
		case "x-state":
			return id == "b" && s.Raw[0].Value == "on", true
		}
		return false, false
	}
	var got []string
	for _, n := range []*html.Node{must(Query(doc, "#a")), must(Query(doc, "#b"))} {
		if l.Match(HTML(n), ctx) {
			got = append(got, n.Attr[0].Val)
		}
	}
	if strings.Join(got, " ") != "a b" {
		t.Errorf("hook matches %v", got)
	}
	if _, err := Parse("p:--fancy", nil); !errors.Is(err, ErrUnknown) {
		t.Errorf("unregistered pseudo-class: %v", err)
	}
}

// TestLinear checks that descendant chains do not backtrack
// exponentially on a deep tree.
func TestLinear(t *testing.T) {
	const depth = 3000
	src := strings.Repeat("<div>", depth) + "<p>x</p>"
	doc := html.ParseString(src)
	sel := strings.Repeat("div ", 30) + "span p"
	l := MustParse(sel)
	if got := l.QueryAll(doc); len(got) != 0 {
		t.Fatalf("matched %d", len(got))
	}
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat(":not(", 100) + "p" + strings.Repeat(")", 100)
	if _, err := Parse(deep, nil); err == nil {
		t.Error("100 nested :not() accepted")
	}
	// :is() is forgiving, so too deep an argument just becomes empty.
	deep = strings.Repeat(":is(", 100) + "p" + strings.Repeat(")", 100)
	if l, err := Parse(deep, nil); err != nil || l.Match(HTML(html.ParseString("<p>").FirstChild), nil) {
		t.Errorf("100 nested :is(): %v", err)
	}
	nth := ":nth-child(n of :nth-child(n of :nth-child(n of :nth-child(n of p))))"
	if _, err := Parse(nth, nil); err == nil {
		t.Error("4 nested :nth-child(of) accepted")
	}
	if _, err := Parse(":has(:is(:has(p)))", nil); err == nil {
		t.Error(":has inside :has accepted")
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"a > b", ":is(p, .x)::before", "[a|=b i]", ":nth-child(2n+1 of .x)", "&:has(> img)", "svg|*", `#\31 .a\:b`} {
		f.Add(s)
	}
	doc := html.ParseString(nestDoc)
	f.Fuzz(func(t *testing.T, s string) {
		l, err := Parse(s, &Options{Relative: true, Namespaces: map[string]string{"svg": html.SVGNS}})
		if err != nil {
			return
		}
		text := l.String()
		l2, err := Parse(text, &Options{Relative: true, Namespaces: map[string]string{"svg": html.SVGNS}})
		if err != nil {
			t.Fatalf("%q serialized as %q, which does not parse: %v", s, text, err)
		}
		if l2.String() != text {
			t.Fatalf("%q: %q reserializes as %q", s, text, l2.String())
		}
		if l[0].Specificity() != l2[0].Specificity() {
			t.Fatalf("%q: specificity changed after round trip", s)
		}
		l.QueryAll(doc)
	})
}

func TestHeading(t *testing.T) {
	doc := html.ParseString(`<h1 id=a></h1><section headingoffset=2><h2 id=b></h2><div headingreset headingoffset=1><h3 id=c></h3></div></section><h6 id=d headingoffset=5></h6><p id=e></p>`)
	for sel, want := range map[string]string{
		":heading":       "a b c d",
		":heading(1)":    "a",
		":heading(4)":    "b c",
		":heading(4, 9)": "b c d",
		"h6:heading(9)":  "d",
	} {
		var got []string
		for _, n := range MustParse(sel).QueryAll(doc) {
			id, _ := n.Attrib("id")
			got = append(got, id)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s matched %v, want %s", sel, got, want)
		}
	}
	for _, bad := range []string{":heading()", ":heading(1.0)", ":heading(a)", ":heading(1 2)"} {
		if _, err := Parse(bad, nil); err == nil {
			t.Errorf("%s parsed", bad)
		}
	}
	if s := MustParse(":heading(1, 2)").String(); s != ":heading(1, 2)" {
		t.Errorf("serialized as %q", s)
	}
}
