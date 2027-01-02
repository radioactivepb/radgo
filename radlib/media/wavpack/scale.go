package wavpack

import "math"

// scale multiplies float samples, as bits, by 2 to the power of exp. Files
// made from Cool Edit's formats have full scale at 32768 and say so.
func scale(bits []int32, exp int) {
	for i, v := range bits {
		f := math.Float32frombits(uint32(v))
		bits[i] = int32(math.Float32bits(float32(math.Ldexp(float64(f), exp))))
	}
}
