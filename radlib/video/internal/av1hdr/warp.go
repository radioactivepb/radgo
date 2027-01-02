package av1hdr

import "math/bits"

// WarpValid reports whether a picture can be warped with global motion
// parameters: whether the warp can be made of two shears (7.11.3.6). A decoder
// shifts the blocks instead where it can't.
func WarpValid(p *[6]int32) bool {
	const one = 1 << 16
	round := func(x int64, n int) int64 {
		half := int64(1) << n >> 1
		if x < 0 {
			return -((half - x) >> n)
		}
		return (x + half) >> n
	}
	if p[2] == 0 {
		return false
	}
	clip := func(x int64) int64 { return min(max(x, -32768), 32767) }
	// 1/p[2], as a factor and a shift (7.11.3.7). The table there has
	// 2^22 / (256+f), rounded.
	d := max(int64(p[2]), -int64(p[2]))
	n := bits.Len64(uint64(d)) - 1
	f := d - 1<<n
	if n > 8 {
		f = round(f, n-8)
	} else {
		f <<= 8 - n
	}
	factor := (1<<22 + (256+f)/2) / (256 + f)
	if p[2] < 0 {
		factor = -factor
	}
	shift := n + 14
	alpha := clip(int64(p[2]) - one)
	beta := clip(int64(p[3]))
	gamma := clip(round(int64(p[4])<<16*factor, shift))
	delta := clip(int64(p[5]) - round(int64(p[3])*int64(p[4])*factor, shift) - one)
	size := func(x int64) int64 {
		x = round(x, 6) << 6
		return max(x, -x)
	}
	return 4*size(alpha)+7*size(beta) < one && 4*size(gamma)+4*size(delta) < one
}
