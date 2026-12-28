package av1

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

// cdefOutside marks samples outside the frame. As a signed number it is
// below every sample, as an unsigned number above, so the largest and the
// smallest sample ignore it when compared that way.
const cdefOutside = 0x8000

const cdefPad = 2 // the filter reaches two samples in every direction

// cdefParams are the inputs of the filter kernel.
type cdefParams struct {
	pri, sec           int16 // strengths
	priShift, secShift int16 // damping shifts
	priTap0, priTap1   int16
	off                [6]int32 // offsets in samples: primary 0, 1, then secondary 0, 1 of each side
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
	if x0 < cdefPad || y0 < cdefPad || x0+w+cdefPad > maxX || y0+h+cdefPad > maxY {
		const ps = 16
		pad := s.cdef[:]
		for i := -cdefPad; i < h+cdefPad; i++ {
			d := pad[(i+cdefPad)*ps:][:w+2*cdefPad]
			for j := range d {
				x, y := x0+j-cdefPad, y0+i
				if x < 0 || y < 0 || x >= maxX || y >= maxY {
					d[j] = cdefOutside
				} else {
					d[j] = src[y*ss+x]
				}
			}
		}
		src, ss, pos = pad, ps, cdefPad*ps+cdefPad
	}
	p := &s.cdefP
	odd := (priStr >> uint(t.bitDepth-8)) & 1
	p.pri, p.sec = int16(priStr), int16(secStr)
	p.priShift = int16(max(0, damping-floorLog2(priStr)))
	p.secShift = int16(max(0, damping-floorLog2(secStr)))
	p.priTap0, p.priTap1 = int16(cdefPriTaps[odd][0]), int16(cdefPriTaps[odd][1])
	for i, d := range [3]int{dir, (dir + 2) & 7, (dir - 2) & 7} {
		for k := 0; k < 2; k++ {
			p.off[2*i+k] = cdefDirections[d][k][0]*int32(ss) + cdefDirections[d][k][1]
		}
	}
	cdefKernel(dp.pix[y0*dp.stride+x0:], dp.stride, src, pos, ss, w, h, p)
}

func cdefKernelGo(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *cdefParams) {
	pri, sec := int32(p.pri), int32(p.sec)
	ps, sh := uint(p.priShift)&15, uint(p.secShift)&15
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		at := pos + y*ss
		for j := range d {
			x := int32(src[at+j])
			mx, mn := int16(x), uint16(x)
			sum := int32(0)
			tap := int32(p.priTap0)
			// A strength of zero has no effect: the sum stays within the
			// range of the samples it is made of.
			first, last := 0, 6
			if pri == 0 {
				first = 2
			}
			if sec == 0 {
				last = 2
			}
			for k := first; k < last; k++ {
				str, shift := sec, sh
				switch k {
				case 0:
					str, shift = pri, ps
				case 1:
					str, shift, tap = pri, ps, int32(p.priTap1)
				case 2, 4:
					tap = 2
				default:
					tap = 1
				}
				o := int(p.off[k&7%6])
				for _, v := range [2]uint16{src[at+j+o], src[at+j-o]} {
					mx = max(mx, int16(v))
					mn = min(mn, v)
					diff := int32(v) - x
					m := diff >> 31
					a := (diff ^ m) - m
					a = min(a, max(0, str-a>>shift))
					sum += tap * ((a ^ m) - m)
				}
			}
			v := x + (8+sum+sum>>31)>>4
			d[j] = uint16(max(int32(mn), min(int32(mx), v)))
		}
	}
}
