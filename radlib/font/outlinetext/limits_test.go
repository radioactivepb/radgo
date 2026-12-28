package outlinetext

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Thousands of small overlapping polygons that together are the size of a
// few letters join into big clusters, which are rasterised piece by piece.
func TestManyPiecesBounded(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	var polys []Poly
	for i := range 10000 {
		a := float64(i) * 2.399963
		x := 100 + 3*math.Cos(a)*float64(i%17)/17
		y := 100 + 4*math.Sin(a)*float64(i%13)/13
		polys = append(polys, Poly{Key: "k", Tag: i, Rings: [][]drawing.Point{
			{{X: x, Y: y}, {X: x + 0.5, Y: y}, {X: x + 0.5, Y: y + 0.5}, {X: x, Y: y + 0.5}}}})
	}
	start := time.Now()
	if _, err := rz.Recognize(polys); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > testutil.Scale(10*time.Second) {
		t.Errorf("10,000 pieces took %v", d)
	}
}

// A long word without a space, followed by many letters that do not read,
// is looked at once, not once for each of its letters.
func TestPartWordsBounded(t *testing.T) {
	const n = 40000
	cl := make([]*framed, 2*n)
	read := make([]int, 2*n)
	run := Run{}
	for i := range cl {
		x := float64(i) * 0.8
		cl[i] = &framed{x0: x, x1: x + 0.6, y0: 0, y1: 0.7, kindDone: true, inkKind: inkGlyph}
		if i < n {
			read[i] = 1
			run.Glyphs = append(run.Glyphs, Glyph{Rune: "A"})
		}
	}
	runs := []Run{run}
	start := time.Now()
	(&rec{}).markPartWords(cl, read, make([]bool, 2*n), make([]float64, 2*n), runs, 1, 0.7, false)
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Errorf("took %v", d)
	}
	if !runs[0].doubt {
		t.Error("a word of which half does not read is not doubtful")
	}
}

func TestTooManyPairs(t *testing.T) {
	for _, c := range []struct {
		n, m int
		want bool
	}{
		{0, 0, false}, {1 << 20, 0, false}, {256, 256, false}, {257, 256, true},
		{1 << 16, 1 << 16, true}, // the product is 0 in 32 bits
	} {
		if got := tooManyPairs(c.n, c.m); got != c.want {
			t.Errorf("tooManyPairs(%d, %d) = %v", c.n, c.m, got)
		}
	}
}

// A row that very many outlines cross is not sorted in quadratic time.
func TestManyCrossingsBounded(t *testing.T) {
	const n = 40000
	var edges []edge
	for i := range n {
		d := 10 * float64(i) / n
		edges = appendEdge(edges, drawing.Point{X: d}, drawing.Point{X: d, Y: 40})
		edges = appendEdge(edges, drawing.Point{X: 40 - d, Y: 40}, drawing.Point{X: 40 - d})
	}
	b := newBitmap(0, 0, 40, 40, 1)
	start := time.Now()
	b.fillEdges(edges, nil, false)
	if d := time.Since(start); d > testutil.Scale(5*time.Second) {
		t.Errorf("took %v", d)
	}
	if !b.has(20, 20) {
		t.Error("the middle is not filled")
	}
}
