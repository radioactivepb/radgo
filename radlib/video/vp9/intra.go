package vp9

// edge holds the samples around a block to predict: index edgeAt is that of
// the specification's index 0, and -1 is used too.
type edge [edgeAt + 64 + 2]uint16

const edgeAt = 16

// predictIntra is the intra prediction process (8.5.1) for the transform
// block at sample x, y of a plane.
func (b *builder) predictIntra(plane, x, y, tx int, haveLeft, haveAbove, notOnRight bool, mode uint8) {
	n := 4 << tx
	p := &b.pic.planes[plane]
	stride := p.stride
	sx, sy := b.planeSub(plane)
	at := y*stride + x
	dst := p.pix[at:]
	above, left := &b.above, &b.left
	a := above[edgeAt:]
	base := uint16(1) << (b.bitDepth - 1)
	if haveAbove {
		count := n
		if tx == tx4x4 && notOnRight {
			count = 8
		}
		row := p.pix[at-stride:][:min(count, b.miCols*8>>sx-x)]
		fill(a[copy(a, row):2*n], row[len(row)-1])
		if count == n {
			fill(a[n:2*n], a[n-1])
		}
		if haveLeft {
			above[edgeAt-1] = p.pix[at-stride-1]
		} else {
			above[edgeAt-1] = base + 1
		}
	} else {
		fill(above[edgeAt-1:edgeAt+2*n], base-1)
	}
	l := left[edgeAt:][:n]
	if haveLeft {
		have := min(n, b.miRows*8>>sy-y)
		for i := range l[:have] {
			l[i] = p.pix[at-1+i*stride]
		}
		fill(l[have:], l[have-1])
	} else {
		fill(l, base+1)
	}

	switch mode {
	case vPred:
		for i := range n {
			copy(dst[i*stride:][:n], a)
		}
	case hPred:
		for i, v := range l {
			fill(dst[i*stride:][:n], v)
		}
	case dcPred:
		b.predictDC(dst, stride, n, a, l, haveAbove, haveLeft)
	case tmPred:
		hi := int32(1)<<b.bitDepth - 1
		corner := int32(above[edgeAt-1])
		for i, v := range l {
			d := dst[i*stride:][:n]
			diff := int32(v) - corner
			for j, v := range a[:n] {
				d[j] = uint16(max(0, min(hi, int32(v)+diff)))
			}
		}
	default:
		predictDirection(dst, stride, n, above, left, mode)
	}
}

func fill(s []uint16, v uint16) {
	for i := range s {
		s[i] = v
	}
}

func (b *builder) predictDC(dst []uint16, stride, n int, a, l []uint16, haveAbove, haveLeft bool) {
	sum, count := 0, 0
	if haveAbove {
		for _, v := range a[:n] {
			sum += int(v)
		}
		count += n
	}
	if haveLeft {
		for _, v := range l[:n] {
			sum += int(v)
		}
		count += n
	}
	v := 1 << (b.bitDepth - 1)
	if count > 0 {
		v = (sum + count>>1) / count
	}
	for i := range n {
		fill(dst[i*stride:][:n], uint16(v))
	}
}

func avg2(a, b uint16) uint16    { return uint16((uint32(a) + uint32(b) + 1) >> 1) }
func avg3(a, b, c uint16) uint16 { return uint16((uint32(a) + 2*uint32(b) + uint32(c) + 2) >> 2) }

// predictDirection predicts with one of the directional modes. All of them
// put the same sequences of filtered edge samples into the rows, moved from
// row to row.
func predictDirection(dst []uint16, stride, n int, above, left *edge, mode uint8) {
	a, l := above[edgeAt:], left[edgeAt:]
	corner := above[edgeAt-1]
	var s1, s2 [96]uint16
	switch mode {
	case d45Pred:
		for i := range 2*n - 2 {
			s1[i] = avg3(a[i], a[i+1], a[i+2])
		}
		fill(s1[2*n-2:2*n], a[2*n-1])
		// The last sample has the last of the edge alone.
		for i := range n {
			copy(dst[i*stride:][:n], s1[i:])
		}
	case d63Pred:
		for i := range n + n/2 {
			s1[i] = avg2(a[i], a[i+1])
			s2[i] = avg3(a[i], a[i+1], a[i+2])
		}
		for i := 0; i < n; i += 2 {
			copy(dst[i*stride:][:n], s1[i/2:])
			copy(dst[(i+1)*stride:][:n], s2[i/2:])
		}
	case d207Pred:
		// Along a row the two sequences take turns.
		for i := range n - 1 {
			s1[2*i] = avg2(l[i], l[i+1])
			s1[2*i+1] = avg3(l[i], l[i+1], l[min(i+2, n-1)])
		}
		fill(s1[2*n-2:3*n], l[n-1])
		for i := range n {
			copy(dst[i*stride:][:n], s1[2*i:])
		}
	case d135Pred:
		// From the bottom of the left edge over the corner to the right.
		for i := range n - 2 {
			s1[i] = avg3(l[n-1-i], l[n-2-i], l[n-3-i])
		}
		s1[n-2] = avg3(l[1], l[0], corner)
		s1[n-1] = avg3(l[0], corner, a[0])
		s1[n] = avg3(corner, a[0], a[1])
		for i := 1; i < n-1; i++ {
			s1[n+i] = avg3(a[i-1], a[i], a[i+1])
		}
		for i := range n {
			copy(dst[i*stride:][:n], s1[n-1-i:])
		}
	case d117Pred:
		h := n / 2
		// Even rows, then odd ones, with the left edge before them.
		e, o := s1[:h+n], s2[:h+n]
		e[h] = avg2(corner, a[0])
		o[h] = avg3(l[0], corner, a[0])
		o[h+1] = avg3(corner, a[0], a[1])
		for j := 1; j < n; j++ {
			e[h+j] = avg2(a[j-1], a[j])
			if j >= 2 {
				o[h+j] = avg3(a[j-2], a[j-1], a[j])
			}
		}
		e[h-1] = avg3(corner, l[0], l[1])
		for i := 3; i < n; i++ {
			v := avg3(l[i-3], l[i-2], l[i-1])
			if i&1 == 0 {
				e[h-i/2] = v
			} else {
				o[h-i/2] = v
			}
		}
		for i := 0; i < n; i += 2 {
			copy(dst[i*stride:][:n], e[h-i/2:])
			copy(dst[(i+1)*stride:][:n], o[h-i/2:])
		}
	case d153Pred:
		// Each row begins two samples further left in the sequence.
		at := 2 * (n - 1)
		s1[at] = avg2(l[0], corner)
		s1[at+1] = avg3(l[0], corner, a[0])
		s1[at+2] = avg3(corner, a[0], a[1])
		for j := 3; j < n; j++ {
			s1[at+j] = avg3(a[j-3], a[j-2], a[j-1])
		}
		for i := 1; i < n; i++ {
			s1[at-2*i] = avg2(l[i-1], l[i])
			if i == 1 {
				s1[at-1] = avg3(corner, l[0], l[1])
			} else {
				s1[at-2*i+1] = avg3(l[i-2], l[i-1], l[i])
			}
		}
		for i := range n {
			copy(dst[i*stride:][:n], s1[at-2*i:])
		}
	}
}
