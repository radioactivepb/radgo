package geom

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// distToRings returns the distance from p to the nearest edge of rings
// (closed) or, with open set, of the polylines.
func distToRings(p Point, rings []Ring, open bool) float64 {
	d := math.Inf(1)
	for _, r := range rings {
		n := len(r)
		if n == 1 {
			d = math.Min(d, scaledDist(r[0], r[0], p))
		}
		for i := 0; i+1 < n || (!open && i < n && n > 1); i++ {
			d = math.Min(d, scaledDist(r[i], r[(i+1)%n], p))
		}
	}
	return d
}

// randomValid returns a valid MultiPolygon made by cleaning random rings.
func randomValid(t testing.TB, rng *rand.Rand, size int) MultiPolygon {
	for {
		mp, err := Clean(randomRingSet(rng, size, rng.IntN(3) == 0), &BoolOptions{Grid: 1.0 / 8})
		if err != nil {
			t.Fatal(err)
		}
		if len(mp) > 0 {
			return mp
		}
	}
}

func offsetTol(delta float64) float64 { return math.Abs(delta) / 1000 }

func TestOffsetPolygonsRound(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 32))
	n := 300 * geomStress
	if testing.Short() {
		n = 50
	}
	for i := range n {
		mp := randomValid(t, rng, 4+rng.IntN(12))
		delta := (rng.Float64()*2 - 0.7) * 3
		const g = 1.0 / 1024
		opt := &OffsetOptions{Join: JoinRound, BoolOptions: BoolOptions{Grid: g}}
		out, err := OffsetPolygons(mp, delta, opt)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		band := offsetTol(delta) + 4*g + 1e-9
		rings := mp.Rings()
		box := mp.Bounds().Inset(-math.Abs(delta) - 1)
		name := fmt.Sprintf("case %d: offset %v by %v", i, mp, delta)
		checkResult(t, name, out, g, 2*g, box, rng, nil, func(p Point) (bool, bool) {
			loc := mp.Locate(p)
			dist := distToRings(p, rings, false)
			if loc == Boundary || math.Abs(dist-math.Abs(delta)) <= band {
				return false, false
			}
			if delta >= 0 {
				return loc == Inside || dist <= delta, true
			}
			return loc == Inside && dist >= -delta, true
		})
	}
}

// TestOffsetJoins checks that the joins nest as they should: for a grow,
// bevel ⊂ round ⊂ miter and round ⊂ square, miter within MiterLimit·delta
// and square within √2·delta of the input; for a shrink the other way
// round.
func TestOffsetJoins(t *testing.T) {
	rng := rand.New(rand.NewPCG(33, 34))
	n := 100 * geomStress
	if testing.Short() {
		n = 20
	}
	for i := range n {
		mp := randomValid(t, rng, 4+rng.IntN(12))
		delta := (rng.Float64()*2 - 0.7) * 3
		const g = 1.0 / 1024
		res := map[JoinStyle]MultiPolygon{}
		for j := JoinMiter; j <= JoinSquare; j++ {
			out, err := OffsetPolygons(mp, delta, &OffsetOptions{Join: j, MiterLimit: 3, BoolOptions: BoolOptions{Grid: g}})
			if err != nil {
				t.Fatal(err)
			}
			if err := out.Validate(nil); err != nil {
				t.Fatalf("join %v: %v", j, err)
			}
			res[j] = out
		}
		box := mp.Bounds().Inset(-math.Abs(delta)*3 - 1)
		rings := mp.Rings()
		for range 300 {
			p := Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy())
			in := map[JoinStyle]bool{}
			skip := false
			for j, out := range res {
				if distToRings(p, out.Rings(), false) < 4*g+offsetTol(delta) {
					skip = true
				}
				in[j] = out.Locate(p) == Inside
			}
			if skip {
				continue
			}
			sub := func(a, b JoinStyle) {
				if in[a] && !in[b] {
					t.Fatalf("case %d: delta %v: %v at %v but not %v\ninput %v", i, delta, a, p, b, mp)
				}
			}
			if delta > 0 {
				sub(JoinBevel, JoinRound)
				sub(JoinRound, JoinMiter)
				sub(JoinRound, JoinSquare)
				dist := distToRings(p, rings, false)
				if mp.Locate(p) != Inside && ((in[JoinMiter] && dist > 3*delta) || (in[JoinSquare] && dist > math.Sqrt2*delta)) {
					t.Fatalf("case %d: %v too far out (%v)", i, p, dist)
				}
			} else {
				sub(JoinRound, JoinBevel)
				sub(JoinMiter, JoinRound)
				sub(JoinSquare, JoinRound)
			}
		}
	}
}

