package mpeg4

// warp is the global motion of a picture (7.8). The place in the reference
// picture for column i and row j, with fractions of 1 << bits parts, is
// (origin + byX*i + byY*j) >> shift, for luma and for chroma.
type warp struct {
	bits         uint
	still        bool // the same vector everywhere
	luma, chroma affine
}

type affine struct {
	origin, byX, byY [2]int64
	shift            uint
}

func (a *affine) at(i, j int) (x, y int) {
	return int((a.origin[0] + a.byX[0]*int64(i) + a.byY[0]*int64(j)) >> a.shift),
		int((a.origin[1] + a.byX[1]*int64(i) + a.byY[1]*int64(j)) >> a.shift)
}

// divide64 is divide for larger numbers.
func divide64(a, b int64) int64 {
	if a < 0 {
		return -((-a + b/2) / b)
	}
	return (a + b/2) / b
}

func (w *warp) init(c *coded) {
	w.bits = uint(c.accuracy) + 1
	s := int64(1) << w.bits // the parts of a sample
	rest := 3 - uint(c.accuracy)
	r := int64(1) << rest // 16 / s
	width, height := int64(c.width), int64(c.height)
	// The corners of the picture and where they went. Each has the movement
	// of the first one added to its own, in halves of a sample.
	half := s / 2
	if c.encoder.ownTrajectory() {
		half = 1
	}
	var corner [3][2]int64
	for i := range corner {
		for k := range 2 {
			d := int64(c.trajectory[0][k])
			if i > 0 {
				d += int64(c.trajectory[i][k])
			}
			corner[i][k] = half * d
		}
	}
	corner[1][0] += s * width
	corner[2][1] += s * height
	first := corner[0]
	halve := func(v int64) int64 { return v>>1 | v&1 }

	w.luma = affine{origin: first, byX: [2]int64{s, 0}, byY: [2]int64{0, s}}
	w.chroma = affine{origin: [2]int64{halve(first[0]), halve(first[1])}, byX: w.luma.byX, byY: w.luma.byY}
	w.still = c.points < 2
	if c.points == 0 {
		w.luma.origin, w.chroma.origin = [2]int64{}, [2]int64{}
	}
	if w.still {
		return
	}
	// The picture is made larger, to sides that are powers of two, so that
	// the divisions by them become shifts. These are its corners then, in
	// parts of 16.
	powerOf := func(n int64) (bits uint) {
		for 1<<bits < n {
			bits++
		}
		return bits
	}
	alpha, beta := powerOf(width), powerOf(height)
	w2, h2 := int64(1)<<alpha, int64(1)<<beta
	right := [2]int64{
		16*w2 + divide64((width-w2)*r*first[0]+w2*(r*corner[1][0]-16*width), width),
		divide64((width-w2)*r*first[1]+w2*r*corner[1][1], width),
	}
	var byX, byY [2]int64
	for k := range 2 {
		byX[k] = right[k] - r*first[k]
	}
	shift := alpha + rest
	if c.points == 2 {
		byY = [2]int64{-byX[1], byX[0]}
	} else {
		low := [2]int64{
			divide64((height-h2)*r*first[0]+h2*r*corner[2][0], height),
			16*h2 + divide64((height-h2)*r*first[1]+h2*(r*corner[2][1]-16*height), height),
		}
		for k := range 2 {
			byY[k] = (low[k] - r*first[k]) << alpha
			byX[k] <<= beta
		}
		shift += beta
	}
	w.luma = affine{byX: byX, byY: byY, shift: shift}
	w.chroma = affine{shift: shift + 2}
	for k := range 2 {
		w.luma.origin[k] = first[k]<<shift + 1<<shift>>1
		w.chroma.byX[k], w.chroma.byY[k] = 4*byX[k], 4*byY[k]
		w.chroma.origin[k] = byX[k] + byY[k] + first[k]<<(shift+1) - 16<<(shift-rest) + 1<<(shift+1)
	}
}

// average returns the average vector of a macroblock, for those that are
// predicted from it.
func (w *warp) average(c *coded, mbX, mbY int) [2]int16 {
	truncated := c.encoder.ownTrajectory() && w.still
	units, limit := uint(1), 16<<c.fcode[0]
	if c.quarter {
		units = 2
	}
	var sum [2]int
	n := uint(0)
	if w.still {
		sum[0], sum[1] = int(w.luma.origin[0]), int(w.luma.origin[1])
	} else {
		n = 8
		for j := 16 * mbY; j < 16*mbY+16; j++ {
			for i := 16 * mbX; i < 16*mbX+16; i++ {
				x, y := w.luma.at(i, j)
				sum[0] += x - i<<w.bits
				sum[1] += y - j<<w.bits
			}
		}
	}
	var v [2]int16
	for k, t := range sum {
		t <<= units
		if truncated {
			t /= 1 << w.bits
		} else {
			t = int(divide64(int64(t), 1<<(w.bits+n)))
		}
		v[k] = int16(max(-limit, min(limit-1, t)))
	}
	return v
}

// predictGlobal predicts the macroblock with the motion of the picture.
func (s *state) predictGlobal() {
	w := &s.warp
	s.warped(0, 16, &w.luma)
	s.warped(1, 8, &w.chroma)
	s.warped(2, 8, &w.chroma)
}

func (s *state) warped(plane, n int, a *affine) {
	ref := s.refs[0]
	from := s.plane(ref.pic, plane)
	src, stride, width, height := from.samples, from.stride, from.width, from.height
	left, top := n*s.mbX, n*s.mbY
	bits := s.warp.bits
	lowest := 0
	for _, at := range [4][2]int{{left, top}, {left + n, top}, {left, top + n}, {left + n, top + n}} {
		_, y := a.at(at[0], at[1])
		lowest = max(lowest, min(height-1, y>>bits+1))
	}
	ref.job.Wait(&ref.rows, lowest/n+1)
	one := 1 << bits
	round := 1 << (2*bits - 1)
	if s.down {
		round--
	}
	for j := range n {
		dst := s.pic.planes[plane][(top+j)*stride+left:][:n]
		for i := range dst {
			x, y := a.at(left+i, top+j)
			fx, fy := x&(one-1), y&(one-1)
			x >>= bits
			y >>= bits
			x0, x1 := max(0, min(width-1, x)), max(0, min(width-1, x+1))
			up, low := src[max(0, min(height-1, y))*stride:][:width], src[max(0, min(height-1, y+1))*stride:][:width]
			dst[i] = uint8(((one-fy)*((one-fx)*int(up[x0])+fx*int(up[x1])) +
				fy*((one-fx)*int(low[x0])+fx*int(low[x1])) + round) >> (2 * bits))
		}
	}
}
