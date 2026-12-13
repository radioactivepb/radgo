package outlinetext

import (
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// squares returns n filled squares in a row, as a plotted grid or
// hatching might be drawn.
func squares(n int, size, pitch float64) []Poly {
	var polys []Poly
	for i := 0; i < n; i++ {
		x := float64(i) * pitch
		polys = append(polys, Poly{Rings: [][]drawing.Point{{{X: x, Y: 0}, {X: x + size, Y: 0}, {X: x + size, Y: size}, {X: x, Y: size}}}, Key: "k", Tag: i})
	}
	return polys
}

// A row of 1,000 small filled squares is not text. Before the fill
// prefilter it took 19 s (9 s after the faster scorer of bd71465) and
// read as "M M M ..."; solid blobs are now compared only with the few
// solid templates (period, comma, bars).
func TestSquares(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	runs, err := rz.Recognize(squares(1000, 1, 1.5))
	d := time.Since(t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		t.Errorf("squares read as %q", r.Text())
	}
	if limit := testutil.Scale(3 * time.Second); d > limit && !testing.Short() {
		t.Errorf("1,000 squares took %v, want at most %v", d, limit)
	}
	t.Logf("1,000 squares: %v", d)
}

func BenchmarkSquares1000(b *testing.B) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 0.5})
	if err != nil {
		b.Fatal(err)
	}
	polys := squares(1000, 1, 1.5)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rz.Recognize(polys)
	}
}
