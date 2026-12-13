package cascade

import (
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/media"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// styleOf styles the element with the given id in an HTML snippet.
func styleOf(t *testing.T, c *Cascade, body, id string) *Style {
	t.Helper()
	if !strings.HasPrefix(body, "<!") {
		body = "<!DOCTYPE html>" + body
	}
	doc := html.ParseString(body)
	c.Add(DocumentSheets(doc, "", nil)...)
	for n, s := range c.StyleDocument(doc) {
		if v, ok := n.Attrib("id"); ok && v == id {
			return s
		}
	}
	t.Fatalf("no element %q", id)
	return nil
}

func val(s *Style, name string) string { return css.Serialize(s.Value(name)) }

func TestDeclarations(t *testing.T) {
	c := New(nil)
	s := styleOf(t, c, `<style>
@layer base { x-a { color: red } }
x-a.k { color: blue }
x-a { color: green !important }
</style><x-a id=a class=k style="color: pink"></x-a>`, "a")
	ds := s.Declarations("color")
	if len(ds) != 4 {
		t.Fatalf("got %d declarations", len(ds))
	}
	w := ds[0]
	if !w.Important || w.Source != FromRule || w.Origin != Author || css.Serialize(w.Value) != "green" {
		t.Errorf("winner = %+v", w)
	}
	if ds[1].Source != FromInline || ds[2].Specificity != (selector.Specificity{B: 1, C: 1}) || ds[3].Layer != "base" {
		t.Errorf("order: %v %v %v", ds[1].Source, ds[2].Specificity, ds[3].Layer)
	}
	if ds[3].Rule == nil || ds[3].Sheet == nil || ds[3].Selector.String() != "x-a" || ds[3].Decl.Name != "color" {
		t.Errorf("rule info missing: %+v", ds[3])
	}
	if d := s.Declared("margin-left"); d != nil {
		t.Errorf("margin-left declared: %+v", d)
	}
	if got := s.Names(); strings.Join(got, ",") != "color" {
		t.Errorf("Names = %v", got)
	}
}

func TestShorthandSource(t *testing.T) {
	c := New(nil)
	s := styleOf(t, c, `<style>x-a { margin: 1px 2px; margin-inline-start: 5px }</style><x-a id=a></x-a>`, "a")
	if d := s.Declared("margin-left"); d == nil || d.Decl.Name != "margin-inline-start" || d.Property != "margin-left" {
		t.Errorf("margin-left from %+v", d)
	}
	if d := s.Declared("margin-inline-end"); d == nil || d.Decl.Name != "margin" || css.Serialize(d.Value) != "2px" {
		t.Errorf("margin-inline-end from %+v", d)
	}
	if v := val(s, "margin-inline-start"); v != "5px" {
		t.Errorf("margin-inline-start = %q", v)
	}
	if s.Value("margin") != nil || s.Value("frob") != nil {
		t.Error("shorthand or unknown property has a value")
	}
}

func TestOriginsAndHints(t *testing.T) {
	c := New(nil)
	c.Add(NewSheet(`x-a { color: red !important; margin-left: 1px; padding-left: 1px } x-b { color: red }`, UserAgent))
	c.Add(NewSheet(`x-a { color: blue !important; margin-left: 2px } x-b { color: revert }`, User))
	s := styleOf(t, c, `<style>x-a { color: green !important; margin-left: 3px } x-b { color: revert }</style><x-a id=a></x-a><x-b id=b></x-b>`, "a")
	if v := val(s, "color"); v != "red" {
		t.Errorf("important UA color = %q", v)
	}
	if v := val(s, "margin-left"); v != "3px" {
		t.Errorf("margin-left = %q", v)
	}
	el := s.Element()
	s2 := c.Style(el, Options{Hints: css.ParseDeclarations("padding-left: 9px; margin-left: 9px; color: teal !important")})
	if v := val(s2, "padding-left"); v != "9px" {
		t.Errorf("hint padding-left = %q (hints beat the UA origin)", v)
	}
	if v := val(s2, "margin-left"); v != "3px" {
		t.Errorf("hint margin-left = %q (author rules beat hints)", v)
	}
	if d := s2.Declared("padding-left"); d == nil || d.Source != FromHint {
		t.Errorf("padding-left from %+v", d)
	}
	b := c.Style(el.NextSibling(), Options{})
	if v := val(b, "color"); v != "red" {
		t.Errorf("revert through user to UA = %q", v)
	}
}

func TestAnimationsTransitions(t *testing.T) {
	c := New(nil)
	c.Add(NewSheet(`x-a { color: red; margin-left: 1px !important }`, Author))
	doc := html.ParseString("<x-a></x-a>")
	el := selector.HTML(doc.FirstChild.LastChild.FirstChild)
	s := c.Style(el, Options{
		Animations:  css.ParseDeclarations("color: blue; margin-left: 2px"),
		Transitions: css.ParseDeclarations("padding-left: 3px"),
	})
	if v := val(s, "color"); v != "blue" {
		t.Errorf("animated color = %q", v)
	}
	if v := val(s, "margin-left"); v != "1px" {
		t.Errorf("important beats animation: %q", v)
	}
	if v := val(s, "padding-left"); v != "3px" {
		t.Errorf("transition = %q", v)
	}
	s = c.Style(el, Options{Transitions: css.ParseDeclarations("margin-left: 4px")})
	if v := val(s, "margin-left"); v != "4px" {
		t.Errorf("transition beats important: %q", v)
	}
}

func TestSetEnvAndUpdate(t *testing.T) {
	c := New(nil)
	sheet := NewSheet(`@media (max-width: 600px) { x-a { color: red } }`, Author)
	c.Add(sheet)
	doc := html.ParseString("<x-a></x-a>")
	el := selector.HTML(doc.FirstChild.LastChild.FirstChild)
	if v := val(c.Style(el, Options{}), "color"); v != "CanvasText" {
		t.Errorf("1024px wide: %q", v)
	}
	c.SetEnv(media.Screen(400, 300))
	if v := val(c.Style(el, Options{}), "color"); v != "red" {
		t.Errorf("400px wide: %q", v)
	}
	sheet.Rules = css.ParseStylesheet(`x-a { color: blue }`)
	c.Update(sheet)
	if v := val(c.Style(el, Options{}), "color"); v != "blue" {
		t.Errorf("after Update: %q", v)
	}
	sheet.Disabled = true
	c.Update()
	if v := val(c.Style(el, Options{}), "color"); v != "CanvasText" {
		t.Errorf("disabled: %q", v)
	}
	c.Remove(sheet)
	if len(c.Sheets()) != 0 {
		t.Error("Remove left the sheet")
	}
	sheet.Disabled = false
	sheet.Media = media.Parse("print")
	c.Add(sheet)
	if v := val(c.Style(el, Options{}), "color"); v != "CanvasText" {
		t.Errorf("print sheet on screen: %q", v)
	}
}

func TestImports(t *testing.T) {
	sheets := map[string]string{
		"https://x.test/a.css":       `@import "sub/b.css"; x-a { color: red }`,
		"https://x.test/sub/b.css":   `@import url(../a.css); @import "c.css" layer(lib); x-a { margin-left: 1px }`,
		"https://x.test/sub/c.css":   `x-a { padding-left: 2px; color: blue !important }`,
		"https://x.test/late.css":    `x-a { color: green }`,
		"https://x.test/missing.css": "",
	}
	var loaded []string
	c := New(nil)
	c.Loader = func(u string) (*Sheet, error) {
		loaded = append(loaded, u)
		src, ok := sheets[u]
		if !ok || src == "" {
			return nil, errors.New("not found")
		}
		return NewSheet(src, User), nil
	}
	main := NewSheet(`@import "a.css"; @import "missing.css"; x-b {} @import "late.css";`, Author)
	main.URL = "https://x.test/index.css"
	c.Add(main)
	doc := html.ParseString("<x-a></x-a>")
	s := c.Style(selector.HTML(doc.FirstChild.LastChild.FirstChild), Options{})
	if v := val(s, "color"); v != "blue" {
		t.Errorf("color = %q", v)
	}
	if v := val(s, "margin-left") + val(s, "padding-left"); v != "1px2px" {
		t.Errorf("imported values = %q", v)
	}
	if d := s.Declared("color"); d.Layer != "lib" || d.Origin != Author || d.Sheet != main {
		t.Errorf("imported declaration: layer %q origin %v", d.Layer, d.Origin)
	}
	want := "https://x.test/a.css https://x.test/sub/b.css https://x.test/sub/c.css https://x.test/missing.css"
	if got := strings.Join(loaded, " "); got != want {
		t.Errorf("loaded %s", got)
	}
}

func TestRegisterProperty(t *testing.T) {
	c := New(nil)
	for _, r := range []Registration{
		{Name: "x", Syntax: "*"},
		{Name: "--a", Syntax: "<length>"},
		{Name: "--a", Syntax: "<length>", Initial: css.ParseComponentValues("red")},
		{Name: "--a", Syntax: "<frob", Initial: css.ParseComponentValues("1px")},
		{Name: "--a", Syntax: "<length>", Initial: css.ParseComponentValues("var(--b)")},
	} {
		if err := c.RegisterProperty(r); err == nil {
			t.Errorf("%+v registered", r)
		}
	}
	if err := c.RegisterProperty(Registration{Name: "--gap", Syntax: "<length> | auto", Inherits: false, Initial: css.ParseComponentValues("auto")}); err != nil {
		t.Fatal(err)
	}
	s := styleOf(t, c, `<style>
@property --gap { syntax: "<color>"; inherits: true; initial-value: red }
x-p { --gap: 4px } x-b { --gap: blue }
</style><x-p id=p><x-a id=a></x-a><x-b id=b></x-b></x-p>`, "p")
	if v, _ := s.Custom("--gap"); css.Serialize(v) != "4px" {
		t.Errorf("--gap = %q", css.Serialize(v))
	}
	a := c.Style(s.Element().FirstChild(), Options{Parent: s})
	if v, _ := a.Custom("--gap"); css.Serialize(v) != "auto" {
		t.Errorf("non-inherited --gap = %q", css.Serialize(v))
	}
	b := c.Style(s.Element().FirstChild().NextSibling(), Options{Parent: s})
	if v, _ := b.Custom("--gap"); css.Serialize(v) != "auto" {
		t.Errorf("invalid --gap = %q", css.Serialize(v))
	}
	if r := c.Registered("--gap"); r == nil || r.Syntax != "<length> | auto" {
		t.Errorf("Registered = %+v", r)
	}
	if got := strings.Join(a.CustomNames(), ","); got != "--gap" {
		t.Errorf("CustomNames = %s", got)
	}
}

func TestSubstitutionLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("x-a { --v0: x x x x;")
	for i := 1; i < 20; i++ {
		b.WriteString(" --v" + itoa(i) + ": var(--v" + itoa(i-1) + ") var(--v" + itoa(i-1) + ");")
	}
	b.WriteString(" margin-left: var(--v19, 1px); }")
	c := New(nil)
	s := styleOf(t, c, "<style>"+b.String()+"</style><x-a id=a></x-a>", "a")
	if _, ok := s.Custom("--v19"); ok {
		t.Error("--v19 has a value of 2 million tokens")
	}
	if v, ok := s.Custom("--v10"); !ok || len(v) < 4096 {
		t.Errorf("--v10 has %d values", len(v))
	}
	if v := val(s, "margin-left"); v != "1px" {
		t.Errorf("margin-left = %q", v)
	}
}

