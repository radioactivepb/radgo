package alac

// The loops of predictAny, written out for the orders that encoders use, with
// the coefficients and the differences in variables. That takes a third to
// half of the time. A test compares them with predictAny.

// predict4 is predictAny for an order of 4.
func predict4(s []int32, coef *[4]int16, size, shift int) {
	cut, down := uint(32-size)&31, uint(shift)&31
	round := half(shift)
	c0, c1, c2, c3 := int32(coef[0]), int32(coef[1]), int32(coef[2]), int32(coef[3])
	for ; len(s) >= 6; s = s[1:] {
		w := (*[6]int32)(s)
		base := w[0]
		d0, d1, d2, d3 := base-w[4], base-w[3], base-w[2], base-w[1]
		sum := round - (c0*d0 + c1*d1 + c2*d2 + c3*d3)
		e := w[5]
		w[5] = (base + e + sum>>down) << cut >> cut
		if e > 0 {
			g3 := sign(d3)
			c3 = int32(int16(c3 - g3))
			if e -= (g3 * d3 >> down); e <= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 - g2))
			if e -= 2 * (g2 * d2 >> down); e <= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 - g1))
			if e -= 3 * (g1 * d1 >> down); e <= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 - g0))
		} else if e < 0 {
			g3 := sign(d3)
			c3 = int32(int16(c3 + g3))
			if e -= (-g3 * d3 >> down); e >= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 + g2))
			if e -= 2 * (-g2 * d2 >> down); e >= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 + g1))
			if e -= 3 * (-g1 * d1 >> down); e >= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 + g0))
		}
	}
}

// predict5 is predictAny for an order of 5.
func predict5(s []int32, coef *[5]int16, size, shift int) {
	cut, down := uint(32-size)&31, uint(shift)&31
	round := half(shift)
	c0, c1, c2, c3, c4 := int32(coef[0]), int32(coef[1]), int32(coef[2]), int32(coef[3]), int32(coef[4])
	for ; len(s) >= 7; s = s[1:] {
		w := (*[7]int32)(s)
		base := w[0]
		d0, d1, d2, d3, d4 := base-w[5], base-w[4], base-w[3], base-w[2], base-w[1]
		sum := round - (c0*d0 + c1*d1 + c2*d2 + c3*d3 + c4*d4)
		e := w[6]
		w[6] = (base + e + sum>>down) << cut >> cut
		if e > 0 {
			g4 := sign(d4)
			c4 = int32(int16(c4 - g4))
			if e -= (g4 * d4 >> down); e <= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 - g3))
			if e -= 2 * (g3 * d3 >> down); e <= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 - g2))
			if e -= 3 * (g2 * d2 >> down); e <= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 - g1))
			if e -= 4 * (g1 * d1 >> down); e <= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 - g0))
		} else if e < 0 {
			g4 := sign(d4)
			c4 = int32(int16(c4 + g4))
			if e -= (-g4 * d4 >> down); e >= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 + g3))
			if e -= 2 * (-g3 * d3 >> down); e >= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 + g2))
			if e -= 3 * (-g2 * d2 >> down); e >= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 + g1))
			if e -= 4 * (-g1 * d1 >> down); e >= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 + g0))
		}
	}
}

