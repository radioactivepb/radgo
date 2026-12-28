package alac

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestPredict compares the loops for single orders with the general one,
// also where numbers overflow.
func TestPredict(t *testing.T) {
	for i := range 2000 {
		r := rand.New(rand.NewPCG(uint64(i), 1))
		size, shift := 16+r.IntN(17), r.IntN(16)
		s := make([]int32, r.IntN(200))
		for i := range s {
			s[i] = int32(r.Uint32()) >> r.IntN(32)
		}
		for _, order := range []int{4, 5, 6, 8} {
			if len(s) <= order+1 {
				continue
			}
			c := make([]int16, order)
			for i := range c {
				c[i] = int16(r.Uint32())
			}
			s1, s2, c2 := slices.Clone(s), slices.Clone(s), slices.Clone(c)
			predictAny(s1, c, size, shift)
			switch order {
			case 4:
				predict4(s2, (*[4]int16)(c2), size, shift)
			case 5:
				predict5(s2, (*[5]int16)(c2), size, shift)
			case 6:
				predict6(s2, (*[6]int16)(c2), size, shift)
			case 8:
				predict8(s2, (*[8]int16)(c2), size, shift)
			}
			if !slices.Equal(s1, s2) {
				t.Fatalf("order %d, size %d, shift %d: other samples", order, size, shift)
			}
		}
	}
}

func BenchmarkPredict(b *testing.B) {
	in := make([]int32, 4096)
	for i := range in {
		in[i] = int32(rand.NormFloat64() * 200)
	}
	s := make([]int32, len(in))
	for _, order := range []int{4, 5, 6, 8} {
		c := []int16{160, -190, 170, -130, 80, -25, 40, -10}
		b.Run("any"+string(rune('0'+order)), func(b *testing.B) {
			for b.Loop() {
				copy(s, in)
				predictAny(s, slices.Clone(c[:order]), 17, 9)
			}
		})
		b.Run("own"+string(rune('0'+order)), func(b *testing.B) {
			for b.Loop() {
				copy(s, in)
				predict(s, slices.Clone(c[:order]), 17, 9)
			}
		})
	}
}
