package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// DOC-5: a positive tolerance far below the radius makes 1-tol/r round to 1,
// so Flatten gives 4 chords (error 0.29 r) instead of the maximum 256.
func TestB4FlattenTinyTolerance(t *testing.T) {
	pc := Piece{Kind: KindArc, P0: drawing.Point{X: 1e6}, P1: drawing.Point{X: 1e6}, Radius: 1e6, Sweep: 2 * math.Pi}
	loose := len(pc.Flatten(1e-9))
	tight := len(pc.Flatten(1e-12))
	if tight < loose {
		t.Errorf("tol 1e-12 gives %d points, tol 1e-9 gives %d: a tighter tolerance must not give fewer", tight, loose)
	}
	if n := len(pc.Flatten(1e-300)); n != 256 {
		t.Errorf("tol 1e-300 gives %d points, want 256", n)
	}
}
