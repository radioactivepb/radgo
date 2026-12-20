package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// TestMaxArcSegmentsNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxArcSegments means DefaultMaxArcSegments, and a
// negative value means no limit. In v0.5.1 a negative value meant the
// default, so an arc of more than 128 segments was split.
func TestMaxArcSegmentsNegativeUnlimited(t *testing.T) {
	const n = 4 * DefaultMaxArcSegments
	pts := circlePts(drawing.Point{}, 100, n, 0, math.Pi)
	if got := ArcsFromSegments(pts, drawing.Style{}, nil); len(got) < n/DefaultMaxArcSegments {
		t.Errorf("MaxArcSegments 0: %d pieces", len(got))
	}
	for _, v := range []int{-1, math.MinInt} {
		got := ArcsFromSegments(pts, drawing.Style{}, &ArcOptions{MaxArcSegments: v})
		if len(got) != 1 || got[0].Kind != KindArc {
			t.Errorf("MaxArcSegments %d: %d pieces", v, len(got))
		}
	}
}
