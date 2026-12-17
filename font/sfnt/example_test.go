package sfnt_test

import (
	"fmt"
	"math"
	"os"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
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

func ExampleFont_Instance() {
	b, err := os.ReadFile("testdata/cff2-vf.otf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	for _, a := range f.Axes() {
		fmt.Printf("%s %q: %v to %v, default %v\n", a.Tag, a.Name, a.Min, a.Max, a.Default)
	}

	// The bold instance; f itself still draws the default (Thin).
	bold := f.Instance(map[string]float64{"wght": 700})
	g := f.GlyphIndex('A')
	thinAdv, _ := f.GlyphAdvance(g)
	boldAdv, _ := bold.GlyphAdvance(g)
	var thin, heavy sfnt.Outline
	if err := f.LoadGlyph(g, &thin); err != nil {
		panic(err)
	}
	if err := bold.LoadGlyph(g, &heavy); err != nil {
		panic(err)
	}
	fmt.Println(thinAdv, boldAdv, math.Abs(heavy.Area()) > math.Abs(thin.Area()))
	// Output:
	// wght "Weight": 100 to 900, default 100
	// 600 660 true
}

// A variable TrueType font at chosen axis values: narrower and lighter.
func ExampleFont_Instance_trueType() {
	b, err := os.ReadFile("testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	for _, a := range f.Axes() {
		fmt.Println(a.Tag, a.Min, a.Default, a.Max)
	}
	narrow := f.Instance(map[string]float64{"wdth": 62.5, "wght": 300})
	g := f.GlyphIndex('W')
	fmt.Println(f.AdvanceWidth(g), narrow.AdvanceWidth(g), narrow.NormalizedCoords())
	fmt.Println(f.Instance(map[string]float64{"wght": 700}).Style().Weight)
	// Output:
	// wght 100 400 900
	// wdth 62.5 100 100
	// 600 500 [-0.5 -1]
	// 700
}

// List a variable font's named styles and draw one of them.
func ExampleFont_NamedInstances() {
	b, err := os.ReadFile("testdata/jetbrainsmono-vf-subset.ttf")
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(b)
	if err != nil {
		panic(err)
	}
	for _, ni := range f.NamedInstances() {
		if ni.Name == "SemiBold" {
			fmt.Println(ni.Name, ni.Coords, f.Instance(ni.Coords).Style().Weight)
		}
	}
	// Output:
	// SemiBold map[wght:600] 600
}