func TestAtRules(t *testing.T) {
	c := New(nil)
	c.Add(NewSheet(`@keyframes spin { to { rotate: 1turn } }`, UserAgent))
	c.Add(NewSheet(`
@layer a, b;
@layer b { @keyframes spin { from { opacity: 0 } } }
@keyframes spin { 50% { opacity: .5 } }
@layer a { @keyframes spin {} }
@media print { @font-face { font-family: P } }
@font-face { font-family: X; src: url(x.woff2) }
@supports (display: frob) { @font-face { font-family: Y } }
x-a { @keyframes nested {} }
`, Author))
	ks := c.AtRules("keyframes")
	var got []string
	for _, k := range ks {
		got = append(got, k.Origin.String()+":"+k.Layer)
	}
	if strings.Join(got, " ") != "user-agent: author:a author:b author:" {
		t.Errorf("keyframes order: %v", got)
	}
	if ff := c.AtRules("font-face"); len(ff) != 1 || css.Serialize(ff[0].Rule.Decls[0].Value) != "X" {
		t.Errorf("font-face: %d", len(ff))
	}
	if n := c.AtRules("KEYFRAMES"); len(n) != 4 {
		t.Error("AtRules is case-sensitive")
	}
}

func TestPseudoElements(t *testing.T) {
	c := New(nil)
	c.Context.PseudoClass = func(e selector.Element, s *selector.Simple) (bool, bool) {
		return s.Name == "hover", s.Name == "hover"
	}
	s := styleOf(t, c, `<style>
x-a { color: red } x-a::before { content: "a" } x-a::part(label):hover { margin-left: 2px }
x-a::part(label) { color: blue } x-a::highlight(hi) { color: green }
</style><x-a id=a></x-a>`, "a")
	el := s.Element()
	for _, tc := range []struct{ pe, prop, want string }{
		{"before", "content", `"a"`},
		{"::before", "color", "red"},
		{"::BEFORE", "content", `"a"`},
		{"::part(label)", "margin-left", "2px"},
		{"::after", "content", "normal"},
		{"part(label)", "color", "blue"},
		{"::highlight( hi )", "color", "green"},
		{"::part(other)", "color", "red"},
	} {
		ps := c.Style(el, Options{PseudoElement: tc.pe, Parent: s})
		if v := val(ps, tc.prop); v != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.pe, tc.prop, v, tc.want)
		}
	}
}

