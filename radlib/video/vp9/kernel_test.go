package vp9

import (
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The vector code must give what the Go code gives, for any coefficients.
func TestTransformKernels(t *testing.T) {
	if !codec.HaveTransforms {
		t.Skip("no vector code on this processor")
	}
	const stride = 40
	b := &builder{frame: &frame{bitDepth: 8}}
	for tx := range 4 {
		n := 4 << tx
		for typ := range 4 {
			if tx == 3 && typ != dctDct {
				continue
			}
			done := 0
			for i := range 1000 {
				size := 2 << (i % 18)
				var coefs []uint32
				for range 1 + rand.N(1+rand.N(n*n)) {
					pos := rand.N(1 + rand.N(n*n))
					if !slices.ContainsFunc(coefs, func(c uint32) bool { return c>>20 == uint32(pos) }) {
						coefs = append(coefs, uint32(pos)<<20|uint32(rand.N(size)-size/2)&0xfffff)
					}
				}
				got := make([]uint16, stride*n)
				for k := range got {
					got[k] = uint16(rand.N(256))
				}
				want := slices.Clone(got)
				reconstruct(b.itx.narrow[:], want, stride, tx, typ, coefs, false, 255)
				if !b.transform(got, stride, tx, typ, coefs) {
					continue // too large, and left to Go
				}
				done++
				if !slices.Equal(got, want) {
					t.Fatalf("size %d, type %d, run %d: wrong samples", n, typ, i)
				}
				if b.itx.narrow != [32 * 32]int32{} {
					t.Fatalf("size %d, type %d: coefficients left behind", n, typ)
				}
			}
			if done < 500 {
				t.Errorf("size %d, type %d: only %d of 1000 in vector code", n, typ, done)
			}
		}
	}
}
