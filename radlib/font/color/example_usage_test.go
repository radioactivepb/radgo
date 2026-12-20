package color_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Palette returns the colours of palette i. A Layer's PaletteIndex
// selects an entry of it.
func ExampleFont_Palette() {
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	cf := color.New(f)
	fmt.Println(cf.IsColorGlyph(5), len(cf.Palette(1)))
	fmt.Println(cf.Palette(1)[0])
	// Output:
	// true 4
	// {51 102 153 255}
}
