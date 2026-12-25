package svg

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// An inline SVG inherits from the page, and the page's rules see what is
// around it.
func TestInlineInPage(t *testing.T) {
	red, green, black, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	for name, c := range map[string]struct {
		css, before, svg string
		want, alone      color.RGBA
	}{
		"currentColor":       {`button { color: #0f0 }`, `<button><span>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"currentColor twice": {`div { color: #0f0 } b { color: currentcolor }`, `<div><b>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"inherit":            {`div { color: #0f0 } b { color: inherit }`, `<div><b>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"style attribute":    {``, `<div style="fill: #0f0">`, `<svg><rect width=10 height=10>`, green, black},
		"not inherited":      {`div { opacity: 0; display: none; fill-opacity: 1 }`, `<div>`, `<svg><rect fill="red" width=10 height=10>`, red, red},
		"around":             {`.icon > svg rect { fill: #0f0 }`, `<div class=icon>`, `<svg><rect width=10 height=10>`, green, black},
		"sibling":            {`i + svg rect { fill: #0f0 }`, `<div><i></i>text`, `<svg><rect width=10 height=10>`, green, black},
		"first child":        {`svg:first-child rect { fill: red }`, `<div><i></i>`, `<svg><rect width=10 height=10 fill="#0f0">`, green, red},
		"root":               {`:root { fill: #0f0 } svg:root rect { fill: red }`, `<div>`, `<svg><rect width=10 height=10>`, green, red},
		"custom":             {`body { --c: #0f0 }`, `<div>`, `<svg><rect style="fill: var(--c, red)" width=10 height=10>`, green, red},
		"em":                 {`body { font-size: 5px } div { font-size: 2em }`, `<div><b>`, `<svg><rect width="1em" height="1em" fill="#0f0">`, green, green},
		"em is not 1.6em":    {`body { font-size: 5px } div { font-size: .5em }`, `<div><b>`, `<svg><rect width="1em" height="1em" fill="#0f0">`, color.RGBA{}, green},
		"rem":                {`html { font-size: 10px } div { font-size: 1px }`, `<div>`, `<svg><rect width="1rem" height="1rem" fill="#0f0">`, green, green},
		"in a symbol":        {`div { color: #0f0 }`, `<div>`, `<svg><symbol id=s><rect width=10 height=10 fill="currentColor"></symbol><use href="#s">`, green, black},
		"own rule wins":      {`rect { fill: red }`, `<div>`, `<svg><style>rect { fill: #0f0 }</style><rect width=10 height=10>`, green, green},
		"language":           {`:lang(de) { fill: #0f0 }`, `<div lang="de-AT">`, `<svg><rect width=10 height=10>`, green, black},
		"font-size by var":   {`body { font-size: .3125em } div { font-size: var(--no) } b { font-size: 2em }`, `<div><b>`, `<svg><rect width="1em" height="1em" fill="#0f0">`, green, green},
		"font by var":        {`body { font-size: 5px; --f: 10px x } div { font: var(--f) }`, `<div><b>`, `<svg><rect width="1em" height="1em" fill="#0f0">`, green, green},
		"rem font size":      {`html { font-size: 62.5% }`, `<div>`, `<svg><g font-size="1rem"><rect width="1em" height="1em" fill="#0f0"/><rect y="11" width="1em" height="5"/>`, green, green},
		"rem is not 16px":    {`html { font-size: 5px }`, `<div>`, `<svg><g font-size="1rem"><rect width="1em" height="1em" fill="#0f0">`, color.RGBA{}, green},
		"vw":                 {`body { font-size: 1vw }`, `<div>`, `<svg><rect width="1em" height="1vh" fill="#0f0">`, green, color.RGBA{}},
		"window":             {`@media (max-width: 600px) { rect { fill: red } }`, `<div>`, `<svg><rect width=10 height=10 fill="#0f0">`, green, red},
		"color-mix":          {`body { color: #0f0 } div { color: color-mix(in srgb, currentcolor 50%, #0f0) }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"case":               {`DIV[TITLE] > svg rect { fill: #0f0 }`, `<div title=x>`, `<svg><rect width=10 height=10>`, green, black},
		"quirks":             {`.ICON rect { fill: #0f0 }`, `<div class=icon>`, `<svg><rect width=10 height=10>`, green, black},
		"hover":              {`div:hover rect { fill: #0f0 }`, `<div class=hover>`, `<svg><rect width=10 height=10>`, green, black},
		"hover inside":       {`rect:hover { fill: #0f0 }`, `<div>`, `<svg><rect class=hover width=10 height=10>`, green, black},
		"has a next":         {`svg:has(+ p) rect { fill: #0f0 }`, `<div>`, `<svg><rect width=10 height=10></rect></svg><p>`, green, black},
		"the next of":        {`div:has(rect):has(> svg + p) rect { fill: #0f0 }`, `<div>`, `<svg><rect width=10 height=10></rect></svg><p>`, green, black},
		"link":               {`a:link svg rect { fill: #0f0 }`, `<div><a href=x>`, `<svg><rect width=10 height=10>`, green, black},
		"no link":            {`a:link svg rect { fill: red }`, `<div><a>`, `<svg><rect width=10 height=10 fill="#0f0">`, green, green},
		"checked":            {`input:checked + svg rect { fill: #0f0 }`, `<div><input type=checkbox checked>`, `<svg><rect width=10 height=10>`, green, black},
		"disabled":           {`button:disabled svg { fill: #0f0 } button:enabled svg { fill: red }`, `<button disabled>`, `<svg><rect width=10 height=10>`, green, black},
		"has checked":        {`label:has(input:checked) rect { fill: #0f0 }`, `<label><input type=checkbox checked>`, `<svg><rect width=10 height=10>`, green, black},
		"dark":               {`:root { color-scheme: dark }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, white, white},
		"light-dark":         {`div { color-scheme: dark; --c: light-dark(red, #0f0) }`, `<div>`, `<svg><rect style="fill: var(--c)" width=10 height=10>`, green, black},
		"light and dark":     {`:root { color-scheme: light dark } div { color: light-dark(#0f0, red) }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"only light":         {`:root { color-scheme: only light } div { color: light-dark(#0f0, red) }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"dark is no color":   {`div { color-scheme: dark }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, black, black},
		"dark svg":           {`svg { color-scheme: dark }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, black, white},
		"scheme of color":    {`body { color: light-dark(#0f0, red) } div { color-scheme: dark }`, `<div>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"scheme of fill":     {`body { fill: light-dark(#0f0, red) } div { color-scheme: dark }`, `<div>`, `<svg><rect width=10 height=10>`, green, black},
		"system fill":        {`body { fill: canvastext } div { color-scheme: dark }`, `<div>`, `<svg><rect width=10 height=10>`, black, black},
		"light in dark":      {`div { color-scheme: dark; color: light-dark(red, #0f0) } b { color-scheme: light }`, `<div><b>`, `<svg><rect fill="currentColor" width=10 height=10>`, green, black},
		"mixed once":         {`body { color: #0f0 } div { color: color-mix(in srgb, currentcolor 50%, red) }`, `<div><b><i>`, `<svg><rect fill="currentColor" width=10 height=10>`, color.RGBA{128, 128, 0, 255}, black},
		"own @property":      {`@property --c { syntax: "<color>"; inherits: false; initial-value: red }`, `<div>`, `<svg><style>@property --c { syntax: "&lt;color>"; inherits: false; initial-value: #0f0 }</style><rect style="fill: var(--c)" width=10 height=10>`, green, green},
		"@property in em":    {`@property --l { syntax: "<length>"; inherits: true; initial-value: 0px } body { font-size: 5px; --l: 1em } div { font-size: 40px }`, `<div>`, `<svg><rect style="width: var(--l)" height=10 fill="red"/><rect style="x: var(--l)" width=9 height=9 fill="#0f0"/>`, green, green},
		"size after font":    {`body { --t: italic 14px serif; --s: 5px } div { font: var(--t); font-size: var(--s) }`, `<div>`, `<svg><rect x="1em" width="9" height="9" fill="#0f0"/>`, green, color.RGBA{}},
		"font after size":    {`body { --t: italic 5px serif; --s: 14px } div { font-size: var(--s); font: var(--t) }`, `<div>`, `<svg><rect width="1em" height="1em" fill="red"/><rect x="1em" width="9" height="9" fill="#0f0"/>`, green, red},
		"same rule twice":    {`body { font-size: 2.5px } .d { font-size: 2em }`, `<div class=d><div class=d>`, `<svg><rect width="1em" height="9" fill="#0f0"/><rect x="1em" width="9" height="9" fill="red"/>`, green, green},
		"inherit by var":     {`body { font-size: 10px; --i: inherit } div { font-size: .5em } b { font-size: var(--i) }`, `<div><b>`, `<svg><rect width="1em" height="9" fill="red"/><rect x="1em" width="9" height="9" fill="#0f0"/>`, green, red},
		"custom not valid":   {`body { --c: red } div { --c: var(--none) }`, `<div>`, `<svg><rect style="fill: var(--c, #0f0)" width=10 height=10>`, green, green},
		"custom is local":    {`@property --c { syntax: "<color>"; inherits: false; initial-value: #0f0 } div { --c: red }`, `<div>`, `<svg><rect style="fill: var(--c)" width=10 height=10>`, green, green},
		"bare stroke-width":  {`div { stroke: #0f0; stroke-width: 16 }`, `<div>`, `<svg><path d="M0 0V10">`, green, color.RGBA{}},
		"last child":         {`svg:last-child rect { fill: red }`, `<div>`, `<svg><rect width=10 height=10 fill="#0f0"></rect></svg><p>`, green, red},
	} {
		doc, err := html.Parse(strings.NewReader(`<style>` + c.css + `</style><body>` + c.before + strings.Replace(c.svg, "<svg", `<svg width=10 height=10`, 1)))
		if err != nil {
			t.Fatal(err)
		}
		n := doc.Find(func(n *html.Node) bool { return n.Data == "svg" })
		page := cascade.New(nil)
		page.SetEnv(media.Screen(1000, 1000))
		page.Context.PseudoClass = func(e selector.Element, s *selector.Simple) (match, known bool) {
			class, _ := e.(selector.HTMLElement).Node.Attrib("class")
			return class == "hover", s.Name == "hover"
		}
		sheets := cascade.DocumentSheets(doc, "", nil)
		page.Add(cascade.UserAgentSheets(false)...)
		page.Add(sheets...)
		draw := func(o *Options) color.Color {
			d, err := FromHTML(n, o)
			if err != nil {
				t.Fatal(err)
			}
			return d.Rasterize(10, 10).At(6, 6)
		}
		if got := draw(&Options{Sheets: sheets, Parent: page.StyleDocument(doc)[n.Parent]}); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
		if got := draw(&Options{Sheets: sheets}); got != c.alone {
			t.Errorf("%s, without Parent: %v, want %v", name, got, c.alone)
		}
	}
}

// pageSVG returns the only SVG of a page, and options for it.
func pageSVG(t *testing.T, page *cascade.Cascade, text string) (*html.Node, *Options) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	n := doc.Find(func(n *html.Node) bool { return n.Data == "svg" })
	sheets := cascade.DocumentSheets(doc, "", nil)
	page.Add(sheets...)
	return n, &Options{Sheets: sheets, Parent: page.StyleDocument(doc)[n.Parent]}
}

// A page whose cascade computes values, knows variables for env() or has
// registered custom properties is taken as it says.
func TestPageCascade(t *testing.T) {
	const body = `<style>
		div { font-size: 2em; width: env(size, 1px) }
		b { font-size: env(size, 1px) }
		i { --own: red }
	</style><div>`
	page := cascade.New(nil)
	page.EnvVar = func(name string) ([]css.Value, bool) {
		return css.ParseComponentValues("20px"), name == "size"
	}
	if err := page.RegisterProperty(cascade.Registration{Name: "--own", Syntax: "<color>", Initial: css.ParseComponentValues("#0f0")}); err != nil {
		t.Fatal(err)
	}
	n, o := pageSVG(t, page, body+`<b><i><svg width=1em height=1em><rect style="fill: var(--own)" width=20 height=20>`)
	d, err := FromHTML(n, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rasterize(20, 20).At(10, 10); d.Width != 20 || got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("%v wide and %v, want 20 and green", d.Width, got)
	}

	// Its font size at the root is 30px, and it has a mind of its own on colors.
	page = cascade.New(nil)
	page.Compute = func(s *cascade.Style, name string, v []css.Value) []css.Value {
		switch name {
		case "font-size":
			if s.Parent() == nil {
				return css.ParseComponentValues("30px")
			}
		case "color":
			return css.ParseComponentValues("#0f0")
		}
		return v
	}
	n, o = pageSVG(t, page, `<p><svg width=1em height=1rem><rect fill="currentColor" width=30 height=30>`)
	if d, err = FromHTML(n, o); err != nil {
		t.Fatal(err)
	}
	if got := d.Rasterize(30, 30).At(25, 25); d.Width != 30 || d.Height != 30 || got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("%v by %v and %v, want 30 by 30 and green", d.Width, d.Height, got)
	}
}

// A page can have more SVGs than a style may work out var() and env() for.
func TestManySVGs(t *testing.T) {
	n, o := pageSVG(t, cascade.New(nil), `<style>body { --g: 20px "Some Font", "Other Font", serif } div { font: var(--f, var(--g)) }</style><div><svg width=1em height=1em>`)
	for i := range 2000 {
		d, err := FromHTML(n, o)
		if err != nil {
			t.Fatal(err)
		}
		if d.Width != 20 {
			t.Fatalf("number %d is %v wide, want 20", i, d.Width)
		}
	}
	if got := css.Serialize(o.Parent.Value("font-size")); got != "20px" {
		t.Errorf("the page's font size is %s, want 20px", got)
	}
}

// An SVG that isn't in the page yet isn't its root.
func TestDetachedSVG(t *testing.T) {
	n, o := pageSVG(t, cascade.New(nil), `<style>:root { fill: red } div { fill: #0f0 }</style><div><svg width=10 height=10><rect width=10 height=10>`)
	n.Parent.RemoveChild(n)
	d, err := FromHTML(n, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rasterize(10, 10).At(5, 5); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("the fill is %v", got)
	}
}

// What a page says of its screen counts without the size of a window too.
func TestPageScreen(t *testing.T) {
	page := cascade.New(nil)
	page.SetEnv(&media.Env{Type: "screen", ColorScheme: "dark"})
	n, o := pageSVG(t, page, `<style>:root { color-scheme: light dark } @media (prefers-color-scheme: dark) and (width: 10px) { rect { stroke: currentColor } }</style><svg width=10 height=10><rect width=10 height=10 fill="#0f0" stroke-width=9>`)
	d, err := FromHTML(n, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rasterize(10, 10).At(2, 2); got != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("the stroke is %v, want white", got)
	}
}

// Without FromHTML the page's rules match by its kind of document too.
func TestParseInPage(t *testing.T) {
	for _, page := range []string{
		`<!doctype html><style>DIV svg { fill: #0f0 }</style><div>`,
		`<style>.W svg { fill: #0f0 }</style><div class=w>`,
	} {
		_, o := pageSVG(t, cascade.New(nil), page+`<svg>`)
		d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Rasterize(10, 10).At(5, 5); got != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("%s: %v", page, got)
		}
	}
}

// A program without a page can give a color by a style without an element.
func TestParentWithoutElement(t *testing.T) {
	parent := cascade.New(nil).Style(nil, cascade.Options{Inline: css.ParseDeclarations("color: #0f0")})
	d, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><style>:root { fill: currentColor }</style><rect width="10" height="10"/></svg>`, &Options{Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rasterize(10, 10).At(5, 5); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("the icon is %v", got)
	}
}

// An SVG in a page with many custom properties doesn't take them over anew
// for each element around it.
func TestManyCustomProperties(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<style>:root {`)
	const n = 20000
	for i := range n {
		fmt.Fprintf(&b, "--v%d:0;", i)
	}
	b.WriteString(`--v: #0f0 }</style>` + strings.Repeat("<div>", 50))
	b.WriteString(`<svg width=10 height=10><rect style="fill: var(--v)" width=10 height=10>`)
	node, o := pageSVG(t, cascade.New(nil), b.String())
	start := time.Now()
	d, err := FromHTML(node, o)
	if err != nil {
		t.Fatal(err)
	}
	// It is half a second, and was twenty.
	took := time.Since(start)
	t.Log(took)
	if took > 10*time.Second {
		t.Errorf("it took %v", took)
	}
	if got := d.Rasterize(10, 10).At(5, 5); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("the fill is %v", got)
	}
}

// An inherited length is that of the element that declares it.
func TestInheritedEm(t *testing.T) {
	width := func(s string) float64 {
		doc, err := ParseString(textHead+s+`</svg>`, &Options{Fonts: testFonts(t)})
		if err != nil {
			t.Fatal(err)
		}
		return groupBounds(doc.Root).W
	}
	got := width(`<g font-size="5" letter-spacing="2em"><text font-size="20">ab</text></g>`)
	if want := width(`<text font-size="20" letter-spacing="10">ab</text>`); got != want {
		t.Errorf("%v wide, want %v", got, want)
	}
}

// The language of the page is that of the text, for its fonts.
func TestInlineLanguage(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<html lang=de><body><p lang=ja><svg><text>x</text><text lang="fr">x</text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	n := doc.Find(func(n *html.Node) bool { return n.Data == "svg" })
	fonts := &langSource{FontSet: testFonts(t)}
	if _, err := FromHTML(n, &Options{Fonts: fonts, Parent: cascade.New(nil).StyleDocument(doc)[n.Parent]}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fonts.langs, " "); got != "ja fr" {
		t.Errorf("fonts asked for in %q, want ja and fr", got)
	}
}

type langSource struct {
	*FontSet
	langs []string
}

func (s *langSource) Face(req FontRequest, r rune) *sfnt.Font {
	if l := len(s.langs); l == 0 || s.langs[l-1] != req.Lang {
		s.langs = append(s.langs, req.Lang)
	}
	return s.FontSet.Face(req, r)
}
