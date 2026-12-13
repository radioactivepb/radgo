package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// circlePieces traces a circle of radius r about the origin as n lines,
// starting at angle a0 (radians).
func circlePieces(n int, r, a0 float64) []Piece {
	at := func(k int) drawing.Point {
		a := a0 + 2*math.Pi*float64(k)/float64(n)
		return drawing.Point{X: r * math.Cos(a), Y: r * math.Sin(a)}
	}
	ps := make([]Piece, n)
	for k := range ps {
		ps[k] = Piece{Kind: KindLine, P0: at(k), P1: at(k + 1)}
	}
	return ps
}

// Issue #90: a circle traced as 200 lines is one chained cluster that
// turns through a full circle. Ordering it along the first piece's
// direction mixed opposite sides and gave 98 lines; about 13 straight
// stretches fit Offset 1.5. Runs now follow their own fit line through
// neighbouring pieces, whatever order the pieces come in.
func TestMergeNearCollinearCircle(t *testing.T) {
	const r, off = 100.0, 1.5
	o := NearCollinearOptions{Offset: off, Gap: 3}
	circle := circlePieces(200, r, 0.1)
	shuffled := make([]Piece, len(circle))
	for i := range circle {
		shuffled[i] = circle[(i*73)%len(circle)] // 73 is prime to 200
	}
	for name, in := range map[string][]Piece{"in order": circle, "shuffled": shuffled} {
		got := MergeNearCollinear(in, o)
		t.Logf("%s: %d lines", name, len(got))
		if len(got) > 15 {
			t.Errorf("%s: circle of 200 lines became %d, want close to 13", name, len(got))
		}
		for _, p := range got {
			// Every point of a merged line lies within Offset of the
			// polygon, which is within 0.02 of the circle.
			for k := 0; k <= 20; k++ {
				q := p.P0.Add(p.P1.Sub(p.P0).Scale(float64(k) / 20))
				if d := math.Abs(q.Len() - r); d > off+0.02 {
					t.Fatalf("%s: line %v strays %.3f from the circle", name, p, d)
				}
			}
		}
	}
}

// Issue #90: in a grid cell over its 64-entry cap, later pieces only saw
// the cell's first 64 entries, all of them earlier, and so never paired:
// 10,000 copies of one line came out as nearly 10,000 lines. Each piece
// now looks at the 64 entries after it, so crowded cells still chain and
// the copies merge into runs of up to 256.
func TestMergeNearCollinearCrowdedCell(t *testing.T) {
	ps := make([]Piece, 10000)
	for i := range ps {
		ps[i] = Piece{Kind: KindLine, P0: drawing.Point{X: 0, Y: 0}, P1: drawing.Point{X: 10, Y: 0}}
	}
	got := MergeNearCollinear(ps, NearCollinearOptions{Offset: 0.5, Gap: 1})
	if want := (len(ps) + nearRunCap - 1) / nearRunCap; len(got) > 2*want {
		t.Errorf("%d copies of one line became %d lines, want about %d", len(ps), len(got), want)
	}
}
