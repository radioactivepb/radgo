package outlinetext

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

func recognizeTexts(t *testing.T, o Options, polys []Poly) []string {
	t.Helper()
	o.NoSystemFonts, o.MaxCapH, o.MinCapH, o.TouchEps = true, 40, 1, 0.03
	rz, err := New(&o)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range runs {
		got = append(got, r.Text())
	}
	return got
}

// TestMaxGapEm pins what MaxGapEm does (issue #68): it lowers the gap at
// which a run splits, but cannot raise it past line grouping's limit (an
// ink gap of 0.9 times the taller neighbour's height), which applies
// first. The gap between the halves is n space widths (0.278 em in
// Liberation Sans) between advance boxes.
func TestMaxGapEm(t *testing.T) {
	sp := func(n int) string { return strings.Repeat(" ", n) }
	for _, c := range []struct {
		left, right string
		n           int
		gapEm       float64 // 0 means the default, 1
		want        []string
	}{
		// MaxGapEm below the line limit decides.
		{"AB", "CD", 1, 0, []string{"AB CD"}},
		{"AB", "CD", 1, 0.3, []string{"AB CD"}},
		{"AB", "CD", 1, 0.25, []string{"AB", "CD"}},
		{"near", "one", 1, 0.3, []string{"near one"}},
		{"near", "one", 1, 0.25, []string{"near", "one"}},
		// Above it, line grouping splits first, whatever MaxGapEm.
		{"AB", "CD", 2, 0, []string{"AB", "CD"}},
		{"AB", "CD", 3, 0, []string{"AB", "CD"}},
		{"AB", "CD", 8, 3, []string{"AB", "CD"}},
		{"AB", "CD", 8, math.Inf(1), []string{"AB", "CD"}},
		{"near", "one", 2, 0, []string{"near", "one"}},
	} {
		s := c.left + sp(c.n) + c.right
		got := recognizeTexts(t, Options{MaxGapEm: c.gapEm}, outline(t, s, 5, 0, drawing.Point{X: 100, Y: 50}))
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q MaxGapEm %v: runs %q, want %q", s, c.gapEm, got, c.want)
		}
	}
}

// TestMixedSizeNeighbours checks that text of a different size close
// beside a line is still read. This is why line grouping, which runs
// before the em size is known, keeps its own gap limit rather than
// widening it to MaxGapEm (issue #68): a line group is read at one em
// size, so joining these two labels into one group lost the smaller one.
func TestMixedSizeNeighbours(t *testing.T) {
	for _, gapEm := range []float64{0, 3} {
		for _, dx := range []float64{3, 4, 5, 6, 8, 10} {
			p := outline(t, "TB6-L1", 5, 0, drawing.Point{X: 100, Y: 50})
			end := math.Inf(-1)
			for _, q := range p {
				for _, rg := range q.Rings {
					for _, v := range rg {
						end = math.Max(end, v.X)
					}
				}
			}
			p2 := outline(t, "F12 ab", 3, 0, drawing.Point{X: end + dx, Y: 50})
			for i := range p2 {
				p2[i].Tag += len(p)
			}
			got := recognizeTexts(t, Options{MaxGapEm: gapEm}, append(p, p2...))
			if len(got) != 2 || got[0] != "TB6-L1" || got[1] != "F12 ab" {
				t.Errorf("MaxGapEm %v, ink gap %v: runs %q, want [\"TB6-L1\" \"F12 ab\"]", gapEm, dx, got)
			}
		}
	}
}
