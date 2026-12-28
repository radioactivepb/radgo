package vp8

import (
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The vector code must give what the Go code gives, for any coefficients.
func TestResidualKernel(t *testing.T) {
	if !codec.HaveTransforms {
		t.Skip("no vector code on this processor")
	}
	for i := range 20000 {
		var c [16]int16
		size := 1 << (1 + i%16)
		for k := range c {
			c[k] = int16(rand.N(size) - size/2)
		}
		var got, want [32]uint16
		for k := range got {
			got[k] = uint16(rand.N(256))
		}
		want = got
		codec.VP8Residual(got[:], 8, &c)
		residual(want[:], 8, &c)
		if got != want {
			t.Fatalf("coefficients %v: got %v, want %v", c, got, want)
		}
	}
}
