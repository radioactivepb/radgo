package cleanup

import (
	"encoding/binary"
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// fuzzFloats reads the fuzz input as float64 values. Every other value is
// snapped to a small integer grid, so that coincident and collinear
// points, which the functions look for, are common.
func fuzzFloats(b []byte) []float64 {
	var v []float64
	for i := 0; len(b) >= 8 && i < 4096; i++ {
		x := math.Float64frombits(binary.LittleEndian.Uint64(b))
		b = b[8:]
		if i%2 == 1 && !math.IsNaN(x) && !math.IsInf(x, 0) {
			x = math.Round(math.Mod(x, 64))
		}
		v = append(v, x)
	}
	return v
}

func fuzzSeeds(f *testing.F) {
	put := func(xs ...float64) []byte {
		var b []byte
		for _, x := range xs {
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(x))
		}
		return b
	}
	f.Add(put(0, 0, 10, 0, 5, 0, 20, 0), 0.01)
	f.Add(put(0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 0, 0), 0.0)
	f.Add(put(math.NaN(), 1, math.Inf(1), 2, 1e308, -1e308, 5e-324, 0), math.NaN())
	var c []float64
	for i := 0; i <= 16; i++ {
		a := math.Pi / 2 * float64(i) / 16
		c = append(c, 10*math.Cos(a), 10*math.Sin(a))
	}
	f.Add(put(c...), 0.01)
}

func fuzzPoints(b []byte) []drawing.Point {
	v := fuzzFloats(b)
	pts := make([]drawing.Point, 0, len(v)/2)
	for i := 0; i+1 < len(v); i += 2 {
		pts = append(pts, drawing.Point{X: v[i], Y: v[i+1]})
	}
	return pts
}

// fuzzPieces makes lines, arcs and Béziers of three styles from the input.
func fuzzPieces(b []byte) []Piece {
	v := fuzzFloats(b)
	var ps []Piece
	for i := 0; i+6 <= len(v); i += 6 {
		p := Piece{
			Kind:  Kind(i / 6 % 3),
			P0:    drawing.Point{X: v[i], Y: v[i+1]},
			P1:    drawing.Point{X: v[i+2], Y: v[i+3]},
			C1:    drawing.Point{X: v[i+4], Y: v[i+5]},
			Style: drawing.Style{Layer: string(rune('A' + i/6%2))},
		}
		p.C2 = p.C1
		if p.Kind == KindArc {
			p.Center = p.C1
			p.Radius = p.P0.Dist(p.Center)
			p.Sweep = math.Mod(v[i+5], 2*math.Pi)
		}
		ps = append(ps, p)
	}
	return ps
}

func FuzzMergeCollinear(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, tol float64) {
		in := fuzzPieces(b)
		for i := range in {
			in[i].Kind = KindLine
		}
		out := MergeCollinear(in, tol)
		if len(out) > len(in) {
			t.Fatalf("%d lines from %d", len(out), len(in))
		}
		for _, p := range out {
			if p.Kind != KindLine {
				t.Fatalf("kind %d", p.Kind)
			}
		}
	})
}

func FuzzMergeArcs(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, tol float64) {
		in := fuzzPieces(b)
		if out := MergeArcs(in, tol); len(out) > len(in) {
			t.Fatalf("%d pieces from %d", len(out), len(in))
		}
	})
}

func FuzzJoin(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, tol float64) {
		in := fuzzPieces(b)
		n := 0
		for _, ch := range Join(in, tol) {
			n += len(ch.Pieces)
			if len(ch.Pieces) == 0 {
				t.Fatal("empty chain")
			}
			if pc := PurgeCollinear(ch, tol); len(pc.Pieces) > len(ch.Pieces) || pc.Closed != ch.Closed {
				t.Fatal("PurgeCollinear grew the chain or changed Closed")
			}
		}
		if n != len(in) {
			t.Fatalf("%d pieces in chains, want %d", n, len(in))
		}
	})
}

func FuzzArcsFromSegments(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, tol float64) {
		pts := fuzzPoints(b)
		ArcsFromSegments(pts, drawing.Style{}, nil)
		ArcsFromSegments(pts, drawing.Style{}, &ArcOptions{Tolerance: tol, AbsDeviation: tol, MaxTurn: tol, MinSegments: 1, MaxArcSegments: 8})
		FitCircle(pts)
		FitEllipseAxis(pts)
	})
}

func FuzzBezierAndFlatten(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, tol float64) {
		for _, p := range fuzzPieces(b) {
			if got := p.Flatten(tol); len(got) == 0 || len(got) > 256 {
				t.Fatalf("Flatten: %d points", len(got))
			}
			p.Kind = KindBezier
			BezierToArc(p, math.Abs(tol), tol)
			p.Length()
			p.Bulge()
			p.Reverse()
		}
	})
}

func FuzzUnionRings(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte, eps float64) {
		pts := fuzzPoints(b)
		var rings [][]drawing.Point
		for len(pts) >= 4 {
			rings = append(rings, pts[:4])
			pts = pts[4:]
		}
		loops, ok := UnionRings(rings, eps)
		if !ok && loops != nil {
			t.Fatal("loops with ok false")
		}
		for _, l := range loops {
			if len(l) < 3 {
				t.Fatalf("loop of %d points", len(l))
			}
		}
	})
}
