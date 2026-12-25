package svg

import (
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// An inline SVG inherits from the page, and the page's rules see what is
// around it.
func TestInlineInPage(t *testing.T) {
	red, green, black := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 0, 255}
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
