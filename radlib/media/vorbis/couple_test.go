package vorbis

import (
	"math"
	"slices"
	"testing"
)

// TestDecouple holds decouple against the plain form for every pairing of
// signs, zeros of both signs and the ends of the range, to the last bit.
func TestDecouple(t *testing.T) {
	values := []float32{0, float32(math.Copysign(0, -1)), 1, -1, 0.3, -0.3, 63.5, -63.5,
		math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
		math.MaxFloat32, -math.MaxFloat32, float32(math.Inf(1)), float32(math.Inf(-1))}
	var ms, as []float32
	for _, m := range values {
		for _, a := range values {
			ms, as = append(ms, m), append(as, a)
		}
	}
	wantM, wantA := slices.Clone(ms), slices.Clone(as)
	gotM, gotA := slices.Clone(ms), slices.Clone(as)
	decoupleBranches(wantM, wantA)
	decouple(gotM, gotA)
	same := func(a, b float32) bool {
		return math.Float32bits(a) == math.Float32bits(b) || a != a && b != b
	}
	for i := range ms {
		if !same(gotM[i], wantM[i]) || !same(gotA[i], wantA[i]) {
			t.Errorf("decouple(%g, %g) = %g, %g, want %g, %g", ms[i], as[i], gotM[i], gotA[i], wantM[i], wantA[i])
		}
	}
}
