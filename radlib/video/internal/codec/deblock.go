package codec

// The deblocking filters of VP9 (section 8.8.5 of its specification) for 8
// samples along an edge. Their narrow filter is that of VP8 inside macroblocks;
// size 6 is the one of VP8 between them (section 15.3 of RFC 6386), for 8 bits
// only. AV1 (section 7.14.6) shares size 8 for luma and has three of its own:
//
//   - 5 is the narrow filter, for which only two samples on each side matter.
//   - 7 is for chroma: three samples matter, and a flat region gets 6 taps.
//   - 14 is size 8 with 13 taps where 7 samples on each side are flat.

// DeblockLimits are how strong an edge is filtered, and the constants of a
// bit depth, each 8 times for the vectors.
type DeblockLimits struct {
	limit, blimit, thresh [8]int16
	one                   [8]int16 // the largest difference in a flat region
	lo, hi, top           [8]int16 // of signed samples, and the largest sample
	three, four, eight    [8]int16 // numbers
}

// NewDeblockLimits returns the limits limit, blimit and thresh, which are for
// 8 bits, for a bit depth.
func NewDeblockLimits(limit, blimit, thresh, bitDepth int) (l DeblockLimits) {
	up := bitDepth - 8
	set := func(a *[8]int16, v int) {
		for i := range a {
			a[i] = int16(v)
		}
	}
	set(&l.limit, limit<<up)
	set(&l.blimit, blimit<<up)
	set(&l.thresh, thresh<<up)
	set(&l.one, 1<<up)
	set(&l.lo, -1<<(bitDepth-1))
	set(&l.hi, 1<<(bitDepth-1)-1)
	set(&l.top, 1<<bitDepth-1)
	set(&l.three, 3)
	set(&l.four, 4)
	set(&l.eight, 8)
	return
}

// Set gives one half of the 8 samples limits of its own, which are for the bit
// depth: half 0 are the first 4.
func (l *DeblockLimits) Set(half int, limit, blimit, thresh int16) {
	half *= 4
	*(*[4]int16)(l.limit[half:]) = [4]int16{limit, limit, limit, limit}
	*(*[4]int16)(l.blimit[half:]) = [4]int16{blimit, blimit, blimit, blimit}
	*(*[4]int16)(l.thresh[half:]) = [4]int16{thresh, thresh, thresh, thresh}
}

// Off leaves one half of the samples as they are.
func (l *DeblockLimits) Off(half int) { l.Set(half, 0, -1, 0) }

func abs32(x int32) int32 {
	m := x >> 31
	return (x ^ m) - m
}

