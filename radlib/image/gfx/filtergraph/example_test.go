package filtergraph_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
)

// A drop shadow built from primitives, as an SVG <filter> would: blur
// the source's alpha, offset it, and merge the source over it.
func Example() {
	src := gfx.NewSurface(64, 64)
	src.FillRect(gfx.Rect{X: 16, Y: 16, W: 24, H: 24}, gfx.RGB(220, 40, 40))

	all := gfx.Rect{X: math.NaN(), Y: math.NaN(), W: math.NaN(), H: math.NaN()}
	g := &filtergraph.Graph{
		Region: gfx.Rect{X: 0, Y: 0, W: 64, H: 64},
		Nodes: []filtergraph.Node{
			{Op: filtergraph.GaussianBlur{StdDevX: 3, StdDevY: 3}, In: filtergraph.Input{Kind: filtergraph.SourceAlpha}, Subregion: all},
			{Op: filtergraph.Offset{DX: 4, DY: 4}, Subregion: all},
			{Op: filtergraph.Merge{Inputs: []filtergraph.Input{{}, {Kind: filtergraph.SourceGraphic}}}, Subregion: all},
		},
	}
	out, at, err := g.Apply(src, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(at, out.W, out.H)
	c := out.Pixel(20, 20) // the source
	fmt.Println(c.R, c.G, c.B, c.A)
	fmt.Println(out.Pixel(43, 30).A > 0) // the shadow
	// Output:
	// (0,0) 64 64
	// 220 40 40 255
	// true
}
