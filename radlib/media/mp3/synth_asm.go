//go:build amd64 || arm64

package mp3

// dct32Slots is the DCT-II of the 18 time slots of x, as dct32 computes it
// for one, into the columns 15 to 32 of out.
func dct32Slots(x *[granule]float32, out *[32][33]float32) {
	// Fours from 0, 4, 8, 12 and 14: the last one repeats two slots,
	// which gives them the same values again.
	for t := 0; t < 16; t += 4 {
		dct32x4((*[31*18 + 4]float32)(x[t:]), out, 15+t)
	}
	dct32x4((*[31*18 + 4]float32)(x[14:]), out, 15+14)
}

// dct32x4 is dct32 for four time slots: the values of y from 0, 1, 2 and 3
// into the columns t to t+3 of out. t is at most 29.
//
//go:noescape
func dct32x4(y *[31*18 + 4]float32, out *[32][33]float32, t int)

// windowSlots is windowRow, four time slots at a time.
//
//go:noescape
func windowSlots(lo, hi *[17*64 + 1]float32, up, down *[33]float32, w, v *[16]float32)
