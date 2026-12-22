package colorglyph_test

import (
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
)

// Draw a colour glyph with its pen at (8, 40).
func Example() {
	b, err := os.ReadFile("../../../font/color/testdata/colr.ttf")
	if err != nil {
		log.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		log.Fatal(err)
	}
	f := colorglyph.New(sf)
	id := sf.GlyphIndex('G')
	s := gfx.NewSurface(64, 48)
	fmt.Println(f.Draw(s, id, 32, 8, 40, gfx.RGB(0, 0, 0), nil))
	box, _ := f.Bounds(id, 32)
	fmt.Printf("%.0f x %.0f px\n", box.W, box.H)
	// Output:
	// true
	// 26 x 26 px
}
