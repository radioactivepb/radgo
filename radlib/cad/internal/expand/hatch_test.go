package expand

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Angles too far apart to subtract still give an edge, and a path without
// points gives no ring.
func TestArcEdgeHugeAngles(t *testing.T) {
	for _, a := range [][2]float64{{1e308, -1e308}, {-1e308, 1e308}} {
		vs := ArcEdge(drawing.Point{}, 1, a[0], a[1], true)
		if len(vs) == 0 {
			t.Fatalf("%v: no vertices", a)
		}
		for _, v := range vs {
			if math.IsNaN(v.P.X) || math.IsNaN(v.P.Y) || math.IsNaN(v.Bulge) {
				t.Errorf("%v: %v", a, v)
			}
		}
	}
	if l := Join([][]drawing.Vertex{{}}); l != nil {
		t.Errorf("a ring of nothing: %v", l)
	}
}
