package outlinetext

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Issue #86: NaN geometry reached the raster code and was converted to a
// pixel index, panicking with a slice-bounds error in fillEdges (called
// from placeAbove). Converting a NaN, infinite or out-of-range float to
// int is implementation-defined in Go, so every pixel index the raster
// code computes must be clamped in float first.

var hostileFloats = []float64{
	math.NaN(), math.Inf(1), math.Inf(-1), 1e300, -1e300,
	math.MaxFloat64, -math.MaxFloat64, 5e-324, 0, -1,
}

// A shape reaching far outside the window covers the window up to its
// edge; before #86, the far edge's column index overflowed int on amd64
// and the span was dropped.
func TestFillHugeSpan(t *testing.T) {
	for _, far := range []float64{1e19, 1e300, math.MaxFloat64, math.Inf(1)} {
		b := newBitmap(0, 0, 10, 10, 1) // 11x11 pixels
		b.fill([][]drawing.Point{rect(2, 2, far, 5)}, false)
		// rows 2..4 (centres 2.5..4.5), columns 2..10
		if got, want := b.count(), 3*9; got != want {
			t.Errorf("right edge at %g: %d pixels set, want %d", far, got, want)
		}
		b = newBitmap(0, 0, 10, 10, 1)
		b.fill([][]drawing.Point{rect(-far, 2, 5, 5)}, false)
		if got, want := b.count(), 3*5; got != want {
			t.Errorf("left edge at %g: %d pixels set, want %d", -far, got, want)
		}
	}
}

// windEdges must agree with fillEdges on any edges, the documented
// invariant scoreAt relies on, including edges far outside the window
// and edges whose crossings overflow to NaN.
func TestWindMatchesFillHostile(t *testing.T) {
	shapes := [][][]drawing.Point{
		{rect(2, 2, 1e300, 5)},
		{rect(-1e300, 2, 5, 5)},
		{rect(2, -1e308, 1e308, 1e308)},
		{{{X: -1e308, Y: -1e308}, {X: 1e308, Y: 1e308}, {X: 1e308, Y: -1e308}}},
		{{{X: 3, Y: 1}, {X: math.Inf(1), Y: 6}, {X: 3, Y: 9}}},
		{{{X: 3, Y: 1}, {X: math.NaN(), Y: 6}, {X: 3, Y: 9}}},
	}
	for k, rings := range shapes {
		checkWindFill(t, k, newBitmap(0, 0, 10, 10, 1), rings)
	}
}

func checkWindFill(t *testing.T, k int, b *bitmap, rings [][]drawing.Point) {
	t.Helper()
	var edges []edge
	for _, r := range rings {
		for i := range r {
			edges = appendEdge(edges, r[i], r[(i+1)%len(r)])
		}
	}
	box := b.fillEdges(edges, nil, false)
	w := b.windEdges(edges, new([]hit))
	for j := 0; j < b.h; j++ {
		for i := 0; i < b.w; i++ {
			inBox := !w.box.empty() && i >= w.box.i0 && i <= w.box.i1 && j >= w.box.j0 && j <= w.box.j1
			wound := inBox && w.wind[(j-w.box.j0)*(w.box.i1-w.box.i0+1)+i-w.box.i0] != 0
			if set := b.has(i, j); set != wound {
				t.Fatalf("shape %d: pixel (%d,%d) filled %v, winding nonzero %v", k, i, j, set, wound)
			}
			if ink := inBox && w.ink[(j-w.box.j0)*words(b.w)+i/64]>>(i%64)&1 != 0; ink != wound {
				t.Fatalf("shape %d: pixel (%d,%d) ink %v, winding nonzero %v", k, i, j, ink, wound)
			}
			if b.has(i, j) && (i < box.i0 || i > box.i1 || j < box.j0 || j > box.j1) {
				t.Fatalf("shape %d: pixel (%d,%d) set outside the returned box %+v", k, i, j, box)
			}
		}
	}
}

// Windows with non-finite or degenerate geometry rasterise without
// panicking.
func TestRasterHostileWindow(t *testing.T) {
	rings := [][]drawing.Point{rect(1, 1, 4, 4)}
	for _, v := range hostileFloats {
		for _, b := range []*bitmap{
			newBitmap(v, 0, 10, 10, 1),
			newBitmap(0, v, 10, 10, 1),
			newBitmap(0, 0, v, v, 1),
			newBitmap(0, 0, 10, 10, v),
			newBitmap(-1, -1, 10, 10, v),
		} {
			b.fill(rings, false)
			b.fill(rings, true)
			b.windEdges([]edge{{1, 1, 4, 4, 1}, {v, 1, v, 4, -1}}, new([]hit))
		}
		if f := fillOf(rings, 0, 0, v, v, true); !(f >= 0 && f <= 1) {
			t.Errorf("fillOf box 0..%g = %v", v, f)
		}
	}
	if f := fillOf([][]drawing.Point{rect(0, 0, 5e-324, 5e-324)}, 0, 0, 5e-324, 5e-324, true); !(f >= 0 && f <= 1) {
		t.Errorf("fillOf subnormal box = %v", f)
	}
}

