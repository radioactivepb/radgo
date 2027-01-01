//go:build amd64 || arm64

package vorbis

import "math"

// decouple is decoupleBranches without branches: the signs of a spectrum
// are random, so each branch on one of them is guessed wrong half the time.
// 32-bit x86 keeps the branches, since it has to take a float through
// memory to work on its bits.
func decouple(ms, as []float32) {
	as = as[:len(ms)]
	for i, m := range ms {
		a := as[i]
		// d is a where m > 0 and -a elsewhere. One of the channels takes
		// d off m, or adds it, and the other stays m: of the two terms,
		// keep is +0, and m - 0 is m for every m.
		d := math.Float32bits(a) ^ ^positive(m)&(1<<31)
		keep := positive(a)
		ms[i] = m - math.Float32frombits((d^1<<31)&^keep)
		as[i] = m - math.Float32frombits(d&keep)
	}
}

// positive is all ones if x > 0 and zero otherwise, -0 included.
func positive(x float32) uint32 {
	// -v is negative for a positive v, but also for the smallest one,
	// whose own sign bit takes it out again.
	v := int32(math.Float32bits(x))
	return uint32((-v &^ v) >> 31)
}