func TestOffsetPolylines(t *testing.T) {
	rng := rand.New(rand.NewPCG(35, 36))
	n := 100 * geomStress
	if testing.Short() {
		n = 20
	}
	for i := range n {
		var lines []Polyline
		for range 1 + rng.IntN(3) {
			l := make(Polyline, 1+rng.IntN(6))
			for k := range l {
				l[k] = Pt(float64(rng.IntN(12)), float64(rng.IntN(12)))
			}
			lines = append(lines, l)
		}
		delta := 0.1 + rng.Float64()*3
		rings := make([]Ring, len(lines))
		for k, l := range lines {
			rings[k] = Ring(l)
		}
		const g = 1.0 / 1024
		band := offsetTol(delta) + 4*g + 1e-9
		box := Rect{Pt(-delta-1, -delta-1), Pt(13+delta, 13+delta)}
		res := map[EndStyle]MultiPolygon{}
		for e := EndButt; e <= EndJoined; e++ {
			out, err := OffsetPolylines(lines, delta, e, &OffsetOptions{Join: JoinRound, BoolOptions: BoolOptions{Grid: g}})
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			res[e] = out
			if e != EndRound && e != EndJoined {
				if err := out.Validate(nil); err != nil {
					t.Fatalf("case %d %v: %v", i, e, err)
				}
				continue
			}
			open := e == EndRound
			name := fmt.Sprintf("case %d: %v %v by %v", i, e, lines, delta)
			checkResult(t, name, out, g, 2*g, box, rng, nil, func(p Point) (bool, bool) {
				dist := distToRings(p, rings, open)
				if math.Abs(dist-delta) <= band {
					return false, false
				}
				return dist <= delta, true
			})
		}
		// Butt ⊂ round ⊂ square.
		for range 60 {
			p := Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy())
			if distToRings(p, res[EndButt].Rings(), false) < band || distToRings(p, res[EndRound].Rings(), false) < band ||
				distToRings(p, res[EndSquare].Rings(), false) < band {
				continue
			}
			b, r, s := res[EndButt].Locate(p) == Inside, res[EndRound].Locate(p) == Inside, res[EndSquare].Locate(p) == Inside
			if (b && !r) || (r && !s) {
				t.Fatalf("case %d: at %v butt %v round %v square %v\nlines %v delta %v", i, p, b, r, s, lines, delta)
			}
		}
	}
}

