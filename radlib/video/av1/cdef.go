package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The constrained directional enhancement filter, CDEF (7.15).

// cdefRows filters the luma rows of the 64x64 blocks in block row sb64 from
// CurrFrame into out.
func (t *frameState) cdefRows(out *picture, sb64 int, s *filterScratch) {
	r0, r1 := sb64*16, min(sb64*16+16, t.miRows)
	for plane := 0; plane < t.numPlanes; plane++ {
		_, subY := t.planeSub(plane)
		src, dst := &t.frame.planes[plane], &out.planes[plane]
		copy(dst.pix[(r0*4>>subY)*dst.stride:(r1*4>>subY)*dst.stride], src.pix[(r0*4>>subY)*src.stride:])
	}
	for r := r0; r < r1; r += 2 {
		skips := t.skips[r*t.miCols:][:2*t.miCols]
		for c := 0; c < t.miCols; c += 2 {
			idx := int(t.cdefIdx[(r>>4)*t.cdefStride+(c>>4)])
			if idx == -1 {
				c |= 14 // to the next 64x64 block
				continue
			}
			if skips[c] && skips[c+1] && skips[t.miCols+c] && skips[t.miCols+c+1] {
				continue
			}
			t.cdefBlock(out, r, c, idx, s)
		}
	}
}

func (t *frameState) cdefBlock(out *picture, r, c, idx int, s *filterScratch) {
	h := t.fh
	coeffShift := uint(t.bitDepth - 8)
	priStr := h.cdefYPri[idx] << coeffShift
	secStr := h.cdefYSec[idx] << coeffShift
	uvPri, uvSec := 0, 0
	if t.numPlanes > 1 {
		uvPri = h.cdefUVPri[idx] << coeffShift
		uvSec = h.cdefUVSec[idx] << coeffShift
	}
	yDir, variance := 0, 0
	if priStr != 0 || uvPri != 0 {
		pb := &t.frame.planes[0]
		yDir, variance = cdefDirection(pb.pix[r*miSize*pb.stride+c*miSize:], pb.stride, coeffShift)
	}
	dir := 0
	if priStr != 0 {
		dir = yDir
		varStr := 0
		if variance>>6 != 0 {
			varStr = min(floorLog2(variance>>6), 12)
		}
		if variance != 0 {
			priStr = (priStr*(4+varStr) + 8) >> 4
		} else {
			priStr = 0
		}
	}
	damping := h.cdefDamping + int(coeffShift)
	t.cdefFilter(out, 0, r, c, priStr, secStr, damping, dir, s)
	if uvPri|uvSec == 0 {
		return
	}
	dir = 0
	if uvPri != 0 {
		dir = int(cdefUvDir[t.subX][t.subY][yDir])
	}
	t.cdefFilter(out, 1, r, c, uvPri, uvSec, damping-1, dir, s)
	t.cdefFilter(out, 2, r, c, uvPri, uvSec, damping-1, dir, s)
}

// cdefDirection is the CDEF direction process (7.15.2) for the 8x8 block
// that pix starts with.
func cdefDirection(pix []uint16, stride int, sh uint) (int, int) {
	var cost [8]int32
	var p0, p4 [16]int32
	var p1, p3, p5, p7 [16]int32
	var p2, p6 [8]int32
	sh &= 15
	for i := 0; i < 8; i++ {
		row := pix[i*stride:][:8]
		var sum int32
		for j, v := range row {
			x := int32(v>>sh) - 128
			sum += x
			p0[(i+j)&15] += x
			p1[(i+j/2)&15] += x
			p3[(3+i-j/2)&15] += x
			p4[(7+i-j)&15] += x
			p5[(3-i/2+j)&15] += x
			p6[j&7] += x
			p7[(i/2+j)&15] += x
		}
		p2[i] = sum
	}
	for i := 0; i < 8; i++ {
		cost[2] += p2[i] * p2[i]
		cost[6] += p6[i] * p6[i]
	}
	cost[2] *= divTable[8]
	cost[6] *= divTable[8]
	for i := 0; i < 7; i++ {
		cost[0] += (p0[i]*p0[i] + p0[14-i]*p0[14-i]) * divTable[i+1]
		cost[4] += (p4[i]*p4[i] + p4[14-i]*p4[14-i]) * divTable[i+1]
	}
	cost[0] += p0[7] * p0[7] * divTable[8]
	cost[4] += p4[7] * p4[7] * divTable[8]
	for n, p := range [4]*[16]int32{&p1, &p3, &p5, &p7} {
		c := int32(0)
		for j := 0; j < 5; j++ {
			c += p[3+j] * p[3+j]
		}
		c *= divTable[8]
		for j := 0; j < 3; j++ {
			c += (p[j]*p[j] + p[10-j]*p[10-j]) * divTable[2*j+2]
		}
		cost[2*n+1] = c
	}
	bestCost, yDir := int32(0), 0
	for i, c := range cost {
		if c > bestCost {
			bestCost, yDir = c, i
		}
	}
	return yDir, int(bestCost-cost[(yDir+4)&7]) >> 10
}

// cdefFilter is the CDEF filter process (7.15.3) for one 8x8 luma block.
func (t *frameState) cdefFilter(out *picture, plane, r, c, priStr, secStr, damping, dir int, s *filterScratch) {
	if priStr|secStr == 0 {
		return // the copy in out stays
	}
	subX, subY := t.planeSub(plane)
	x0 := (c * miSize) >> subX
	y0 := (r * miSize) >> subY
	w := 8 >> subX
	h := 8 >> subY
	sp := &t.frame.planes[plane]
	dp := &out.planes[plane]
	src, ss := sp.pix, sp.stride
	pos := y0*ss + x0
	// is_inside_filter_region covers the whole frame.
	maxY := t.miRows * miSize >> subY
	maxX := t.miCols * miSize >> subX
	if x0 < codec.CdefPad || y0 < codec.CdefPad || x0+w+codec.CdefPad > maxX || y0+h+codec.CdefPad > maxY {
		const ps = 16
		pad := s.cdef[:]
		for i := -codec.CdefPad; i < h+codec.CdefPad; i++ {
			d := pad[(i+codec.CdefPad)*ps:][:w+2*codec.CdefPad]
			for j := range d {
				x, y := x0+j-codec.CdefPad, y0+i
				if x < 0 || y < 0 || x >= maxX || y >= maxY {
					d[j] = codec.CdefOutside
				} else {
					d[j] = src[y*ss+x]
				}
			}
		}
		src, ss, pos = pad, ps, codec.CdefPad*ps+codec.CdefPad
	}
	p := &s.cdefP
	odd := (priStr >> uint(t.bitDepth-8)) & 1
	p.Pri, p.Sec = int16(priStr), int16(secStr)
	p.PriShift = int16(max(0, damping-floorLog2(priStr)))
	p.SecShift = int16(max(0, damping-floorLog2(secStr)))
	p.PriTap0, p.PriTap1 = int16(cdefPriTaps[odd][0]), int16(cdefPriTaps[odd][1])
	for i, d := range [3]int{dir, (dir + 2) & 7, (dir - 2) & 7} {
		for k := 0; k < 2; k++ {
			p.Off[2*i+k] = cdefDirections[d][k][0]*int32(ss) + cdefDirections[d][k][1]
		}
	}
	codec.Cdef(dp.pix[y0*dp.stride+x0:], dp.stride, src, pos, ss, w, h, p)
}
