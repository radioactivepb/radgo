package codec

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// The kernels that mix predictions do the same as Go, for every width that
// blocks have and some that they don't, and write nothing else.
func TestMix(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for n := range 3000 {
		w, h := []int{1, 2, 4, 6, 8, 12, 16, 20, 32, 48, 64}[n%11], 1+r.IntN(9)
		bitDepth := 8 + 2*(n/11%3)
		hi := int32(1)<<bitDepth - 1
		stride := w + r.IntN(5)
		signed := func() []uint16 {
			b := make([]uint16, h*stride)
			for i := range b {
				b[i] = uint16(r.IntN(36000) - 18000)
			}
			return b
		}
		a, b := signed(), signed()
		mask := make([]uint16, h*stride)
		for i := range mask {
			mask[i] = uint16(r.IntN(65))
		}
		before := make([]uint16, h*stride)
		for i := range before {
			before[i] = 7
		}
		check := func(name string, f func(dst []uint16), sample func(i int) int32) {
			got, want := slices.Clone(before), slices.Clone(before)
			f(got)
			for y := range h {
				for x := range w {
					want[y*stride+x] = uint16(sample(y*stride + x))
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %dx%d, stride %d, %d bits: %v, not %v", name, w, h, stride, bitDepth, got, want)
			}
		}
		s := func(b []uint16, i int) int32 { return int32(int16(b[i])) }
		clip := func(v int32) int32 { return max(0, min(hi, v)) }
		for _, c := range [][2]int{{5, 16384}, {3, 16384}, {1, 0}} {
			shift, bias := uint(c[0]), int32(c[1])
			if shift == 3 != (bitDepth == 12) && shift != 1 {
				continue
			}
			check("Average", func(dst []uint16) {
				Average(dst, stride, a, stride, b, stride, w, h, bias, shift, hi)
			}, func(i int) int32 { return clip((s(a, i) + s(b, i) + bias + 1<<(shift-1)) >> shift) })
		}
		check("Weigh", func(dst []uint16) {
			Weigh(dst, stride, a, stride, b, stride, w, h, 9, 7, 1<<7+16<<13, 8, hi)
		}, func(i int) int32 { return clip((9*s(a, i) + 7*s(b, i) + 1<<7 + 16<<13) >> 8) })
		check("Blend", func(dst []uint16) {
			Blend(dst, stride, a, stride, b, stride, mask, stride, w, h, 1<<9+64<<13, 10, hi)
		}, func(i int) int32 {
			m := int32(mask[i])
			return clip((m*s(a, i) + (64-m)*s(b, i) + 1<<9 + 64<<13) >> 10)
		})
		shift := uint(bitDepth - 8 + 4)
		check("DifferenceMask", func(dst []uint16) {
			DifferenceMask(dst, stride, a, stride, b, stride, w, h, 1<<(shift-1), shift+4, n&1 != 0)
		}, func(i int) int32 {
			m := min(64, 38+(abs32(s(a, i)-s(b, i))+1<<(shift-1))>>(shift+4))
			if n&1 != 0 {
				return 64 - m
			}
			return m
		})
		for i := range a {
			a[i] = uint16(r.IntN(1 << bitDepth))
		}
		check("Prepare", func(dst []uint16) {
			Prepare(dst, stride, a, stride, w, h, uint(14-bitDepth), -8192)
		}, func(i int) int32 { return int32(a[i])<<(14-bitDepth) - 8192 })
	}
}