// deblockGo filters n samples along an edge, up to 8; pix[pos] is the first after it,
// pix[pos-step] the one across, pix[pos+along] the next. size is 4, 8 or 16,
// the largest filter that may be used, or one of those above. It reads 4 samples
// to each side of the edge, 8 with size 16. With size 14 that is 7, or 8 across a
// vertical edge in vector code.
func deblockGo(pix []uint16, pos, step, along, size, n int, l *DeblockLimits) {
	one := int32(l.one[0])
	for i := 0; i < n; i, pos = i+1, pos+along {
		limit, blimit, thresh := int32(l.limit[i]), int32(l.blimit[i]), int32(l.thresh[i])
		p3, p2, p1, p0 := int32(pix[pos-4*step]), int32(pix[pos-3*step]), int32(pix[pos-2*step]), int32(pix[pos-step])
		q0, q1, q2, q3 := int32(pix[pos]), int32(pix[pos+step]), int32(pix[pos+2*step]), int32(pix[pos+3*step])
		dp, dq := abs32(p1-p0), abs32(q1-q0)
		if max(dp, dq) > limit || abs32(p0-q0)*2+abs32(p1-q1)>>1 > blimit ||
			size != 5 && max(abs32(p2-p1), abs32(q2-q1)) > limit ||
			size != 5 && size != 7 && max(abs32(p3-p2), abs32(q3-q2)) > limit {
			continue
		}
		if size == 6 && dp <= thresh && dq <= thresh {
			lo, hi, top := int32(l.lo[0]), int32(l.hi[0]), int32(l.top[0])
			f := max(lo, min(hi, p1-q1))
			f = max(lo, min(hi, f+3*(q0-p0)))
			for i, v := range [3][2]int32{{p0, q0}, {p1, q1}, {p2, q2}} {
				a := (f*int32(27-9*i) + 63) >> 7
				pix[pos-(i+1)*step] = uint16(max(0, min(top, v[0]+a)))
				pix[pos+i*step] = uint16(max(0, min(top, v[1]-a)))
			}
			continue
		}
		if size <= 6 || max(dp, dq, abs32(p2-p0), abs32(q2-q0)) > one ||
			size != 7 && max(abs32(p3-p0), abs32(q3-q0)) > one {
			// The narrow filter.
			lo, hi, top := int32(l.lo[0]), int32(l.hi[0]), int32(l.top[0])
			hev := dp > thresh || dq > thresh
			f := int32(0)
			if hev {
				f = max(lo, min(hi, p1-q1))
			}
			f = max(lo, min(hi, f+3*(q0-p0)))
			f1, f2 := min(hi, f+4)>>3, min(hi, f+3)>>3
			pix[pos] = uint16(max(0, min(top, q0-f1)))
			pix[pos-step] = uint16(max(0, min(top, p0+f2)))
			if !hev {
				f = (f1 + 1) >> 1
				pix[pos+step] = uint16(max(0, min(top, q1-f)))
				pix[pos-2*step] = uint16(max(0, min(top, p1+f)))
			}
			continue
		}
		if size == 7 {
			pix[pos-2*step] = uint16((p2*3 + p1*2 + p0*2 + q0 + 4) >> 3)
			pix[pos-step] = uint16((p2 + p1*2 + p0*2 + q0*2 + q1 + 4) >> 3)
			pix[pos] = uint16((p1 + p0*2 + q0*2 + q1*2 + q2 + 4) >> 3)
			pix[pos+step] = uint16((p0 + q0*2 + q1*2 + q2*3 + 4) >> 3)
			continue
		}
		// In the wide filters each step moves the window of the sum by one
		// sample.
		if size == 14 {
			q4, q5, q6 := int32(pix[pos+4*step]), int32(pix[pos+5*step]), int32(pix[pos+6*step])
			p4, p5, p6 := int32(pix[pos-5*step]), int32(pix[pos-6*step]), int32(pix[pos-7*step])
			if abs32(p6-p0) <= one && abs32(q6-q0) <= one && abs32(p5-p0) <= one &&
				abs32(q5-q0) <= one && abs32(p4-p0) <= one && abs32(q4-q0) <= one {
				// Each step moves the window of the sum by one sample.
				s := p6*7 + p5*2 + p4*2 + p3 + p2 + p1 + p0 + q0 + 8
				pix[pos-6*step] = uint16(s >> 4)
				s += p3 + q1 - p6*2
				pix[pos-5*step] = uint16(s >> 4)
				s += p2 + q2 - p6 - p5
				pix[pos-4*step] = uint16(s >> 4)
				s += p1 + q3 - p6 - p4
				pix[pos-3*step] = uint16(s >> 4)
				s += p0 + q4 - p6 - p3
				pix[pos-2*step] = uint16(s >> 4)
				s += q0 + q5 - p6 - p2
				pix[pos-step] = uint16(s >> 4)
				s += q1 + q6 - p6 - p1
				pix[pos] = uint16(s >> 4)
				s += q2 + q6 - p5 - p0
				pix[pos+step] = uint16(s >> 4)
				s += q3 + q6 - p4 - q0
				pix[pos+2*step] = uint16(s >> 4)
				s += q4 + q6 - p3 - q1
				pix[pos+3*step] = uint16(s >> 4)
				s += q5 + q6 - p2 - q2
				pix[pos+4*step] = uint16(s >> 4)
				s += q6*2 - p1 - q3
				pix[pos+5*step] = uint16(s >> 4)
				continue
			}
		}
		if size == 16 {
			p7, p6, p5, p4 := int32(pix[pos-8*step]), int32(pix[pos-7*step]), int32(pix[pos-6*step]), int32(pix[pos-5*step])
			q4, q5, q6, q7 := int32(pix[pos+4*step]), int32(pix[pos+5*step]), int32(pix[pos+6*step]), int32(pix[pos+7*step])
			if max(abs32(p7-p0), abs32(p6-p0), abs32(p5-p0), abs32(p4-p0),
				abs32(q4-q0), abs32(q5-q0), abs32(q6-q0), abs32(q7-q0)) <= one {
				s := p7*7 + p6*2 + p5 + p4 + p3 + p2 + p1 + p0 + q0 + 8
				pix[pos-7*step] = uint16(s >> 4)
				s += p5 + q1 - p7 - p6
				pix[pos-6*step] = uint16(s >> 4)
				s += p4 + q2 - p7 - p5
				pix[pos-5*step] = uint16(s >> 4)
				s += p3 + q3 - p7 - p4
				pix[pos-4*step] = uint16(s >> 4)
				s += p2 + q4 - p7 - p3
				pix[pos-3*step] = uint16(s >> 4)
				s += p1 + q5 - p7 - p2
				pix[pos-2*step] = uint16(s >> 4)
				s += p0 + q6 - p7 - p1
				pix[pos-step] = uint16(s >> 4)
				s += q0 + q7 - p7 - p0
				pix[pos] = uint16(s >> 4)
				s += q1 + q7 - p6 - q0
				pix[pos+step] = uint16(s >> 4)
				s += q2 + q7 - p5 - q1
				pix[pos+2*step] = uint16(s >> 4)
				s += q3 + q7 - p4 - q2
				pix[pos+3*step] = uint16(s >> 4)
				s += q4 + q7 - p3 - q3
				pix[pos+4*step] = uint16(s >> 4)
				s += q5 + q7 - p2 - q4
				pix[pos+5*step] = uint16(s >> 4)
				s += q6 + q7 - p1 - q5
				pix[pos+6*step] = uint16(s >> 4)
				continue
			}
		}
		s := p3*3 + p2*2 + p1 + p0 + q0 + 4
		pix[pos-3*step] = uint16(s >> 3)
		s += p1 + q1 - p3 - p2
		pix[pos-2*step] = uint16(s >> 3)
		s += p0 + q2 - p3 - p1
		pix[pos-step] = uint16(s >> 3)
		s += q0 + q3 - p3 - p0
		pix[pos] = uint16(s >> 3)
		s += q1 + q3 - p2 - q0
		pix[pos+step] = uint16(s >> 3)
		s += q2 + q3 - p1 - q1
		pix[pos+2*step] = uint16(s >> 3)
	}
}
