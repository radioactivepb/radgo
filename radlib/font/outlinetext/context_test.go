package outlinetext

import (
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// hostile returns n glyph-sized random polygons that are not glyphs.
func hostile(n int) []Poly {
	rnd := rand.New(rand.NewSource(1))
	var polys []Poly
	for i := 0; i < n; i++ {
		x, y := float64(i%200)*6, float64(i/200)*8
		var ring []drawing.Point
		for k := 0; k < 3+rnd.Intn(8); k++ {
			ring = append(ring, drawing.Point{X: x + rnd.Float64()*5, Y: y + rnd.Float64()*5})
		}
		polys = append(polys, Poly{Rings: [][]drawing.Point{ring}, Key: "k", Tag: i})
	}
	return polys
}

func TestRecognizeContext(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if runs, err := rz.RecognizeContext(ctx, outline(t, "K1", 5, 0, drawing.Point{})); !errors.Is(err, context.Canceled) || runs != nil {
		t.Errorf("cancelled: %v, %v", runs, err)
	}
	// A deadline stops a long call soon after it passes.
	polys := hostile(20000)
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	runs, err := rz.RecognizeContext(ctx, polys)
	if !errors.Is(err, context.DeadlineExceeded) || runs != nil {
		t.Fatalf("deadline: %d runs, %v", len(runs), err)
	}
	if d := time.Since(t0); d > testutil.Scale(2*time.Second) {
		t.Errorf("stopped %v after a 100 ms deadline", d)
	}
	// Without a deadline the same call still works.
	if runs, err := rz.RecognizeContext(context.Background(), outline(t, "K1", 5, 0, drawing.Point{})); err != nil || len(runs) != 1 || runs[0].Text() != "K1" {
		t.Errorf("background context: %v, %v", runs, err)
	}
}
