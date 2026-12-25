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

	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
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
// shape that uses it (n stops x n shapes), and, with the first fix, for
// every gradient that hrefs the one holding them. Now every paint shares
// one slice, and the allocation is linear.
func TestGradientStopsShared(t *testing.T) {
	const n = 2000
	for _, alias := range []bool{false, true} {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><linearGradient id="g">`)
		b.WriteString(strings.Repeat(`<stop/>`, n))
		b.WriteString(`</linearGradient>`)
		for i := range n {
			if alias {
				fmt.Fprintf(&b, `<linearGradient id="g%d" href="#g"/><rect fill="url(#g%d)" width="1" height="1"/>`, i, i)
			} else {
				b.WriteString(`<rect fill="url(#g)" width="1" height="1"/>`)
			}
		}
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
						t.Fatalf("alias %v: fill %T with %d stops, want a gradient of %d", alias, c.Fill.Paint, len(lg.Stops), n)
					}
					if first == nil {
						first = &lg.Stops[0]
					} else if &lg.Stops[0] != first {
						t.Fatalf("alias %v: a gradient's stops were copied for another shape", alias)
					}
					shapes++
				}
			}
		}
		walk(doc.Root)
		if shapes != n {
			t.Fatalf("alias %v: %d shapes, want %d", alias, shapes, n)
		}
	}
}

// Issue #388: n gradients each linking to the next, each used by a shape,
// resolved n href chains of up to n elements. The chain is bounded at
// maxHrefChain, so the cost is linear.
func TestGradientHrefChainBounded(t *testing.T) {
	src := func(n int) string {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><linearGradient id="g0"><stop/><stop offset="1" stop-color="red"/></linearGradient>`)
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, `<linearGradient id="g%d" href="#g%d"/>`, i, i-1)
		}
		for i := range n {
			fmt.Fprintf(&b, `<rect fill="url(#g%d)" width="1" height="1"/>`, i)
		}
		b.WriteString(`</svg>`)
		return b.String()
	}
	testutil.CheckGrowth(t, 400, 3200, 1.6, func(n int) func() {
		s := src(n)
		return func() {
			if _, err := ParseString(s, nil); err != nil {
				t.Fatal(err)
			}
		}
	})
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

// Asking whether a font is variable read the name of each of its axes for
// every character (#309).
func TestInstanceAsksAxesOnce(t *testing.T) {
	root, err := ParseElement(strings.NewReader(textHead + `<style>` +
		face("v", dataFont(t, variePath, "font/ttf")) + `</style><text font-family="v">a</text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	n := 1000
	c := &conv{opts: &Options{Fonts: NewFontSet(nil, nil)}, st: newStyler(root, &Options{}, &imageBudget{bytes: maxImageBytes}), textChars: &n, img: &imageBudget{bytes: maxImageBytes}}
	d := c.collectText(root.Children[1], c.st.style(root.Children[1], c.st.style(root, nil)))
	c.positions(d)
	c.inherit(d)
	st := c.spanStyle(d, 0)
	if st.raw == nil || len(st.raw.Axes()) == 0 {
		t.Fatal("no variable font")
	}
	if got := testing.AllocsPerRun(20, func() { c.instance(st.raw, st) }); got > 1 {
		t.Errorf("finding a character's instance again allocates %v times", got)
	}
}

// Each element read the font-feature-settings it inherits again, looking
// through its list for each tag, so a 45 KB file took 13 s; the font list
// and variation settings were read per element too (#309).
func TestFontValuesReadOnce(t *testing.T) {
	var tags []string
	for i := range 1000 {
		tags = append(tags, fmt.Sprintf("'a%03d'", i))
	}
	root, err := ParseElement(strings.NewReader(textHead + `<text font-family="` + strings.Repeat("a, ", 1000) + `b" style="font-feature-settings:` +
		strings.Join(tags, ",") + `,'a000' 3;font-variation-settings:'wght' 700"><tspan>a</tspan><tspan style="font-kerning:none">b</tspan><tspan>c</tspan></text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	n := 1000
	c := &conv{opts: &Options{Fonts: NewFontSet(nil, nil)}, st: newStyler(root, &Options{}, &imageBudget{bytes: maxImageBytes}), textChars: &n, budget: &n, img: &imageBudget{bytes: maxImageBytes}}
	d := c.collectText(root.Children[0], c.st.style(root.Children[0], c.st.style(root, nil)))
	c.positions(d)
	c.inherit(d)
	a, k, b := c.spanStyle(d, 1), c.spanStyle(d, 2), c.spanStyle(d, 3)
	if len(a.features) != maxTextFeatures || a.features[0] != (shape.Feature{Tag: "a000", Value: 3}) {
		t.Fatalf("%d features, the first %+v; want %d, the last setting of a tag counting", len(a.features), a.features[0], maxTextFeatures)
	}
	if &a.features[0] != &b.features[0] || a.shapeKey != b.shapeKey {
		t.Error("two elements with the same settings did not share their features")
	}
	// kern=0 comes first, so it is kept past the bound, and tells apart.
	if k.features[0] != (shape.Feature{Tag: "kern"}) || k.shapeKey == a.shapeKey {
		t.Errorf("without kerning: first feature %+v", k.features[0])
	}
	if len(a.shapeKey) > 32 || len(a.reqKey) > 64 {
		t.Errorf("keys of %d and %d bytes", len(a.shapeKey), len(a.reqKey))
	}
	if a.variations != "wght=700;" || len(a.req.Families) != 2 {
		t.Errorf("variations %q, families %q", a.variations, a.req.Families)
	}
	tc := c.textCache()
	if len(tc.features) != 2 || len(tc.families) != 1 || len(tc.variations) != 1 {
		t.Errorf("read %d feature lists, %d font lists, %d variation settings; want 2, 1, 1",
			len(tc.features), len(tc.families), len(tc.variations))
	}
}