func TestLogical(t *testing.T) {
	for _, tc := range []struct{ wm, dir, logical, want string }{
		{"horizontal-tb", "ltr", "margin-inline-start", "margin-left"},
		{"horizontal-tb", "rtl", "margin-inline-start", "margin-right"},
		{"horizontal-tb", "ltr", "padding-block-end", "padding-bottom"},
		{"vertical-rl", "ltr", "margin-block-start", "margin-right"},
		{"vertical-rl", "rtl", "margin-inline-start", "margin-bottom"},
		{"vertical-lr", "ltr", "border-block-end-color", "border-right-color"},
		{"sideways-lr", "ltr", "inset-inline-start", "bottom"},
		{"sideways-rl", "ltr", "scroll-margin-inline-end", "scroll-margin-bottom"},
		{"horizontal-tb", "ltr", "border-start-end-radius", "border-top-right-radius"},
		{"horizontal-tb", "rtl", "border-start-end-radius", "border-top-left-radius"},
		{"vertical-rl", "ltr", "border-end-start-radius", "border-top-left-radius"},
		{"vertical-lr", "ltr", "border-start-start-radius", "border-top-left-radius"},
		{"horizontal-tb", "ltr", "inline-size", "width"},
		{"vertical-rl", "ltr", "min-inline-size", "min-height"},
		{"vertical-lr", "ltr", "max-block-size", "max-width"},
		{"vertical-lr", "ltr", "overflow-block", "overflow-x"},
		{"vertical-lr", "ltr", "contain-intrinsic-block-size", "contain-intrinsic-width"},
		{"horizontal-tb", "ltr", "grid-row-start", "grid-row-start"},
		{"horizontal-tb", "ltr", "text-align-last", "text-align-last"},
		{"horizontal-tb", "ltr", "border-block-start", "border-block-start"},
	} {
		if got := physical(tc.logical, tc.wm, tc.dir); got != tc.want {
			t.Errorf("%s %s %s = %s, want %s", tc.wm, tc.dir, tc.logical, got, tc.want)
		}
	}
}

