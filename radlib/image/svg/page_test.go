package svg

import (
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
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
	} {
		doc, err := html.Parse(strings.NewReader(`<style>` + c.css + `</style><body>` + c.before + strings.Replace(c.svg, "<svg", `<svg width=10 height=10`, 1)))
		if err != nil {
			t.Fatal(err)
		}
		n := doc.Find(func(n *html.Node) bool { return n.Data == "svg" })
		page := cascade.New(nil)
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
