package codec

// The self guided restoration filter of AV1 (section 7.17.3 of its
// specification).

// SelfGuidedParams are what the filter does. A radius of 0 leaves its pass
// out.
type SelfGuidedParams struct {
	Radius   [2]int // 2 in the first pass, 1 in the second
	Epsilon  [2]int
	W0, W1   int // the weights that are coded
	BitDepth int
}

// SelfGuided has the buffers of the filter.
type SelfGuided struct {
	sum, squares, a, b []int32
	out                [2][]int32
}

// selfGuidedBorder is how far the filter reaches around a sample.
const selfGuidedBorder = 3

func room[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// Filter filters w x h samples. src starts 3 samples above and to the left of
// the first, and the samples up to 3 after the last count too. There have to
// be ReadMargin more in memory.
func (s *SelfGuided) Filter(dst []uint16, ds int, src []uint16, ss, w, h int, p *SelfGuidedParams) {
	k0, k1 := p.W0, 128-p.W0-p.W1
	k := p.W1
	_ = src[:(h+5)*ss+w+6+ReadMargin]
	stride := (w + 2 + 7) &^ 7
	for pass := range s.out {
		if p.Radius[pass] == 0 {
			// Its output would be the sample itself.
			if pass == 0 {
				k, k0 = k+k0, 0
			} else {
				k, k1 = k+k1, 0
			}
			s.out[pass] = room(s.out[pass], h*stride)
			continue
		}
		s.pass(src, ss, w, h, stride, pass, p)
	}
	hi := 1<<p.BitDepth - 1
	whole := 0
	if hasVectors {
		whole = w &^ (wordLanes - 1)
	}
	for y := range h {
		d := dst[y*ds:][:w]
		c := src[(y+3)*ss+3:][:w]
		f0, f1 := s.out[0][y*stride:][:stride], s.out[1][y*stride:][:stride]
		if whole > 0 {
			guideMix(&d[0], &c[0], &f0[0], &f1[0], whole, k, k0, k1, hi)
		}
		for x := whole; x < w; x++ {
			v := k*(int(c[x])<<4) + k0*int(f0[x]) + k1*int(f1[x])
			d[x] = uint16(max(0, min(hi, (v+1<<10)>>11)))
		}
	}
}

// pass is the box filter process.
func (s *SelfGuided) pass(src []uint16, ss, w, h, stride, pass int, p *SelfGuidedParams) {
	r := p.Radius[pass]
	size := 2*r + 1
	count := size * size
	t := count * count * p.Epsilon[pass]
	scale := (1<<20 + t/2) / t
	recip := (1<<12 + count/2) / count
	depth := p.BitDepth - 8
	roundSquares, roundSum := 1<<(2*depth)>>1, 1<<depth>>1

	// The sums of size samples of each row, for columns -1 to w.
	n := w + 2
	rows := h + 2 + 2*r
	s.sum, s.squares = room(s.sum, rows*stride), room(s.squares, rows*stride)
	for i := range rows {
		q := src[(i+2-r)*ss+2-r:][:n+2*r]
		sum, squares := s.sum[i*stride:][:stride], s.squares[i*stride:][:stride]
		switch {
		case !hasVectors:
			boxRowGo(sum[:n], squares[:n], q, size)
		case r == 1:
			boxRow3(&sum[0], &squares[0], &q[0], n)
		default:
			boxRow5(&sum[0], &squares[0], &q[0], n)
		}
	}
	// The weights of each sample, for rows -1 to h. In the first pass only
	// every other one has any.
	s.a, s.b = room(s.a, (h+2)*stride+8), room(s.b, (h+2)*stride+8) // vectors read past the last
	for i := 0; i < h+2; i += 2 - pass {
		a, b := s.a[i*stride:][:stride], s.b[i*stride:][:stride]
		sum, squares := s.sum[i*stride:][:(size-1)*stride+stride], s.squares[i*stride:][:(size-1)*stride+stride]
		switch {
		case !hasVectors:
			boxWeightsGo(a[:n], b, sum, squares, stride, size, count, scale, recip, depth, roundSquares, roundSum)
		case r == 1:
			boxWeights3(&a[0], &b[0], &sum[0], &squares[0], 4*stride, n, count, scale, recip, depth, roundSquares, roundSum)
		default:
			boxWeights5(&a[0], &b[0], &sum[0], &squares[0], 4*stride, n, count, scale, recip, depth, roundSquares, roundSum)
		}
	}
	s.out[pass] = room(s.out[pass], h*stride)
	for y := range h {
		out := s.out[pass][y*stride:][:stride]
		c := src[(y+3)*ss+3:][:w]
		switch {
		case !hasVectors:
			guideGo(out[:w], s.a[y*stride:], s.b[y*stride:], stride, c, pass, y)
		case pass == 1:
			guideAll(&out[0], &s.a[y*stride], &s.b[y*stride], 4*stride, &c[0], w)
		case y&1 == 0:
			guideTwo(&out[0], &s.a[y*stride], &s.b[y*stride], 4*stride, &c[0], w)
		default:
			guideOne(&out[0], &s.a[(y+1)*stride], &s.b[(y+1)*stride], 4*stride, &c[0], w)
		}
	}
}

func boxRowGo(sum, squares []int32, src []uint16, size int) {
	squares = squares[:len(sum)]
	for i := range sum {
		s, q := int32(0), int32(0)
		for _, x := range src[i:][:size] {
			s += int32(x)
			q += int32(x) * int32(x)
		}
		sum[i], squares[i] = s, q
	}
}

func boxWeightsGo(a, b, sum, squares []int32, stride, size, count, scale, recip, depth, roundSquares, roundSum int) {
	for i := range a {
		s, q := 0, 0
		for k := range size {
			s += int(sum[i+k*stride])
			q += int(squares[i+k*stride])
		}
		q = (q + roundSquares) >> (2 * depth)
		d := (s + roundSum) >> depth
		z := min(255, (uint64(max(0, q*count-d*d))*uint64(scale)+1<<19)>>20)
		w := (256*z + z/2) / (z + 1)
		switch z {
		case 0:
			w = 1
		case 255:
			w = 256
		}
		a[i] = int32(w)
		b[i] = int32((uint32(256-w)*uint32(s)*uint32(recip) + 1<<11) >> 12)
	}
}

func guideGo(dst, a, b []int32, stride int, src []uint16, pass, y int) {
	around := func(p []int32, i int) int32 {
		row := func(k, side, middle int32) int32 {
			q := p[int(k)*stride+i:]
			return side*(q[0]+q[2]) + middle*q[1]
		}
		switch {
		case pass == 1:
			return row(0, 3, 4) + row(1, 4, 4) + row(2, 3, 4)
		case y&1 == 0:
			return row(0, 5, 6) + row(2, 5, 6)
		}
		return row(1, 5, 6)
	}
	shift := 9
	if pass == 0 && y&1 != 0 {
		shift = 8
	}
	for i := range dst {
		dst[i] = (around(a, i)*int32(src[i]) + around(b, i) + 1<<shift>>1) >> shift
	}
}
