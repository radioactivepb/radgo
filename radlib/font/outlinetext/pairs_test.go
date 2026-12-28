package outlinetext

import (
	"errors"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Large fills lying over each other were all compared, 50,000 of them for a
// minute and a half. They are no text, and do not keep text beside them from
// being read, nor do more pairs than the limit pass unsaid.
func TestManyLargePolygons(t *testing.T) {
	read := func(polys []Poly) ([]Run, error) {
		rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
		if err != nil {
			t.Fatal(err)
		}
		return rz.Recognize(polys)
	}
	polys := outline(t, "TB6-L1", 5, 0, drawing.Point{X: 100, Y: -50})
	r := rand.New(rand.NewSource(1))
	at := func() drawing.Point { return drawing.Point{X: 600 * r.Float64(), Y: 700 * r.Float64()} }
	for range 20_000 {
		a := at()
		polys = append(polys, Poly{Key: "k", Tag: len(polys), Rings: [][]drawing.Point{{a, a.Add(drawing.Point{X: 90 + 200*r.Float64()}), at()}}})
	}
	runs, err := read(polys)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Text() != "TB6-L1" {
		t.Errorf("%d texts, want TB6-L1 alone", len(runs))
	}
	saved := touchPairs
	defer func() { touchPairs = saved }()
	touchPairs = 100_000
	if _, err := read(polys); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v past the limit, want ErrTooLarge", err)
	}
	if runs, err := read(polys[:6]); err != nil || len(runs) != 1 {
		t.Errorf("a few letters: %d texts, %v", len(runs), err)
	}
}
