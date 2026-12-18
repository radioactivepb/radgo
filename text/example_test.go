package text_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// Lay out and draw a wrapped paragraph with the system UI font.
func Example() {
	fonts, err := text.ScanFonts().UI(400) // the desktop's UI font and its fallbacks
	if err != nil {
		log.Fatal(err)
	}
	face := text.NewFace(16, fonts...)
	l := face.Layout("Shaped, bidirectional, wrapped text: שלום עולם and emoji 🌞.", text.Options{MaxWidth: 240})
	fmt.Println(len(l.Lines) > 1) // it wrapped

	s := gfx.NewSurface(260, 100)
	text.NewRenderer().DrawLayout(s, l, 10, 10, gfx.RGB(28, 30, 33))
}

// Paint a colour glyph (COLR or an sbix/CBDT bitmap emoji) into a
// terminal-style cell, scaled to fit, with no Face or Renderer: for an
// app that places its own glyphs.
func ExampleFont_DrawColorGlyph() {
	font, err := text.Open("testdata/colr.ttf", 0) // a font with COLR v0 and v1 glyphs
	if err != nil {
		log.Fatal(err)
	}
	id := font.Sfnt().GlyphIndex('G')
	if !font.IsColorGlyph(id) {
		return // fill the outline instead
	}
	const cellW, cellH = 20.0, 24.0
	const size = 24.0 // the em size the app would use
	b, ok := font.ColorGlyphBounds(id, size)
	if !ok {
		b = gfx.Rect{Y: -size, W: size, H: size} // the em box above the baseline
	}
	k := min(1, cellW/b.W, cellH/b.H) // shrink to fit, never grow
	cell := gfx.NewSurface(cellW, cellH)
	// Centre the scaled box in the cell; (x, y) is the pen on the baseline.
	x := (cellW-b.W*k)/2 - b.X*k
	y := (cellH-b.H*k)/2 - b.Y*k
	fmt.Println(font.DrawColorGlyph(cell, id, size*k, x, y, gfx.RGB(220, 220, 220)))
	// Output: true
}

// Draw text with exactly the pixels of plain sRGB blending, without the
// gamma-correct coverage and stem darkening the Renderer applies by
// default (for an app comparing against stored screenshots, say).
func ExampleRenderer_noGamma() {
	fonts, err := text.ScanFonts().UI(400)
	if err != nil {
		log.Fatal(err)
	}
	r := text.NewRenderer()
	r.NoGamma, r.NoStemDarkening = true, true
	s := gfx.NewSurface(200, 30)
	s.Clear(gfx.RGB(30, 30, 30))
	r.DrawString(s, text.NewFace(13, fonts...), "Light on dark", 6, 20, gfx.RGB(230, 230, 230))
}

// Draw a variable font at other axis values: a light condensed heading
// and bold body text from one font file.
func ExampleFont_Instance() {
	font, err := text.Open("testdata/notosansmono-vf-subset.ttf", 0) // wght 100-900, wdth 62.5-100
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range font.Sfnt().Axes() {
		fmt.Printf("%s %v-%v\n", a.Tag, a.Min, a.Max)
	}
	narrow := font.Instance(map[string]float64{"wght": 300, "wdth": 75})
	bold := font.Instance(map[string]float64{"wght": 700})
	fmt.Println(bold == font.Instance(map[string]float64{"wght": 700})) // one Font per instance

	s := gfx.NewSurface(200, 60)
	r := text.NewRenderer()
	r.DrawString(s, text.NewFace(20, narrow), "Wag", 4, 24, gfx.RGB(0, 0, 0))
	r.DrawString(s, text.NewFace(14, bold), "Wag", 4, 50, gfx.RGB(0, 0, 0))
	// Output:
	// wght 100-900
	// wdth 62.5-100
	// true
}
