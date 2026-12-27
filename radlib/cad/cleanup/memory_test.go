package cleanup

import (
	"math/rand/v2"
	"runtime"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// A page can have a million pieces, so what is allocated for each one
// matters (#622). MergeCollinear took 5100 bytes a piece and Join 830; the
// result alone is 184 and 216.
func TestMemoryPerPiece(t *testing.T) {
	const n = 100_000
	r := rand.New(rand.NewPCG(1, 2))
	ps := make([]Piece, n)
	for i := range ps {
		p := drawing.Point{X: r.Float64() * 1e4, Y: r.Float64() * 1e4}
		q := drawing.Point{X: p.X + r.Float64()*9 - 4, Y: p.Y + r.Float64()*9 - 4}
		ps[i] = Piece{Kind: KindLine, P0: p, P1: q}
	}
	perPiece := func(f func()) int {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		f()
		runtime.ReadMemStats(&b)
		return int(b.TotalAlloc-a.TotalAlloc) / n
	}
	size := int(unsafe.Sizeof(Piece{}))
	if got := perPiece(func() { MergeCollinear(ps, 0.01) }); got > 3*size {
		t.Errorf("MergeCollinear allocates %d bytes a piece", got)
	}
	if got := perPiece(func() { Join(ps, 0.01) }); got > 4*size {
		t.Errorf("Join allocates %d bytes a piece", got)
	}
}
