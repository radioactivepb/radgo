package outlinetext_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
	"git.radon.win/radon/radlib-go/v2/font/outlinetext"
)

// A plotted "L" made of two filled bars, as a PDF plot draws it, reads
// back as text. Real input comes from the filled paths of a PDF page.
func Example() {
	bar := func(x0, y0, x1, y1 float64) []drawing.Point {
		return []drawing.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
	}
	// Arial's "L" at a 10-unit em: stem and foot.
	polys := []outlinetext.Poly{
		{Rings: [][]drawing.Point{bar(0.73, 0, 1.68, 7.16)}, Key: "k", Tag: 0},
		{Rings: [][]drawing.Point{bar(1.68, 0, 5.21, 0.84)}, Key: "k", Tag: 1},
	}
	rz, err := outlinetext.New(&outlinetext.Options{NoSystemFonts: true, MaxCapH: 40})
	if err != nil {
		panic(err)
	}
	runs, err := rz.Recognize(polys)
	if err != nil {
		panic(err)
	}
	for _, r := range runs {
		fmt.Printf("%q size %.0f\n", r.Text(), r.Size)
	}
	// Output: "L" size 10
}

// Untrusted pages get a deadline, so one hostile page cannot hold a core
// for long. On timeout RecognizeContext returns context.DeadlineExceeded.
func ExampleRecognizer_RecognizeContext() {
	bar := func(x0, y0, x1, y1 float64) []drawing.Point {
		return []drawing.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
	}
	polys := []outlinetext.Poly{
		{Rings: [][]drawing.Point{bar(0.73, 0, 1.68, 7.16)}, Key: "k", Tag: 0},
		{Rings: [][]drawing.Point{bar(1.68, 0, 5.21, 0.84)}, Key: "k", Tag: 1},
	}
	rz, err := outlinetext.New(&outlinetext.Options{NoSystemFonts: true, MaxCapH: 40})
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runs, err := rz.RecognizeContext(ctx, polys)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, r := range runs {
		fmt.Printf("%q\n", r.Text())
	}
	// Output: "L"
}
