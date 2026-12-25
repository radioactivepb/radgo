package render_test

import (
	"context"
	"fmt"
	"image/png"
	"io"
	"log"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/render"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// valve is a small drawing to show. A program would mostly have one from
// cad/dxf or cad/dwg.
func valve() *drawing.Drawing {
	d := &drawing.Drawing{}
	d.EnsureLayer("PIPE", drawing.Color{B: 255})
	st := drawing.Style{Layer: "PIPE", ACI: drawing.ACIByLayer}
	d.Entities = append(d.Entities,
		&drawing.Line{Style: st, P2: drawing.Point{X: 100}},
		&drawing.Circle{Style: st, Center: drawing.Point{X: 50}, Radius: 25},
	)
	return d
}

func Example() {
	img, err := render.Image(context.Background(), valve(), &render.Options{Width: 800, Margin: 20})
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(io.Discard, img); err != nil { // a file, in a program
		log.Fatal(err)
	}
	fmt.Println(img.Bounds().Size())
	// Output: (800,420)
}

// A viewer keeps a View, and draws again with it when it has changed.
func ExampleFit() {
	ctx := context.Background()
	d := valve()
	view, err := render.Fit(ctx, d, &render.Options{Width: 640, Height: 480, Margin: 20})
	if err != nil {
		log.Fatal(err)
	}
	mouse := gfx.Pt(320, 240)
	fmt.Println(view.ToDrawing(mouse))

	view = view.Zoom(mouse, 2).Pan(12, 0) // the wheel, then a drag
	fmt.Println(view.ToDrawing(mouse))

	screen := gfx.NewSurface(640, 480) // in radui, the canvas of a widget
	err = render.Draw(ctx, screen, d, &render.Options{View: view, Background: gfx.RGB(33, 40, 48)})
	fmt.Println(err)
	// Output:
	// {50 0}
	// {49 0}
	// <nil>
}
