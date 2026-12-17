package svg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// Issue #380: a pattern tile of 2^32 x 2^32 user units wrapped the int
// tw*th size check and Rasterize panicked in gfx.NewSurface.
func TestPatternTileSizeOverflow(t *testing.T) {
	for _, s := range []string{"4294967296", "65536", "1e300"} {
		src := `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><defs><pattern id="p" patternUnits="userSpaceOnUse" width="` + s + `" height="` + s + `"><rect width="5" height="5"/></pattern></defs><rect width="10" height="10" fill="url(#p)"/></svg>`
		doc, err := ParseString(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		doc.Rasterize(10, 10) // must not panic
	}
}

// Issue #388: the stops of a gradient were resolved and copied for every
// shape that uses it (n stops x n shapes). Now every paint shares one
// slice, and the allocation is linear.
func TestGradientStopsShared(t *testing.T) {
	const n = 2000
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><linearGradient id="g">`)
	b.WriteString(strings.Repeat(`<stop/>`, n))
	b.WriteString(`</linearGradient>`)
	b.WriteString(strings.Repeat(`<rect fill="url(#g)" width="1" height="1"/>`, n))
	b.WriteString(`</svg>`)
	doc, err := ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var first *Stop
	shapes := 0
	var walk func(*Group)
	walk = func(g *Group) {
		for _, c := range g.Children {
			switch c := c.(type) {
			case *Group:
				walk(c)
			case *Path:
				lg, ok := c.Fill.Paint.(*LinearGradient)
				if !ok || len(lg.Stops) != n {
					t.Fatalf("fill %T with %d stops, want a gradient of %d", c.Fill.Paint, len(lg.Stops), n)
				}
				if first == nil {
					first = &lg.Stops[0]
				} else if &lg.Stops[0] != first {
					t.Fatal("a gradient's stops were copied for another shape")
				}
				shapes++
			}
		}
	}
	walk(doc.Root)
	if shapes != n {
		t.Fatalf("%d shapes, want %d", shapes, n)
	}
}

// Issue #389: every <image> could decode up to 2^26 pixels and keep them,
// with no budget for the document. Now the document's images, nested SVG
// images included, share one budget of 2^26 pixels.
func TestImagePixelBudget(t *testing.T) {
	img := image.NewPaletted(image.Rect(0, 0, 6000, 6000), color.Palette{color.Black, color.White})
	var pb bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&pb, img); err != nil {
		t.Fatal(err)
	}
	pngURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pb.Bytes())
	inner := `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"><image width="1" height="1" href="` + pngURL + `"/></svg>`
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">`)
	// The first loads (36 megapixels); the others, raster or inside an
	// SVG image, would go over the budget.
	for i := 0; i < 3; i++ {
		fmt.Fprintf(&b, `<image width="1" height="1" href="data:image/png;n=%d;base64,%s"/>`, i, pngURL[len("data:image/png;base64,"):])
	}
	fmt.Fprintf(&b, `<image width="1" height="1" href="data:image/svg+xml;base64,%s"/>`, base64.StdEncoding.EncodeToString([]byte(inner)))
	b.WriteString(`</svg>`)
	doc, err := ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var pixels int64
	var walk func(*Group)
	walk = func(g *Group) {
		for _, c := range g.Children {
			switch c := c.(type) {
			case *Group:
				walk(c)
			case *Image:
				if c.Raster != nil {
					r := c.Raster.Bounds()
					pixels += int64(r.Dx()) * int64(r.Dy())
				}
				if c.SVG != nil {
					walk(c.SVG.Root)
				}
			}
		}
	}
	walk(doc.Root)
	if pixels != 6000*6000 {
		t.Fatalf("the document holds %d decoded pixels, want one image's %d", pixels, 6000*6000)
	}
}
