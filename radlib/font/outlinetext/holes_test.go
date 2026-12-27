package outlinetext

import (
	"context"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// bridge joins every counter of rings to the ring around it with a
// zero-width cut, as polygon clippers that emit simple polygons do.
func bridge(rings [][]drawing.Point) [][]drawing.Point {
	d := make([]int, len(rings))
	for k := range rings {
		for j, q := range rings {
			if j != k && inRing(rings[k][0], q) {
				d[k]++
			}
		}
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

// testFaces returns the bundled faces and, when installed, FreeSans,
// FreeSans Bold, FreeSans Bold Oblique, DejaVu Sans, DejaVu Sans Bold and
// Carlito Bold.
func testFaces(t testing.TB, rz *Recognizer) []*face {
	faces := []*face{rz.faces[0], rz.faces[1]}
	for _, p := range []string{"freefont/FreeSans.ttf", "freefont/FreeSansBold.ttf",
		"freefont/FreeSansBoldOblique.ttf", "dejavu/DejaVuSans.ttf",
		"dejavu/DejaVuSans-Bold.ttf", "crosextra/Carlito-Bold.ttf"} {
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
	return faces
}

var testAngles = []float64{0, 90, 180, 270, 10, 30, 45}

// putRings draws rings (in em units) at size em, turned by deg degrees and
// moved by (ox, oy); with grid > 0 every coordinate is then rounded to a
// multiple of grid, as PDF producers round them.
func putRings(rings [][]drawing.Point, em, deg, ox, oy, grid float64) [][]drawing.Point {
	a := deg * math.Pi / 180
	out := make([][]drawing.Point, len(rings))
	for k, rg := range rings {
		q := make([]drawing.Point, len(rg))
		for i, p := range rg {
			v := unrotPt(drawing.Point{X: p.X * em, Y: p.Y * em}, a).Add(drawing.Point{X: ox, Y: oy})
			if grid > 0 {
				v = drawing.Point{X: math.Round(v.X/grid) * grid, Y: math.Round(v.Y/grid) * grid}
			}
			q[i] = v
		}
		out[k] = q
	}
	return out
}

// clusterOf frames rings as one cluster.
func clusterOf(rings [][]drawing.Point) *framed {
	c := &framed{rings: rings, x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	for _, r := range rings {
		for _, p := range r {
			c.x0, c.y0 = math.Min(c.x0, p.X), math.Min(c.y0, p.Y)
			c.x1, c.y1 = math.Max(c.x1, p.X), math.Max(c.y1, p.Y)
		}
	}
	return c
}

// accepts reports whether holesMatch lets c be a template with n holes.
func accepts(c *framed, n int) bool {
	return c.holesMatch(func(m int) bool { return m == n })
}

// accepted lists the hole counts from 0 to 8 that holesMatch accepts.
func accepted(c *framed) []int {
	var ns []int
	for k := 0; k <= 8; k++ {
		if accepts(c, k) {
			ns = append(ns, k)
		}
	}
	return ns
}

// Counters bridged to the outline, or enclosed by pieces that share an
// edge, count as rings of their own do: every glyph of eight faces at
// seven angles, and synthetic shapes.
func TestSeamHoles(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	glyphs := 0
	for _, f := range testFaces(t, rz) {
		for _, g := range f.glyphs {
			if cedilla(g.r) {
				continue // none or one counter, as the hook is drawn
			}
			want := holeCount(g.rings)
			for _, deg := range testAngles {
				rings := putRings(g.rings, 10, deg, 3.3, 7.7, 0)
				glyphs++
				if ns := accepted(clusterOf(rings)); len(ns) != 1 || ns[0] != want {
					t.Errorf("%s %q at %v°: accepts %v holes, want only %d", f.name, g.r, deg, ns, want)
				}
				if c := clusterOf(bridge(rings)); !accepts(c, want) {
					t.Errorf("%s %q at %v° bridged: accepts %v holes, not %d", f.name, g.r, deg, accepted(c), want)
				}
			}
		}
	}
	t.Logf("%d glyphs, separate and bridged", glyphs)
	key := bridge([][]drawing.Point{rect(0, 0, 10, 10), rect(3, 7, 7, 3)}) // counter wound the other way
	if len(key) != 1 || holeCount(key) != 0 {
		t.Fatalf("bridge gave %d rings, %d ring holes", len(key), holeCount(key))
	}
	if !accepts(clusterOf(key), 1) {
		t.Errorf("keyholed square: accepts %v holes", accepted(clusterOf(key)))
	}
	// a square annulus as two U shapes sharing their end edges
	u := [][]drawing.Point{
		{{X: 0, Y: 0}, {X: 5, Y: 0}, {X: 5, Y: 3}, {X: 3, Y: 3}, {X: 3, Y: 7}, {X: 5, Y: 7}, {X: 5, Y: 10}, {X: 0, Y: 10}},
		{{X: 5, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 5, Y: 10}, {X: 5, Y: 7}, {X: 7, Y: 7}, {X: 7, Y: 3}, {X: 5, Y: 3}},
	}
	if !accepts(clusterOf(u), 1) {
		t.Errorf("split square: accepts %v holes", accepted(clusterOf(u)))
	}
	// overlapping pieces share no edge: the count stays the rings' own
	if _, cut := seamHoles([][]drawing.Point{rect(0, 0, 6, 6), rect(3, 3, 10, 10)}); cut {
		t.Error("overlapping squares: edges cancelled")
	}
	// open shapes and touching or abutting pieces add nothing
	c := [][]drawing.Point{{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 4.6}, {X: 7, Y: 4.6}, {X: 7, Y: 3}, {X: 3, Y: 3}, {X: 3, Y: 7}, {X: 7, Y: 7}, {X: 7, Y: 5.4}, {X: 10, Y: 5.4}, {X: 10, Y: 10}, {X: 0, Y: 10}}}
	for name, rs := range map[string][][]drawing.Point{
		"C":        c,
		"corners":  {rect(0, 0, 5, 5), rect(5, 5, 10, 10), rect(0, 5, 4, 10)},
		"abutting": {rect(0, 0, 5, 5), rect(5, 0, 10, 5)},
	} {
		if ns := accepted(clusterOf(rs)); len(ns) != 1 || ns[0] != 0 {
			t.Errorf("%s: accepts %v holes", name, ns)
		}
	}
}

// Notched glyphs (M, N, K, W, ...) and every other glyph keep their
// template when coordinates are rounded: eight faces, seven angles, three
// random offsets against the grid, cap heights of 6 to 18 grid units.
// Rounding can pinch a notch into the shape of a bridged counter, so the
// seam count may offer a second count there, but a glyph whose rings give
// its template's count is never refused its template.
func TestNotchedSmall(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	faces := testFaces(t, rz)
	rnd := rand.New(rand.NewSource(1))
	for _, capH := range []float64{6, 8, 12, 18} {
		clusters, refused, offered := 0, 0, 0
		for _, f := range faces {
			em := capH / f.capH
			for _, g := range f.glyphs {
				want := holeCount(g.rings)
				for _, deg := range testAngles {
					for k := 0; k < 3; k++ {
						rings := putRings(g.rings, em, deg, rnd.Float64(), rnd.Float64(), 1)
						if holeCount(rings) != want {
							continue // rounding closed or merged a counter
						}
						clusters++
						c := clusterOf(rings)
						if !accepts(c, want) {
							refused++
							t.Errorf("cap %v: %s %q at %v°: accepts %v holes, not %d", capH, f.name, g.r, deg, accepted(c), want)
						}
						if len(accepted(c)) > 1 {
							offered++
						}
					}
				}
			}
		}
		t.Logf("cap %v grid units: %d clusters, %d refused their template, %d also offered a seam count", capH, clusters, refused, offered)
	}
}

// Labels whose counters are bridged to the outline read as well as with
// separate counter rings, with the hole check on: every label read right
// with separate counters is read right bridged. (A lone "&" is read with
// neither; bridged, its counters are not rings of their own, so like
// main it may come out as two letters without counters. "&" between
// other letters reads.)
func TestBridgedLabels(t *testing.T) {
	labels := []string{"A", "B", "D", "O", "P", "R", "0", "4", "6", "8", "9",
		"WO-40564", "BRAKE", "P-7A/B", "QA", "%", "&", "R&D", "CR4 & CR5", "CR4", "24V"}
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	angles := []float64{0, 90, 180, 270}
	if testutil.RaceEnabled {
		angles = angles[:2] // #143: 48 s under -race with all four
	}
	reads, right, same := 0, 0, 0
	for _, f := range []*face{rz.faces[0], rz.faces[1]} {
		for _, s := range labels {
			for _, deg := range angles {
				sep := readLabel(t, rz, f, s, 5, deg, 0, 0, false)
				br := readLabel(t, rz, f, s, 5, deg, 0, 0, true)
				reads++
				if sep == br {
					same++
				}
				if sep == s {
					right++
					if br != s {
						t.Errorf("%s %q at %v°: separate reads it, bridged %q", f.name, s, deg, br)
					}
				}
			}
		}
	}
	t.Logf("%d reads: %d right with separate counters, all right bridged too; %d identical", reads, right, same)
}

// readLabel lays s out with face f at size em, turned by deg degrees,
// letters closer by track em, coordinates rounded to grid (if > 0) and
// counters bridged if asked, and reads it.
func readLabel(t testing.TB, rz *Recognizer, f *face, s string, em, deg, track, grid float64, bridged bool) string {
	byRune := map[string]*template{}
	for _, g := range f.glyphs {
		if _, ok := byRune[g.r]; !ok {
			byRune[g.r] = g
		}
	}
	var polys []Poly
	x := 0.0
	for _, r := range s {
		g := byRune[string(r)]
		if g == nil {
			x += f.spaceAdv
			continue
		}
		var rings [][]drawing.Point
		for _, rg := range g.rings {
			q := make([]drawing.Point, len(rg))
			for i, p := range rg {
				q[i] = drawing.Point{X: p.X + x, Y: p.Y}
			}
			rings = append(rings, q)
		}
		rings = putRings(rings, em, deg, 100.37, 50.61, grid)
		if bridged {
			rings = bridge(rings)
		}
		polys = append(polys, Poly{Rings: rings, Key: "k", Tag: len(polys)})
		x += g.adv - track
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

var regressionLabels = []string{
	"M", "N", "W", "V", "K", "X", "MN", "NM", "WV", "VW", "KXM", "HEX", "ZX", "XZ",
	"M1", "M2", "MAIN", "MTR", "XFMR", "NOM", "COM", "GND", "NEUT", "MCC-1", "MVA",
	"KW", "KVA", "kWh", "MW", "WYE", "VFD", "AWG", "NEMA", "WX", "VAV-3", "MAX", "MIN",
	"A", "B", "K", "P", "1", "2", "3", "7", "0", "L1", "L2", "T1", "S3", "CR4", "24V",
	"#14", "5A", "12", "TB6-L1", "F1-2", "SOV12", "MOTOR", "STARTER", "PUMP P-7A/B",
	"50% OPEN", "Qty 4", "Zone 3", "Rev. B", "L1 L2 L3", "480/120V", "GFCI", "typ.",
	"WO-40564", "BRAKE", "QA", "CP-3", "E-101", "SEE DWG", "NOTE", "RELAY", "CR5",
	"HOA", "OL", "FU1", "FU2", "DS-1", "PB1", "PB2", "LS3", "PS4", "TS5", "SS6",
	"mA", "mm", "min", "max", "nom", "kV", "Hz", "60Hz", "120VAC", "24VDC", "3PH",
	"4W", "208Y/120", "N.O.", "N.C.", "COM1", "NO2", "NC3", "AUX", "RUN", "STOP",
	"START", "JOG", "FWD", "REV", "HAND", "AUTO", "OFF", "ON", "TEST", "RESET",
	"ALARM", "WARN", "FAULT", "TRIP", "XMTR", "PT-101", "FT-202", "LT-303", "TT-404",
	"ZSO", "ZSC", "M3", "M4", "MV-5", "XV-6", "NV", "WM", "MXN", "VXW", "KMX",
	"Box 9", "Item 8", "Part 6",
}

// The seam count reads every label the ring count alone reads: labels
// heavy in M, N, W, V, K and X at four angles with coordinates rounded so
// the cap height is 6 to 18 grid units, and on exact coordinates with
// the letters set 0.03 to 0.09 em too close, in six faces. It takes
// about eight minutes; run it with OUTLINETEXT_LABELS=1.
func TestLabelsVsRingCount(t *testing.T) {
	if os.Getenv("OUTLINETEXT_LABELS") == "" {
		t.Skip("set OUTLINETEXT_LABELS=1")
	}
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	faces := testFaces(t, rz)
	var six []*face
	for _, f := range faces {
		if !strings.Contains(f.name, "Oblique") && !strings.Contains(f.name, "Carlito") {
			six = append(six, f)
		}
	}
	defer func() { seamCount = true }()
	type cfg struct {
		name               string
		em, deg, track, gr float64
	}
	var cfgs []cfg
	for _, capH := range []float64{6, 8, 12, 18} {
		for _, deg := range []float64{0, 90, 180, 270} {
			cfgs = append(cfgs, cfg{"cap", capH, deg, 0, 1})
		}
	}
	for _, tr := range []float64{0.03, 0.06, 0.09} {
		for _, deg := range []float64{0, 90} {
			cfgs = append(cfgs, cfg{"track", 5, deg, tr, 0})
		}
	}
	totals := map[string][3]int{}
	for _, f := range six {
		for _, c := range cfgs {
			em := c.em
			if c.name == "cap" {
				em = c.em / f.capH
			}
			key := c.name
			for _, s := range regressionLabels {
				seamCount = false
				old := readLabel(t, rz, f, s, em, c.deg, c.track, c.gr, false)
				seamCount = true
				now := readLabel(t, rz, f, s, em, c.deg, c.track, c.gr, false)
				tt := totals[key]
				if old == s {
					tt[0]++
				}
				if now == s {
					tt[1]++
				}
				if old == s && now != s {
					tt[2]++
					t.Errorf("%s %v/%v°/%v: %s %q read %q, ring count alone reads it", c.name, c.em, c.deg, c.track, f.name, s, now)
				}
				totals[key] = tt
			}
		}
	}
	for k, v := range totals {
		t.Logf("%s: ring count %d exact, seam count %d exact, %d lost", k, v[0], v[1], v[2])
	}
}

// diamondChain is k diamonds touching at their tips, traced as one ring
// (along the tops left to right, back along the bottoms), plus a small
// ring with an edge opposite one of the chain's, so that edges cancel.
func diamondChain(k int, s float64) [][]drawing.Point {
	var top, bot []drawing.Point
	for i := 0; i < k; i++ {
		x := float64(2*i) * s
		top = append(top, drawing.Point{X: x, Y: 0}, drawing.Point{X: x + s, Y: s})
		bot = append(bot, drawing.Point{X: x, Y: 0}, drawing.Point{X: x + s, Y: -s})
	}
	end := drawing.Point{X: float64(2*k) * s, Y: 0}
	ring := append(top, end)
	for i := len(bot) - 1; i > 0; i-- {
		ring = append(ring, bot[i])
	}
	a, b := ring[0], ring[1]
	small := []drawing.Point{b, a, {X: a.X - s, Y: a.Y + s}}
	return [][]drawing.Point{ring, small}
}

// seamHoles is bounded: a ring that touches itself thousands of times
// would retrace into a loop per touch and the inside test is quadratic
// in loops (review of #9: 9 s for 16,000 diamonds, and RecognizeContext
// returned 9.8 s after a 200 ms deadline). It gives up past
// maxSeamEdges edges or maxShapeRings loops and the ring count stands.
func TestSeamHolesBounded(t *testing.T) {
	for _, k := range []int{40, 1000, 4000, 16000} {
		rings := diamondChain(k, 1)
		start := time.Now()
		_, cut := seamHoles(rings)
		if d := time.Since(start); d > testutil.Scale(500*time.Millisecond) {
			t.Errorf("%d diamonds: seamHoles took %v", k, d)
		}
		if k >= 1000 && cut {
			t.Errorf("%d diamonds: seam count not skipped", k)
		}
	}
	// a few diamonds still get the seam count
	if _, cut := seamHoles(diamondChain(8, 1)); !cut {
		t.Error("8 diamonds: no edges cancelled")
	}
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	rings := diamondChain(16000, 5.0/32000)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	rz.RecognizeContext(ctx, []Poly{{Rings: rings, Key: "k"}})
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Errorf("RecognizeContext with a 200 ms deadline took %v", d)
	}
}
