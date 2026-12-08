package outlinetext

import (
	"math"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// bridge joins every counter of rings to the ring around it with a
// zero-width cut, as polygon clippers that emit simple polygons do.
func bridge(rings [][]drawing.Point) [][]drawing.Point {
	depth := func(k int) int {
		n := 0
		for j, q := range rings {
			if j != k && inRing(rings[k][0], q) {
				n++
			}
		}
		return n
	}
	d := make([]int, len(rings))
	for k := range rings {
		d[k] = depth(k)
	}
	out := map[int][]drawing.Point{}
	for k, r := range rings {
		out[k] = append([]drawing.Point(nil), r...)
	}
	for k := range rings {
		if d[k]%2 == 0 {
			continue
		}
		parent := -1
		for j := range rings {
			if j != k && d[j] == d[k]-1 && inRing(rings[k][0], rings[j]) {
				parent = j
			}
		}
		if parent < 0 {
			continue
		}
		o, h := out[parent], out[k]
		bi, bj, best := 0, 0, math.Inf(1)
		for i, p := range o {
			for j, q := range h {
				if dd := math.Hypot(p.X-q.X, p.Y-q.Y); dd < best {
					bi, bj, best = i, j, dd
				}
			}
		}
		var m []drawing.Point
		m = append(m, o[:bi+1]...)
		m = append(m, h[bj:]...)
		m = append(m, h[:bj+1]...)
		m = append(m, o[bi:]...)
		out[parent] = m
		delete(out, k)
	}
	var res [][]drawing.Point
	for k := range rings {
		if r, ok := out[k]; ok {
			res = append(res, r)
		}
	}
	return res
}

func rect(x0, y0, x1, y1 float64) []drawing.Point {
	return []drawing.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
}

func ringsBox(rings [][]drawing.Point) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, r := range rings {
		for _, p := range r {
			x0, y0, x1, y1 = math.Min(x0, p.X), math.Min(y0, p.Y), math.Max(x1, p.X), math.Max(y1, p.Y)
		}
	}
	return
}

// The raster count agrees with the ring count on every bundled glyph,
// and also counts counters that are bridged to the outline or enclosed
// by several touching pieces, which the ring count misses.
func TestRasterHoles(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rz.faces {
		for _, g := range f.glyphs {
			if n := rasterHoles(g.rings, nil, g.minX, g.minY, g.maxX, g.maxY); n != g.holes {
				t.Errorf("%s %q: raster %d holes, rings %d", f.name, g.r, g.holes, n)
			}
			b := bridge(g.rings)
			x0, y0, x1, y1 := ringsBox(b)
			if n := rasterHoles(b, []int{len(b)}, x0, y0, x1, y1); n != g.holes {
				t.Errorf("%s %q bridged: %d holes, want %d", f.name, g.r, n, g.holes)
			}
		}
	}
	// a square annulus as one keyholed ring, and as two touching U shapes
	key := bridge([][]drawing.Point{rect(0, 0, 10, 10), rect(3, 3, 7, 7)})
	if len(key) != 1 || holeCount(key) != 0 {
		t.Fatalf("bridge gave %d rings, %d ring holes", len(key), holeCount(key))
	}
	if n := rasterHoles(key, []int{1}, 0, 0, 10, 10); n != 1 {
		t.Errorf("keyholed square: %d holes", n)
	}
	u := [][]drawing.Point{
		{{X: 0, Y: 0}, {X: 5, Y: 0}, {X: 5, Y: 3}, {X: 3, Y: 3}, {X: 3, Y: 7}, {X: 5, Y: 7}, {X: 5, Y: 10}, {X: 0, Y: 10}},
		{{X: 5, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 5, Y: 10}, {X: 5, Y: 7}, {X: 7, Y: 7}, {X: 7, Y: 3}, {X: 5, Y: 3}},
	}
	if n := rasterHoles(u, []int{1, 1}, 0, 0, 10, 10); n != 1 {
		t.Errorf("split square: %d holes", n)
	}
	// a C with a narrow gap (a twelfth of its height) is open: no hole
	c := [][]drawing.Point{{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 4.6}, {X: 7, Y: 4.6}, {X: 7, Y: 3}, {X: 3, Y: 3}, {X: 3, Y: 7}, {X: 7, Y: 7}, {X: 7, Y: 5.4}, {X: 10, Y: 5.4}, {X: 10, Y: 10}, {X: 0, Y: 10}}}
	if n := rasterHoles(c, []int{1}, 0, 0, 10, 10); n != 0 {
		t.Errorf("C: %d holes", n)
	}
	// two overlapping squares drawn as separate polygons join; drawn as
	// one even-odd polygon their overlap is a hole
	ov := [][]drawing.Point{rect(0, 0, 6, 6), rect(3, 3, 10, 10)}
	if n := rasterHoles(ov, []int{1, 1}, 0, 0, 10, 10); n != 0 {
		t.Errorf("overlapping polygons: %d holes", n)
	}
	if n := rasterHoles(ov, []int{2}, 0, 0, 10, 10); n != 1 {
		t.Errorf("overlapping rings of one polygon: %d holes", n)
	}
}