func TestOffsetErrors(t *testing.T) {
	mp := MultiPolygon{{Outer: sq(0, 0, 1, 1)}}
	if _, err := OffsetPolygons(mp, math.NaN(), nil); !errors.Is(err, ErrNonFinite) {
		t.Errorf("NaN delta: %v", err)
	}
	if _, err := OffsetPolygons(mp, 1, &OffsetOptions{Join: 9}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad join: %v", err)
	}
	if _, err := OffsetPolygons(mp, 1, &OffsetOptions{MiterLimit: -1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad miter limit: %v", err)
	}
	if _, err := OffsetPolygons(mp, 1, &OffsetOptions{Tolerance: math.Inf(1)}); !errors.Is(err, ErrNonFinite) {
		t.Errorf("bad tolerance: %v", err)
	}
	var ie *InputError
	if _, err := OffsetPolygons(MultiPolygon{{Outer: sq(0, 0, 1, 1), Holes: []Ring{{{0.5, math.NaN()}}}}}, 1, nil); !errors.As(err, &ie) || ie.Ring != 1 || !errors.Is(err, ErrNonFinite) {
		t.Errorf("NaN vertex: %v", err)
	}
	if _, err := OffsetPolylines([]Polyline{{{0, 0}, {1, 0}}}, -1, EndRound, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative width: %v", err)
	}
	if _, err := OffsetPolylines([]Polyline{{{0, 0}, {1, 0}}}, 1, 9, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad end: %v", err)
	}
	if _, err := OffsetPolygons(mp, 1, &OffsetOptions{Join: JoinRound, Tolerance: 1e-12, BoolOptions: BoolOptions{Limits: Limits{MaxVertices: 100}}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("vertex limit: %v", err)
	}
	// Single points count against the vertex limit as they are made.
	dots := make([]Polyline, 1000)
	for i := range dots {
		dots[i] = Polyline{{float64(i), 0}}
	}
	if _, err := OffsetPolylines(dots, 1, EndRound, &OffsetOptions{BoolOptions: BoolOptions{Limits: Limits{MaxVertices: 5000}}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("vertex limit on points: %v", err)
	}
	// A line that turns straight back gets a square cut at the turn,
	// whatever the miter limit.
	for _, ml := range []float64{2, 1e9, 1e200} {
		got, err := OffsetPolylines([]Polyline{{{0, 0}, {10, 0}, {0, 0}}}, 1, EndButt, &OffsetOptions{Join: JoinMiter, MiterLimit: ml})
		if err != nil || got.Locate(Pt(10.5, 0)) != Inside || got.Locate(Pt(11.5, 0)) != Outside {
			t.Errorf("reversal with miter limit %v: %v, %v", ml, got, err)
		}
	}
	// A large miter limit does not coarsen round joins.
	far := MultiPolygon{{Outer: sq(100, 100, 102, 102)}}
	got, err := OffsetPolygons(far, 1, &OffsetOptions{Join: JoinRound, MiterLimit: 1e15})
	if want := 4 + 8 + math.Pi; err != nil || math.Abs(got.Area()-want) > 0.01 {
		t.Errorf("round join with miter limit 1e15: area %v, want %v, %v", got.Area(), want, err)
	}
	// Known answers.
	got, err = OffsetPolygons(mp, 1, &OffsetOptions{Join: JoinMiter})
	if err != nil || got.Area() != 9 {
		t.Errorf("unit square grown by 1 with miters: %v (area %v), %v", got, got.Area(), err)
	}
	got, _ = OffsetPolygons(mp, -0.6, nil)
	if len(got) != 0 {
		t.Errorf("shrunk away: %v", got)
	}
	got, _ = OffsetPolygons(mp, 0, nil)
	if !mpEqual(got, mp) {
		t.Errorf("delta 0: %v", got)
	}
	got, _ = OffsetPolylines([]Polyline{{{0, 0}, {4, 0}}}, 1, EndButt, nil)
	if got.Area() != 8 {
		t.Errorf("butt line: %v", got)
	}
	got, _ = OffsetPolylines([]Polyline{{{0, 0}, {4, 0}}}, 1, EndSquare, nil)
	if got.Area() != 12 {
		t.Errorf("square line: %v", got)
	}
	got, _ = OffsetPolylines([]Polyline{{{1, 1}}}, 1, EndRound, nil)
	if a := got.Area(); a > math.Pi || a < math.Pi*0.99 {
		t.Errorf("dot: area %v", a)
	}
	got, _ = OffsetPolylines([]Polyline{{{1, 1}}}, 1, EndButt, nil)
	if len(got) != 0 {
		t.Errorf("butt dot: %v", got)
	}
	got, _ = OffsetPolylines([]Polyline{{{0, 0}, {4, 0}, {4, 4}, {0, 4}}}, 1, EndJoined, &OffsetOptions{Join: JoinMiter})
	if len(got) != 1 || len(got[0].Holes) != 1 || got.Area() != 36-4 {
		t.Errorf("joined square: %v", got)
	}
	for j := JoinMiter; j <= JoinSquare+1; j++ {
		_ = j.String()
	}
	for e := EndButt; e <= EndJoined+1; e++ {
		_ = e.String()
	}
}

func TestClipper2Offset(t *testing.T) {
	rng := rand.New(rand.NewPCG(37, 38))
	joins := map[string]JoinStyle{"miter": JoinMiter, "round": JoinRound, "bevel": JoinBevel, "square": JoinSquare}
	ends := map[string]EndStyle{"butt": EndButt, "square": EndSquare, "round": EndRound, "joined": EndJoined}
	for _, raw := range loadClipper2(t, "offset.json") {
		var c struct {
			Name, Join, End   string
			Delta, Miter, Arc float64
			Input, Result     [][]float64
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		opt := &OffsetOptions{Join: joins[c.Join], MiterLimit: c.Miter, Tolerance: c.Arc, BoolOptions: BoolOptions{Grid: 1}}
		in := c2Rings(c.Input)
		var out MultiPolygon
		var err error
		if c.End == "polygon" {
			p := Polygon{Outer: in[0], Holes: in[1:]}
			out, err = OffsetPolygons(MultiPolygon{p}, c.Delta, opt)
		} else {
			lines := make([]Polyline, len(in))
			for i, r := range in {
				lines[i] = Polyline(r)
			}
			out, err = OffsetPolylines(lines, c.Delta, ends[c.End], opt)
		}
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		compareClipper2(t, c.Name, out, c2Rings(c.Result), [][]Ring{in}, rng, 1)
	}
}

func FuzzOffset(f *testing.F) {
	f.Add(byte(0x01), int8(10), []byte{0, 0, 8, 0, 8, 8, 0, 8})
	f.Add(byte(0x11), int8(-10), []byte{0, 0, 8, 0, 8, 8, 4, 2, 0, 8})
	f.Add(byte(0x82), int8(5), []byte{0, 0, 8, 8, 0xff, 8, 0, 0, 8})
	f.Fuzz(func(t *testing.T, mode byte, d int8, data []byte) {
		var rings []Ring
		var cur []byte
		for _, b := range append(data, 0xff) {
			if b == 0xff {
				if r := Ring(geomFuzzPoints(cur)); len(r) > 0 && len(rings) < 4 {
					rings = append(rings, r)
				}
				cur = nil
				continue
			}
			cur = append(cur, b)
		}
		delta := float64(d) / 8
		opt := &OffsetOptions{Join: JoinStyle(mode & 3), BoolOptions: BoolOptions{Limits: Limits{MaxWork: 1 << 18, MaxVertices: 1 << 14}}}
		var out MultiPolygon
		var err error
		lines := mode&0x80 != 0
		if lines {
			pl := make([]Polyline, len(rings))
			for i, r := range rings {
				pl[i] = Polyline(r)
			}
			delta = math.Abs(delta)
			out, err = OffsetPolylines(pl, delta, EndStyle(mode>>4&3), opt)
		} else {
			mp, cerr := Clean(RingSet{Rings: rings}, &BoolOptions{Limits: opt.Limits})
			if cerr != nil {
				return
			}
			rings = mp.Rings()
			out, err = OffsetPolygons(mp, delta, opt)
		}
		if err != nil {
			if !errors.Is(err, ErrNonFinite) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrRange) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if err := out.Validate(nil); err != nil {
			t.Fatalf("invalid output: %v", err)
		}
		if len(rings) == 0 {
			return
		}
		// Samples against distance bounds. A round join (and a round
		// end) gives exactly the points within |delta|. A miter (limit
		// 2) or square join (and a square end) covers at least those
		// and reaches at most 2|delta|. A bevel join (and a butt end)
		// covers at most those. A shrink is the grow of the complement.
		// The grid is at most the one for the input grown by 3|delta|.
		end := EndStyle(mode >> 4 & 3)
		superRound := opt.Join != JoinBevel && (!lines || end != EndButt)
		subRound := (opt.Join == JoinRound || opt.Join == JoinBevel) &&
			(!lines || end != EndSquare)
		for _, r := range rings {
			// A closed polyline of one point gives a square unless the
			// join is round.
			if lines && end == EndJoined && opt.Join != JoinRound && len(dedupeOpen(r, true)) == 1 {
				subRound = false
			}
		}
		m := 0.0
		box := EmptyRect
		for _, r := range rings {
			box = box.Union(r.Bounds())
			for _, p := range r {
				m = max(m, math.Abs(p.X), math.Abs(p.Y))
			}
		}
		g, gerr := chooseGrid("test", m+3*math.Abs(delta), 0)
		if gerr != nil || box.Dx() > 1e6 || box.Dy() > 1e6 {
			return
		}
		ad := math.Abs(delta)
		band := offsetTol(delta) + 4*g + 1e-9*(1+m)
		box = box.Inset(-2*ad - 1)
		rng := rand.New(rand.NewPCG(uint64(len(data)), uint64(mode)))
		for range 20 {
			p := Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy())
			if distToRings(p, out.Rings(), false) <= 2*g {
				continue
			}
			dist := distToRings(p, rings, lines && end != EndJoined)
			in := Outside
			if !lines {
				if in = LocateRings(p, rings, NonZero); in == Boundary {
					continue
				}
			}
			var want, sure bool
			if delta >= 0 {
				switch {
				case in == Inside, dist < ad-band && superRound:
					want, sure = true, true
				case dist > 2*ad+band, dist > ad+band && subRound:
					want, sure = false, true
				}
			} else {
				switch {
				case in != Inside, dist < ad-band && superRound:
					want, sure = false, true
				case dist > 2*ad+band, dist > ad+band && subRound:
					want, sure = true, true
				}
			}
			if !sure {
				continue
			}
			if got := out.Locate(p) == Inside; got != want {
				t.Fatalf("at %v: inside=%v, want %v (dist %v, mode %#x, delta %v, rings %v)", p, got, want, dist, mode, delta, rings)
			}
		}
	})
}

// A round join keeps the tolerance asked for, or the call fails.
func TestOffsetSmallTolerance(t *testing.T) {
	sq := MultiPolygon{{Outer: Ring{{0, 0}, {1, 0}, {1, 1}, {0, 1}}}}
	const tol = 1e-9
	mp, err := OffsetPolygons(sq, 10, &OffsetOptions{Join: JoinRound, Tolerance: tol})
	if err != nil || len(mp) != 1 {
		t.Fatal(len(mp), err)
	}
	r := mp[0].Outer
	for i, p := range r {
		m := p.Lerp(r[(i+1)%len(r)], 0.5)
		d := math.Hypot(max(-m.X, m.X-1, 0), max(-m.Y, m.Y-1, 0))
		if math.Abs(d-10) > tol+1e-13 {
			t.Fatalf("edge %d is %g from the exact offset", i, d-10)
		}
	}
	for _, o := range []OffsetOptions{{Tolerance: 1e-12}, {Tolerance: 1e-300}, {Tolerance: 1e-300, BoolOptions: BoolOptions{Grid: 1e-300}}} {
		o.Join = JoinRound
		if _, err := OffsetPolygons(sq, 10, &o); !errors.Is(err, ErrTooLarge) {
			t.Errorf("tolerance %g, grid %g: %v, want ErrTooLarge", o.Tolerance, o.Grid, err)
		}
	}
}
