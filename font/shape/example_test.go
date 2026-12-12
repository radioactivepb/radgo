package shape_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radlib-go/font/shape"
)

func Example() {
	data, err := os.ReadFile("testdata/dejavu-shape.ttf")
	if err != nil {
		panic(err)
	}
	sf, err := sfnt.Parse(data)
	if err != nil {
		panic(err)
	}
	f := shape.NewFont(sf)
	for _, g := range shape.ShapeString(f, "office", nil) {
		fmt.Println(g.ID, g.Cluster, g.XAdvance)
	}
	liga, _ := shape.ParseFeature("-liga")
	n := len(shape.ShapeString(f, "office", &shape.Options{Features: []shape.Feature{liga}}))
	fmt.Println(n, "glyphs without ligatures")
	// Output:
	// 80 0 1253
	// 687 1 1980
	// 68 4 1126
	// 70 5 1260
	// 6 glyphs without ligatures
}

func ExampleScriptOf() {
	for _, r := range "aب1́" {
		fmt.Print(shape.ScriptOf(r), " ")
	}
	fmt.Println(shape.ScriptDirection("Arab") == shape.RTL)
	// Output: Latn Arab Zyyy Zinh true
}

// Shaping an instance of a variable font: pass the instance to NewFont.
func ExampleNewFont_variable() {
	data, err := os.ReadFile("testdata/notosans-vf-layout.ttf")
	if err != nil {
		panic(err)
	}
	sf, err := sfnt.Parse(data)
	if err != nil {
		panic(err)
	}
	for _, w := range []float64{400, 900} {
		f := shape.NewFont(sf.Instance(sfnt.Variation{Tag: "wght", Value: w}))
		width := 0
		for _, g := range shape.ShapeString(f, "AVATAR", nil) {
			width += int(g.XAdvance)
		}
		fmt.Printf("wght %v: %d units\n", w, width)
	}
	// Output:
	// wght 400: 3475 units
	// wght 900: 3920 units
}
