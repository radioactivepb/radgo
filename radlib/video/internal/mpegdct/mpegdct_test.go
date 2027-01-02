package mpegdct

import (
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The vector code must give what the Go code gives.
func TestTransformKernels(t *testing.T) {
	if !codec.HaveTransforms {
		t.Skip("no vector code on this processor")
	}
	s := new(Block)
	for i := range 20000 {
		size := 2 << (i % 12)
		var block [64]int32
		rows := uint8(1)
		for range 1 + rand.N(1+rand.N(64)) {
			pos := rand.N(1 + rand.N(64))
			block[pos] = int32(rand.N(size) - size/2)
			rows |= 1 << (pos & 7)
		}
		var got, want [128]byte
		for k := range got {
			got[k] = byte(rand.N(256))
		}
		want = got
		s.Coefs = block
		s.transform(want[:], 16, rows, i&1 != 0)
		s.Coefs = block
		s.vectorTransform(got[:], 16, rows, i&1 != 0)
		if got != want {
			t.Fatalf("run %d: wrong samples for %v", i, block)
		}
		if s.Coefs != [64]int32{} {
			t.Fatal("coefficients left behind")
		}
	}
}