// Labels whose counters are bridged to the outline read as they do with
// separate counter rings, with the hole check on.
func TestBridgedLabels(t *testing.T) {
	labels := []string{"A", "B", "D", "O", "P", "R", "0", "4", "6", "8", "9",
		"WO-40564", "BRAKE", "P-7A/B", "QA", "%", "&", "CR4", "24V"}
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*face{rz.faces[0], rz.faces[1]} {
		for _, s := range labels {
			for _, a := range []float64{0, math.Pi / 2} {
				read := func(bridged bool) string {
					polys := layout(f, s, 5, a, drawing.Point{X: 100, Y: 50}, "k")
					for k := range polys {
						polys[k].Tag = k
						if bridged {
							polys[k].Rings = bridge(polys[k].Rings)
						}
					}
					runs, err := rz.Recognize(polys)
					if err != nil {
						t.Fatal(err)
					}
					var got []string
					for _, r := range runs {
						got = append(got, r.Text())
					}
					return strings.Join(got, " ")
				}
				if sep, br := read(false), read(true); sep != br {
					t.Errorf("%s %q at %.0f°: separate %q, bridged %q", f.name, s, a*180/math.Pi, sep, br)
				}
			}
		}
	}
}

// Notched glyphs (M, N, W, V, K, ...) gain no false counters from the
// raster at small sizes: every glyph of the bundled faces, and of
// FreeSans, FreeSans Bold and DejaVu Sans when installed, laid out at cap
// heights down to 1.8 (print2cad's MinCapH) with coordinates rounded as
// PDF producers round them, has the cluster hole count (holesMatch) of
// its template. Rounding to 0.1 at the smallest size can only close
// counters, so there the count may fall but never rise.
func TestNotchedSmall(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	faces := []*face{rz.faces[0], rz.faces[1]}
	for _, p := range []string{"freefont/FreeSans.ttf", "freefont/FreeSansBold.ttf", "dejavu/DejaVuSans.ttf"} {
		data, err := os.ReadFile("/usr/share/fonts/truetype/" + p)
		if err != nil {
			t.Log("not installed:", p)
			continue
		}
		f, err := loadFace(p, data, false)
		if err != nil {
			t.Fatal(err)
		}
		faces = append(faces, f)
	}
	notched := "MNWVKXYZkvwxyz/\\<>^7"
	for _, capH := range []float64{1.8, 2.5, 4, 8} {
		for _, q := range []float64{0.01, 0.1} {
			glyphs, rose, fell, notchedRose := 0, 0, 0, 0
			for _, f := range faces {
				em := capH / 0.716
				for _, g := range f.glyphs {
					c := &framed{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
					for _, rg := range g.rings {
						ring := make([]drawing.Point, len(rg))
						for i, p := range rg {
							pt := drawing.Point{X: math.Round(p.X*em/q) * q, Y: math.Round(p.Y*em/q) * q}
							ring[i] = pt
							c.x0, c.y0 = math.Min(c.x0, pt.X), math.Min(c.y0, pt.Y)
							c.x1, c.y1 = math.Max(c.x1, pt.X), math.Max(c.y1, pt.Y)
						}
						c.rings = append(c.rings, ring)
					}
					c.parts = []int{len(c.rings)}
					glyphs++
					n := -1
					for k := 0; k <= 4; k++ {
						if c.holesMatch(func(m int) bool { return m == k }) {
							n = k
						}
					}
					want := holeCount(g.rings)
					switch {
					case n > want:
						rose++
						if strings.Contains(notched, g.r) {
							notchedRose++
						}
						t.Errorf("cap %.1f, rounded to %.2f: %s %q has %d holes, template %d", capH, q, f.name, g.r, n, want)
					case n < want:
						fell++
						if q < 0.1 {
							t.Errorf("cap %.1f, rounded to %.2f: %s %q has %d holes, template %d", capH, q, f.name, g.r, n, want)
						}
					}
				}
			}
			t.Logf("cap %.1f, rounded to %.2f: %d glyphs, %d gained holes (%d notched), %d lost", capH, q, glyphs, rose, notchedRose, fell)
		}
	}
}
