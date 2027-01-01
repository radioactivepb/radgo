package alac

// sums replaces differences by the values, of size bits.
func sums(s []int32, size int) {
	cut := 32 - size
	last := int32(0)
	for i, v := range s {
		last = (last + v) << cut >> cut
		s[i] = last
	}
}

// predict replaces the prediction errors in s by the samples, of size bits.
// A sample is predicted from the last len(coef), as differences to the one
// before those. The coefficients move with the sign of every error.
func predict(s []int32, coef []int16, size, shift int) {
	order := len(coef)
	switch {
	case order == 0:
		return
	case order == 31:
		sums(s, size)
		return
	}
	warm := min(order+1, len(s))
	sums(s[:warm], size)
	if len(s) <= order+1 {
		return
	}
	// Apple's encoder uses orders of 4 and 8, FFmpeg's 4 to 6.
	switch order {
	case 4:
		predict4(s, (*[4]int16)(coef), size, shift)
	case 5:
		predict5(s, (*[5]int16)(coef), size, shift)
	case 6:
		predict6(s, (*[6]int16)(coef), size, shift)
	case 8:
		predict8(s, (*[8]int16)(coef), size, shift)
	default:
		predictAny(s, coef, size, shift)
	}
}

func half(shift int) int32 { return 1 << shift >> 1 }

func sign(v int32) int32 { return v>>31 | int32(uint32(-v)>>31) }

func predictAny(s []int32, coef []int16, size, shift int) {
	cut := 32 - size
	order := len(coef)
	round := half(shift)
	for j := order + 1; j < len(s); j++ {
		past := s[j-order-1 : j]
		base := past[0]
		past = past[1:]
		sum := round
		for k, c := range coef {
			sum += int32(c) * (past[order-1-k] - base)
		}
		e := s[j]
		s[j] = (base + e + sum>>shift) << cut >> cut
		if e == 0 {
			continue
		}
		// From the oldest on, until the error is used up.
		dir := sign(e)
		e *= dir
		for k := order - 1; k >= 0 && e > 0; k-- {
			d := base - past[order-1-k]
			g := sign(d)
			coef[k] -= int16(g * dir)
			// Rounded down for an error above 0, up for one below.
			e -= int32(order-k) * (dir * (dir * g * d >> shift))
		}
	}
}
