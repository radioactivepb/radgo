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

// A variable font at a named instance and at chosen axis values.
func ExampleFont_Instance() {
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
	for _, ni := range f.NamedInstances() {
		if f.Name(ni.Subfamily) == "Bold" {
			bold := f.Instance(ni.Variations...)
			fmt.Println("Bold weight", bold.Style().Weight)
		}
	}
	narrow := f.Instance(sfnt.Variation{Tag: "wdth", Value: 62.5}, sfnt.Variation{Tag: "wght", Value: 300})
	g := f.GlyphIndex('W')
	fmt.Println(f.AdvanceWidth(g), narrow.AdvanceWidth(g), narrow.NormalizedCoords())
	var o sfnt.Outline
	if err := narrow.LoadGlyph(g, &o); err != nil {
		panic(err)
	}
	// Output:
	// wght 100 400 900
	// wdth 62.5 100 100
	// Bold weight 700
	// 600 500 [-0.5 -1]
}
