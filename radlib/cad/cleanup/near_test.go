package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Issue #85: pieces of one traced diagonal differ in direction by far
// more than MergeCollinear's 5 µrad buckets, so they never merged.
func TestMergeNearCollinearTraced(t *testing.T) {
	line := func(x0, y0, x1, y1 float64) Piece {
		return Piece{Kind: KindLine, P0: drawing.Point{X: x0, Y: y0}, P1: drawing.Point{X: x1, Y: y1}}
	}
	// A diagonal from (0,0) to (200,80), traced as three pieces whose
	// ends wander by up to 0.4 units across it, with a small gap, an
	// overlap and a T-junction at the second joint; and a line split at
	// a tile edge (gap 1.5, directions 0.6° apart).
	pieces := []Piece{
		line(0, 0.3, 70.1, 27.8),
		line(71.4, 28.6, 130.2, 52.3),
		line(129.6, 51.6, 200, 80.2),
		line(130, 52, 160, 0), // the T's stem
		line(10, 150, 99.2, 150.4),
		line(100.7, 150.5, 190, 151.4),
	}
	o := NearCollinearOptions{Offset: 1, Gap: 2, Angle: 2 * math.Pi / 180}
	if n := len(MergeCollinear(pieces, o.Offset)); n != len(pieces) {
		t.Logf("MergeCollinear merged to %d pieces", n)
	}
	got := MergeNearCollinear(pieces, o)
	if len(got) != 3 {
		t.Fatalf("want 3 lines (diagonal, stem, tile line), got %d: %v", len(got), got)
	}
	var diag, tile, stem int
	for _, p := range got {
		switch {
		case p.Length() > 200:
			diag++
			if e := math.Min(p.P0.Dist(drawing.Point{}), p.P1.Dist(drawing.Point{})); e > 1 {
				t.Errorf("diagonal end %.2f from (0,0)", e)
			}
		case p.Length() > 170:
			tile++
		case p.P0 == pieces[3].P0 && p.P1 == pieces[3].P1:
			stem++
		}
	}
	if diag != 1 || tile != 1 || stem != 1 {
		t.Errorf("got %v", got)
	}
}

// Pieces that each turn a little, like a traced arc cut into lines, are
// joined only while the joined line stays within Offset of every end;
// lines side by side and lines meeting at a corner do not merge.
func TestMergeNearCollinearBounds(t *testing.T) {
	var arc []Piece
	for a := 0.0; a < 90; a += 2 {
		r := 100.0
		p0 := drawing.Point{X: r * math.Cos(a*math.Pi/180), Y: r * math.Sin(a*math.Pi/180)}
		p1 := drawing.Point{X: r * math.Cos((a+2)*math.Pi/180), Y: r * math.Sin((a+2)*math.Pi/180)}
		arc = append(arc, Piece{Kind: KindLine, P0: p0, P1: p1})
	}
	o := NearCollinearOptions{Offset: 0.5, Gap: 2, Angle: 3 * math.Pi / 180}
	got := MergeNearCollinear(arc, o)
	t.Logf("arc of %d pieces became %d", len(arc), len(got))
	if len(got) < 4 || len(got) >= len(arc) {
		t.Errorf("arc of %d pieces became %d", len(arc), len(got))
	}
	for _, p := range got {
		for _, q := range arc {
			for _, e := range []drawing.Point{q.P0, q.P1} {
				// every end that lies within p's extent is within Offset of it
				d := p.P1.Sub(p.P0)
				tt := e.Sub(p.P0).Dot(d) / d.Dot(d)
				if tt > 0 && tt < 1 && math.Abs(d.Cross(e.Sub(p.P0)))/d.Len() > o.Offset+1e-9 {
					t.Fatalf("line %v strays from end %v", p, e)
				}
			}
		}
	}
	side := []Piece{
		{P0: drawing.Point{X: 0, Y: 0}, P1: drawing.Point{X: 100, Y: 0}},
		{P0: drawing.Point{X: 0, Y: 3}, P1: drawing.Point{X: 100, Y: 3}},
		{P0: drawing.Point{X: 100, Y: 0}, P1: drawing.Point{X: 100, Y: 50}},
		{P0: drawing.Point{X: 105, Y: 0}, P1: drawing.Point{X: 150, Y: 0}}, // gap 5 > Gap
	}
	if got := MergeNearCollinear(side, NearCollinearOptions{Offset: 1, Gap: 2}); len(got) != 4 {
		t.Errorf("side by side: %v", got)
	}
	// styles do not mix; non-finite pieces pass through
	st := []Piece{
		{P0: drawing.Point{X: 0, Y: 0}, P1: drawing.Point{X: 10, Y: 0}},
		{P0: drawing.Point{X: 10, Y: 0}, P1: drawing.Point{X: 20, Y: 0}, Style: drawing.Style{Layer: "B"}},
		{P0: drawing.Point{X: math.NaN(), Y: 0}, P1: drawing.Point{X: 20, Y: 0}},
	}
	if got := MergeNearCollinear(st, NearCollinearOptions{Offset: 1, Gap: 2}); len(got) != 3 {
		t.Errorf("styles: %v", got)
	}
}

// Work is bounded: many parallel lines (hatching) do not make it
// quadratic.
func TestMergeNearCollinearHatching(t *testing.T) {
	var ps []Piece
	for i := 0; i < 20000; i++ {
		y := float64(i) * 0.7
		ps = append(ps, Piece{P0: drawing.Point{X: 0, Y: y}, P1: drawing.Point{X: 50, Y: y}},
			Piece{P0: drawing.Point{X: 50.5, Y: y}, P1: drawing.Point{X: 100, Y: y + 0.01}})
	}
	got := MergeNearCollinear(ps, NearCollinearOptions{Offset: 0.2, Gap: 1})
	if len(got) != 20000 {
		t.Errorf("%d lines, want 20000", len(got))
	}
}