func TestComputeHook(t *testing.T) {
	c := New(nil)
	calls := 0
	c.Compute = func(s *Style, name string, v []css.Value) []css.Value {
		calls++
		if name == "font-size" && len(v) == 1 && v[0].Type == css.Dimension && v[0].Unit == "em" {
			parent := 16.0
			if p := s.Parent(); p != nil {
				parent = trim(p.Value("font-size"))[0].Num
			}
			return css.ParseComponentValues(css.FormatNumber(v[0].Num*parent) + "px")
		}
		if name == "font-size" && identOf(v, "") == "medium" {
			return css.ParseComponentValues("16px")
		}
		return v
	}
	s := styleOf(t, c, `<style>x-p { font-size: 2em } x-a { font-size: 1.5em }</style><x-p id=p><x-a id=a><x-b id=b></x-b></x-a></x-p>`, "p")
	a := c.Style(s.Element().FirstChild(), Options{Parent: s})
	b := c.Style(a.Element().FirstChild(), Options{Parent: a})
	if v := val(b, "font-size"); v != "48px" {
		t.Errorf("inherited font-size = %q", v)
	}
	if v := css.Serialize(a.Specified("font-size")); v != "1.5em" {
		t.Errorf("specified font-size = %q", v)
	}
	n := calls
	val(b, "font-size")
	if calls != n {
		t.Error("computed values are not remembered")
	}
}

