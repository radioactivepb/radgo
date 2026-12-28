//go:build !amd64 && !arm64

package mp3

// dct32Slots puts the DCT-II of the 18 time slots of x in the columns 15
// to 32 of out.
func dct32Slots(x *[granule]float32, out *[32][33]float32) {
	for t := range 18 {
		dct32((*[31*18 + 1]float32)(x[t:]), out, 15+t)
	}
}

func windowSlots(lo, hi *[17*64 + 1]float32, up, down *[33]float32, w, v *[16]float32) {
	windowRow(lo, hi, up, down, w, v)
}