// predict6 is predictAny for an order of 6.
func predict6(s []int32, coef *[6]int16, size, shift int) {
	cut, down := uint(32-size)&31, uint(shift)&31
	round := half(shift)
	c0, c1, c2, c3, c4, c5 := int32(coef[0]), int32(coef[1]), int32(coef[2]), int32(coef[3]), int32(coef[4]), int32(coef[5])
	for ; len(s) >= 8; s = s[1:] {
		w := (*[8]int32)(s)
		base := w[0]
		d0, d1, d2, d3, d4, d5 := base-w[6], base-w[5], base-w[4], base-w[3], base-w[2], base-w[1]
		sum := round - (c0*d0 + c1*d1 + c2*d2 + c3*d3 + c4*d4 + c5*d5)
		e := w[7]
		w[7] = (base + e + sum>>down) << cut >> cut
		if e > 0 {
			g5 := sign(d5)
			c5 = int32(int16(c5 - g5))
			if e -= (g5 * d5 >> down); e <= 0 {
				continue
			}
			g4 := sign(d4)
			c4 = int32(int16(c4 - g4))
			if e -= 2 * (g4 * d4 >> down); e <= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 - g3))
			if e -= 3 * (g3 * d3 >> down); e <= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 - g2))
			if e -= 4 * (g2 * d2 >> down); e <= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 - g1))
			if e -= 5 * (g1 * d1 >> down); e <= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 - g0))
		} else if e < 0 {
			g5 := sign(d5)
			c5 = int32(int16(c5 + g5))
			if e -= (-g5 * d5 >> down); e >= 0 {
				continue
			}
			g4 := sign(d4)
			c4 = int32(int16(c4 + g4))
			if e -= 2 * (-g4 * d4 >> down); e >= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 + g3))
			if e -= 3 * (-g3 * d3 >> down); e >= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 + g2))
			if e -= 4 * (-g2 * d2 >> down); e >= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 + g1))
			if e -= 5 * (-g1 * d1 >> down); e >= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 + g0))
		}
	}
}

// predict8 is predictAny for an order of 8.
func predict8(s []int32, coef *[8]int16, size, shift int) {
	cut, down := uint(32-size)&31, uint(shift)&31
	round := half(shift)
	c0, c1, c2, c3, c4, c5, c6, c7 := int32(coef[0]), int32(coef[1]), int32(coef[2]), int32(coef[3]), int32(coef[4]), int32(coef[5]), int32(coef[6]), int32(coef[7])
	for ; len(s) >= 10; s = s[1:] {
		w := (*[10]int32)(s)
		base := w[0]
		d0, d1, d2, d3, d4, d5, d6, d7 := base-w[8], base-w[7], base-w[6], base-w[5], base-w[4], base-w[3], base-w[2], base-w[1]
		sum := round - (c0*d0 + c1*d1 + c2*d2 + c3*d3 + c4*d4 + c5*d5 + c6*d6 + c7*d7)
		e := w[9]
		w[9] = (base + e + sum>>down) << cut >> cut
		if e > 0 {
			g7 := sign(d7)
			c7 = int32(int16(c7 - g7))
			if e -= (g7 * d7 >> down); e <= 0 {
				continue
			}
			g6 := sign(d6)
			c6 = int32(int16(c6 - g6))
			if e -= 2 * (g6 * d6 >> down); e <= 0 {
				continue
			}
			g5 := sign(d5)
			c5 = int32(int16(c5 - g5))
			if e -= 3 * (g5 * d5 >> down); e <= 0 {
				continue
			}
			g4 := sign(d4)
			c4 = int32(int16(c4 - g4))
			if e -= 4 * (g4 * d4 >> down); e <= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 - g3))
			if e -= 5 * (g3 * d3 >> down); e <= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 - g2))
			if e -= 6 * (g2 * d2 >> down); e <= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 - g1))
			if e -= 7 * (g1 * d1 >> down); e <= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 - g0))
		} else if e < 0 {
			g7 := sign(d7)
			c7 = int32(int16(c7 + g7))
			if e -= (-g7 * d7 >> down); e >= 0 {
				continue
			}
			g6 := sign(d6)
			c6 = int32(int16(c6 + g6))
			if e -= 2 * (-g6 * d6 >> down); e >= 0 {
				continue
			}
			g5 := sign(d5)
			c5 = int32(int16(c5 + g5))
			if e -= 3 * (-g5 * d5 >> down); e >= 0 {
				continue
			}
			g4 := sign(d4)
			c4 = int32(int16(c4 + g4))
			if e -= 4 * (-g4 * d4 >> down); e >= 0 {
				continue
			}
			g3 := sign(d3)
			c3 = int32(int16(c3 + g3))
			if e -= 5 * (-g3 * d3 >> down); e >= 0 {
				continue
			}
			g2 := sign(d2)
			c2 = int32(int16(c2 + g2))
			if e -= 6 * (-g2 * d2 >> down); e >= 0 {
				continue
			}
			g1 := sign(d1)
			c1 = int32(int16(c1 + g1))
			if e -= 7 * (-g1 * d1 >> down); e >= 0 {
				continue
			}
			g0 := sign(d0)
			c0 = int32(int16(c0 + g0))
		}
	}
}
