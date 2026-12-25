package svg_test

import (
	"fmt"
	"log"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/svg"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/html"
)

const icon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" width="20" height="20">
  <style>.dot { fill: rebeccapurple }</style>
  <rect width="10" height="10" fill="white"/>
  <circle class="dot" cx="5" cy="5" r="4"/>
</svg>`

// Parse an SVG and rasterize it at twice its size.
func Example() {
	doc, err := svg.ParseString(icon, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(doc.Width, doc.Height)
	img := doc.Rasterize(40, 40)
	r, g, b, _ := img.At(20, 20).RGBA()
	fmt.Println(r>>8, g>>8, b>>8)
	// Output:
	// 20 20
	// 102 51 153
}

// The render tree is plain data: walk it to recolour every filled path
// before drawing.
func Example_recolor() {
	doc, err := svg.ParseString(icon, nil)
	if err != nil {
		log.Fatal(err)
	}
	var walk func(n svg.Node)
	walk = func(n svg.Node) {
		switch n := n.(type) {
		case *svg.Group:
			for _, c := range n.Children {
				walk(c)
			}
		case *svg.Path:
			if n.Fill != nil {
				if c, ok := n.Fill.Paint.(svg.Color); ok && c.Color != gfx.RGB(255, 255, 255) {
					n.Fill.Paint = svg.Color{Color: gfx.RGB(0, 128, 0)}
				}
			}
		}
	}
	walk(doc.Root)
	r, g, b, _ := doc.Rasterize(20, 20).At(10, 10).RGBA()
	fmt.Println(r>>8, g>>8, b>>8)
	// Output: 0 128 0
}

// Text needs fonts: Options.Fonts takes a FontSource. SystemFonts()
// uses the installed fonts; here a FontSet over chosen files gives the
// same result everywhere. Each <text> becomes a Group of glyph outlines
// with its characters in Text.
func Example_text() {
	fonts := svg.NewFontSet(sysfont.Scan("testdata/resvg/fonts"), &svg.FontSetOptions{
		Generic: map[string][]string{"sans-serif": {"Noto Sans"}},
	})
	doc, err := svg.ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="60">
  <text x="100" y="40" font-family="sans-serif" font-size="24" text-anchor="middle">
    Hello, <tspan font-weight="bold" fill="green">SVG</tspan>
  </text>
</svg>`, &svg.Options{Fonts: fonts})
	if err != nil {
		log.Fatal(err)
	}
	var walk func(g *svg.Group)
	walk = func(g *svg.Group) {
		if g.Text != "" {
			fmt.Printf("%q in %d paths\n", g.Text, len(g.Children))
		}
		for _, n := range g.Children {
			if c, ok := n.(*svg.Group); ok {
				walk(c)
			}
		}
	}
	walk(doc.Root)
	// Output: "Hello, SVG" in 2 paths
}

// Every star but the first is taken out and the first one painted red.
func ExampleElement() {
	root, err := svg.ParseElement(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 30 10">
<path class="star" d="M5 0L10 10L0 6z"/><path class="star" d="M15 0L20 10L10 6z"/><path class="star" d="M25 0L30 10L20 6z"/></svg>`))
	if err != nil {
		log.Fatal(err)
	}
	stars := 0
	for e := range root.All() {
		if class, _ := e.Attrib("", "class"); class != "star" {
			continue
		}
		if stars++; stars > 1 {
			e.Remove()
			continue
		}
		e.SetAttrib("", "fill", "red")
	}
	doc, err := svg.Build(root, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(stars, "stars,", len(doc.Root.Children[0].(*svg.Group).Children), "left")
	// Output: 3 stars, 1 left
}

// An icon in a web page takes the size of the text around it and its color.
func ExampleFromHTML() {
	doc, err := html.Parse(strings.NewReader(`<!doctype html>
<style>
	h1 { color: #0a0; font-size: 20px }
	.icon { width: 1em; height: 1em; fill: currentColor }
</style>
<h1><svg class="icon" viewBox="0 0 8 8"><circle cx="4" cy="4" r="4"/></svg> Done</h1>`))
	if err != nil {
		log.Fatal(err)
	}
	sheets := cascade.DocumentSheets(doc, "", nil)
	page := cascade.New(nil)
	page.SetEnv(media.Screen(800, 600))
	page.Add(cascade.UserAgentSheets(false)...)
	page.Add(sheets...)
	styles := page.StyleDocument(doc)

	n := doc.Find(func(n *html.Node) bool { return n.Data == "svg" })
	icon, err := svg.FromHTML(n, &svg.Options{Sheets: sheets, Parent: styles[n.Parent]})
	if err != nil {
		log.Fatal(err)
	}
	pic := icon.Rasterize(int(icon.Width), int(icon.Height))
	fmt.Println(icon.Width, icon.Height, pic.At(10, 10))
	// Output: 20 20 {0 170 0 255}
}
