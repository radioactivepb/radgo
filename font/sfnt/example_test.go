package sfnt_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

func Example() {
	b, err := os.ReadFile("testdata/dejavu-subset.ttf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	fmt.Println(f.Name(sfnt.NameFamily), f.UnitsPerEm())

	g := f.GlyphIndex('A')
	adv, _ := f.GlyphAdvance(g)
	var o sfnt.Outline
	if err := f.LoadGlyph(g, &o); err != nil {
		panic(err)
	}
	fmt.Println(g != 0, adv, len(o.Segments) > 0)
	// Output:
	// DejaVu Sans 2048
	// true 1401 true
}
