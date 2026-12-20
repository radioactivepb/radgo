package displaylist_test

import (
	"fmt"
	"image"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/sketch/image/gfx/displaylist"
)

// Record a list, apply it to a scene, replay it on the CPU oracle and
// compare a renderer's output with it. (The package is a sketch, so this
// Example is compiled but not run: it has no Output comment.)
func Example() {
	scene := displaylist.NewScene()
	scene.SetViewport(image.Pt(800, 600), 2) // device px; device px per CSS px
	client := scene.NewClient(displaylist.DefaultQuota)

	rec := displaylist.NewRecorder(client.Store())
	rec.FillRRect(displaylist.RRect{
		Rect:  gfx.Rect{X: 10, Y: 10, W: 100, H: 50}, // CSS px
		Radii: [4]gfx.Point{{X: 8, Y: 8}, {X: 8, Y: 8}, {X: 8, Y: 8}, {X: 8, Y: 8}},
	}, displaylist.Solid(gfx.RGB(200, 40, 40)))
	pic, err := rec.Finish()
	if err != nil {
		fmt.Println(err)
		return
	}
	damage, err := client.Apply(&displaylist.Transaction{
		Epoch:    1,
		Pictures: map[displaylist.PictureID]*displaylist.Picture{1: pic},
		Layers:   []displaylist.Layer{{ID: 1, Content: 1}}, // root spatial, clip and effect
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("damaged:", damage)

	want := gfx.NewSurface(800, 600)
	if err := displaylist.Replay(want, scene); err != nil {
		fmt.Println(err)
		return
	}
	got := want // a renderer's output, such as radui gfx/gpu's RenderOffscreen
	if diff, ok := displaylist.Compare(want, got, displaylist.DefaultTolerance); !ok {
		fmt.Println("mismatch, max delta", diff.MaxDelta, "at", diff.Worst)
	}
}