// The path in the #86 report: placeAbove with NaN (or infinite) size,
// pen position and baseline.
func TestPlaceNonFinite(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	c := clusterOf([][]drawing.Point{rect(0, 0, 3, 5)})
	tp := rz.faces[0].glyphs[0]
	for _, v := range hostileFloats {
		for _, args := range [][3]float64{{v, 0, 0}, {5, v, 0}, {5, 0, v}, {v, v, v}} {
			if s := place(c, tp, args[0], args[1], args[2]); !(s >= 0 && s <= 1) {
				t.Errorf("place(em %g, x %g, base %g) = %v", args[0], args[1], args[2], s)
			}
		}
	}
	// a cluster whose own bounds overflow
	for _, rg := range [][]drawing.Point{
		rect(-math.MaxFloat64, -math.MaxFloat64, math.MaxFloat64, math.MaxFloat64),
		rect(0, 0, 1e300, 1e300),
	} {
		place(clusterOf([][]drawing.Point{rg}), tp, 5, 0, 0)
	}
}

// Text beside geometry that overflows once combined (a glyph of a Type 3
// font with an absurd matrix, as in the #86 report) still reads.
func TestRecognizeOverflowingGeometry(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	base := outline(t, "K1", 5, 0, drawing.Point{})
	big := math.MaxFloat64
	polys := append([]Poly(nil), base...)
	polys = append(polys,
		// height overflows to +Inf; such a blob used to join K1's line
		// (no gap is wider than 0.9 times infinity) and hide it
		Poly{Rings: [][]drawing.Point{rect(20, -big, 23, big)}, Key: "k", Tag: 10},
		Poly{Rings: [][]drawing.Point{rect(-big, 20, big, 23)}, Key: "k", Tag: 11},
		Poly{Rings: [][]drawing.Point{{{X: 30, Y: 0}, {X: math.NaN(), Y: 3}, {X: 33, Y: 5}}}, Key: "k", Tag: 12},
	)
	polys = append(polys, scaled(base[:1], -1e200)...)
	polys = append(polys, scaled(base[:1], -1e300)...)
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range runs {
		if r.Text() == "K1" {
			found = true
		}
	}
	if !found {
		var got []string
		for _, r := range runs {
			got = append(got, r.Text())
		}
		t.Errorf("K1 not read beside overflowing geometry; runs %q", got)
	}
}

// FuzzRaster feeds arbitrary window geometry and polygon coordinates,
// NaN and infinities included, to the rasteriser. It must not panic and
// windEdges must agree with fillEdges.
func FuzzRaster(f *testing.F) {
	nan, inf := math.NaN(), math.Inf(1)
	f.Add(0.0, 0.0, 1.0, 2.0, 2.0, 1e300, 5.0, 3.0, 8.0)
	f.Add(nan, 0.0, 1.0, 2.0, 2.0, 5.0, 5.0, 3.0, 8.0)
	f.Add(0.0, 0.0, nan, 2.0, 2.0, 5.0, 5.0, 3.0, 8.0)
	f.Add(0.0, 0.0, 0.0, 2.0, 2.0, 5.0, 5.0, 3.0, 8.0)
	f.Add(0.0, 0.0, 1.0, -inf, 2.0, inf, 5.0, nan, 8.0)
	f.Add(-1e308, -1e308, 1e-300, 1e308, -1e308, -1e308, 1e308, 1e308, 1e308)
	f.Fuzz(func(t *testing.T, x0, y0, px, ax, ay, bx, by, cx, cy float64) {
		b := newBitmap(x0, y0, x0+40*px, y0+40*px, px)
		rings := [][]drawing.Point{{{X: ax, Y: ay}, {X: bx, Y: by}, {X: cx, Y: cy}}, rect(ax, ay, bx, by)}
		checkWindFill(t, 0, b, rings)
		b.fill(rings, true)
		fillOf(rings, ax, ay, bx, by, true)
		fillOf(rings, x0, y0, x0+px, y0+px, false)
	})
}
