package vp8

// predictSquare predicts the size x size samples of a plane at pix[at] from
// those above and to the left (sections 12.2 and 12.3). Beside the frame
// there are 127 above and 129 to the left; only DC leaves them out.
func predictSquare(p *plane, at, size int, mode uint8, above, left bool) {
	pix, stride := p.pix, p.stride
	top := pix[at-stride:][:size]
	switch mode {
	case dcPred:
		sum, n := size/2, 0
		if above {
			for _, v := range top {
				sum += int(v)
			}
			n++
		}
		if left {
			for y := range size {
				sum += int(pix[at+y*stride-1])
			}
			n++
		}
		v := 128
		switch n {
		case 1:
			v = sum / size
		case 2:
			v = (sum + size/2) / (2 * size)
		}
		first := pix[at:][:size]
		fill(first, uint16(v))
		for y := 1; y < size; y++ {
			copy(pix[at+y*stride:][:size], first)
		}
	case vPred:
		for y := range size {
			copy(pix[at+y*stride:][:size], top)
		}
	case hPred:
		for y := range size {
			row := pix[at+y*stride-1:][:size+1]
			fill(row[1:], row[0])
		}
	case tmPred:
		corner := int32(pix[at-stride-1])
		for y := range size {
			row := pix[at+y*stride-1:][:size+1]
			trueMotion(row[1:], top, int32(row[0])-corner)
		}
	}
}

func trueMotion(dst, top []uint16, d int32) {
	for x, v := range top[:len(dst)] {
		dst[x] = clip(int32(v) + d)
	}
}

// predictBlock predicts 4x4 samples from their edge e: the four to the left
// from the lowest up, the one in the corner and the eight above.
func predictBlock(dst []uint16, stride int, mode uint8, e *[13]uint16) {
	r0, r1 := (*[4]uint16)(dst), (*[4]uint16)(dst[stride:])
	r2, r3 := (*[4]uint16)(dst[2*stride:]), (*[4]uint16)(dst[3*stride:])
	// The averages of two and of three neighbors, the first of them e[i].
	two := func(i int) uint16 { return (e[i] + e[i+1] + 1) >> 1 }
	three := func(i int) uint16 { return (e[i] + 2*e[i+1] + e[i+2] + 2) >> 2 }
	switch mode {
	case bDC:
		v := (e[0] + e[1] + e[2] + e[3] + e[5] + e[6] + e[7] + e[8] + 4) >> 3
		*r0 = [4]uint16{v, v, v, v}
		*r1, *r2, *r3 = *r0, *r0, *r0
	case bTM:
		for y, r := range [4]*[4]uint16{r0, r1, r2, r3} {
			trueMotion(r[:], e[5:9], int32(e[3-y])-int32(e[4]))
		}
	case bVE:
		*r0 = [4]uint16{three(4), three(5), three(6), three(7)}
		*r1, *r2, *r3 = *r0, *r0, *r0
	case bHE:
		a, b, c, d := three(2), three(1), three(0), (e[1]+3*e[0]+2)>>2
		*r0 = [4]uint16{a, a, a, a}
		*r1 = [4]uint16{b, b, b, b}
		*r2 = [4]uint16{c, c, c, c}
		*r3 = [4]uint16{d, d, d, d}
	case bRD:
		a, b, c, d, e, f, g := three(0), three(1), three(2), three(3), three(4), three(5), three(6)
		*r0 = [4]uint16{d, e, f, g}
		*r1 = [4]uint16{c, d, e, f}
		*r2 = [4]uint16{b, c, d, e}
		*r3 = [4]uint16{a, b, c, d}
	case bLD:
		a, b, c, d, f, g, h := three(5), three(6), three(7), three(8), three(9), three(10), (e[11]+3*e[12]+2)>>2
		*r0 = [4]uint16{a, b, c, d}
		*r1 = [4]uint16{b, c, d, f}
		*r2 = [4]uint16{c, d, f, g}
		*r3 = [4]uint16{d, f, g, h}
	case bVR:
		*r0 = [4]uint16{two(4), two(5), two(6), two(7)}
		*r1 = [4]uint16{three(3), three(4), three(5), three(6)}
		*r2 = [4]uint16{three(2), r0[0], r0[1], r0[2]}
		*r3 = [4]uint16{three(1), r1[0], r1[1], r1[2]}
	case bVL:
		*r0 = [4]uint16{two(5), two(6), two(7), two(8)}
		*r1 = [4]uint16{three(5), three(6), three(7), three(8)}
		*r2 = [4]uint16{r0[1], r0[2], r0[3], three(9)}
		*r3 = [4]uint16{r1[1], r1[2], r1[3], three(10)}
	case bHD:
		*r0 = [4]uint16{two(3), three(3), three(4), three(5)}
		*r1 = [4]uint16{two(2), three(2), r0[0], r0[1]}
		*r2 = [4]uint16{two(1), three(1), r1[0], r1[1]}
		*r3 = [4]uint16{two(0), three(0), r2[0], r2[1]}
	case bHU:
		l := e[0]
		*r0 = [4]uint16{two(2), three(1), two(1), three(0)}
		*r1 = [4]uint16{r0[2], r0[3], two(0), (e[1] + 3*l + 2) >> 2}
		*r2 = [4]uint16{r1[2], r1[3], l, l}
		*r3 = [4]uint16{l, l, l, l}
	}
}
