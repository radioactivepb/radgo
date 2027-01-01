package mpeg4

import (
	"slices"
	"testing"
)

// TestSameContent compares streams that say the same in different ways.
func TestSameContent(t *testing.T) {
	for _, test := range []struct {
		name string
		a, b streamKind
	}{
		{"partitions", streamKind{globalPartition: true, dcPartition: true}, streamKind{globalPartition: true, dcPartition: true, whole: true}},
		{"DivX 4", streamKind{userData: "DivX400"}, streamKind{userData: silentDivX}},
		{"complexity", streamKind{}, streamKind{complexity: true}},
	} {
		for seed := range int64(60) {
			a, b := randomStreamOf(seed, test.a), randomStreamOf(seed, test.b)
			want, damaged := decodeAll(t, &Decoder{}, split(a))
			got, more := decodeAll(t, &Decoder{FromAVI: true}, split(b))
			if len(want) == 0 || damaged+more > 0 || !slices.Equal(want, got) {
				t.Errorf("%s: stream %d: other frames", test.name, seed)
			}
		}
	}
}