func TestNamespaceAndQuirks(t *testing.T) {
	c := New(nil)
	s := styleOf(t, c, `<!-- quirks --><style>.Foo { color: green } #bar { margin-left: 2px }</style><x-a id=Bar class=foo></x-a>`, "Bar")
	if v := val(s, "color"); v != "green" {
		t.Errorf("quirks class match: %q", v)
	}
	if v := val(s, "margin-left"); v != "2px" {
		t.Errorf("quirks id match: %q", v)
	}
	c = New(nil)
	s = styleOf(t, c, `<!DOCTYPE html><style>.Foo { color: green }</style><x-a id=a class=foo></x-a>`, "a")
	if v := val(s, "color"); v == "green" {
		t.Error("no-quirks class matched case-insensitively")
	}
}

func TestOrderedRules(t *testing.T) {
	// @import after other rules, @namespace after rules and nested
	// at-rules that cannot nest are ignored.
	c := New(nil)
	c.Loader = func(string) (*Sheet, error) { return NewSheet("x-a { color: red }", Author), nil }
	s := styleOf(t, c, `<style>
@charset "utf-8";
@layer l;
@namespace url(http://www.w3.org/1999/xhtml);
x-a { color: green }
@import "late.css";
@namespace url(http://example.com/);
x-a { margin-left: 1px; @font-face { } @property --x { syntax: "*"; inherits: false } }
@property --bad { syntax: "<length>"; inherits: maybe; initial-value: 1px }
@layer initial { x-a { color: red } }
@layer a..b { x-a { color: red } }
@media print { x-a { color: red } }
x-a { @media screen { padding-left: 3px } }
</style><x-a id=a></x-a>`, "a")
	if v := val(s, "color") + " " + val(s, "margin-left") + " " + val(s, "padding-left"); v != "green 1px 3px" {
		t.Errorf("got %q", v)
	}
	if c.Registered("--bad") != nil || c.Registered("--x") != nil {
		t.Error("invalid or nested @property registered")
	}
}

func TestUserAgentSheets(t *testing.T) {
	c := New(nil)
	c.Add(UserAgentSheets(true)...)
	s := styleOf(t, c, `<!-- quirks --><style>.l { text-align: left }</style>
<p id=c align=center>a</p><p id=l class=l align=center>b</p><form id=f></form><h2 id=h>h</h2>`, "c")
	if v := val(s, "text-align"); v != "center" {
		t.Errorf("align=center hint: %q", v)
	}
	if d := s.Declared("text-align"); d == nil || d.Source != FromHint || d.Specificity != (selector.Specificity{}) {
		t.Errorf("hint declaration: %+v", d)
	}
	l := c.Style(s.Element().NextSibling(), Options{Parent: s.Parent()})
	if v := val(l, "text-align"); v != "left" {
		t.Errorf("author rule vs hint: %q", v)
	}
	f := c.Style(l.Element().NextSibling(), Options{Parent: s.Parent()})
	if v := val(f, "margin-block-end"); v != "1em" {
		t.Errorf("quirks form margin: %q", v)
	}
	h := c.Style(f.Element().NextSibling(), Options{Parent: s.Parent()})
	if v := val(h, "font-size") + " " + val(h, "font-weight") + " " + val(h, "display"); v != "1.50em bold block" {
		t.Errorf(":heading(2) rules: %q", v)
	}
	if n := len(UserAgentSheets(false)); n != 2 {
		t.Errorf("%d sheets without quirks", n)
	}
}
