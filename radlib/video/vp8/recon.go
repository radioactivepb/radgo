package vp8

import (
	"math/bits"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// builder is the second step of decoding: it predicts the samples and adds
// the residuals.
type builder struct {
	*frame
	rows   [32 * 24]uint16 // between the two filters
	around [aroundStride * 24]uint16
}

func (f *frame) getBuilder() *builder {
	b := take(&f.d.pools, &f.d.pools.builders)
	b.frame = f
	return b
}

func (f *frame) putBuilder(b *builder) {
	b.frame = nil
	give(&f.d.pools, &f.d.pools.builders, b)
}

// rebuildRow rebuilds a row of macroblocks. Intra prediction needs the row
// above up to the macroblock to the right.
func (b *builder) rebuildRow(r *mbRow) {
	row := r.row
	mbs := b.mbs[b.mb(0, row):][:b.mbCols]
	coefs := r.coefs
	y, u, v := &b.pic.planes[0], &b.pic.planes[1], &b.pic.planes[2]
	for col := range mbs {
		m := &mbs[col]
		set := r.blocks[col]
		at := y.at(16*col, 16*row)
		atUV := u.at(8*col, 8*row)
		if m.ref == intraFrame {
			if row > 0 {
				b.job.Wait(&b.progress[row-1], min(col+2, b.mbCols))
			}
			if m.mode == bPred {
				coefs = b.rebuildBlocks(y, at, &b.blockModes[b.mb(col, row)], set, coefs)
				set.some &^= 1<<16 - 1
			} else {
				predictSquare(y, at, 16, m.mode, row > 0, col > 0)
			}
			predictSquare(u, atUV, 8, m.uvMode, row > 0, col > 0)
			predictSquare(v, atUV, 8, m.uvMode, row > 0, col > 0)
		} else {
			b.predictInter(m, col, row)
		}
		for some := set.some; some != 0; some &= some - 1 {
			i := bits.TrailingZeros32(some)
			p, pos := y, at+i>>2*4*y.stride+i&3*4
			if i >= 16 {
				p, pos = u, atUV+i>>1&1*4*u.stride+i&1*4
				if i >= 20 {
					p = v
				}
			}
			coefs = addResidual(p, pos, set.more>>i&1 != 0, coefs)
		}
		if col == b.mbCols-1 {
			// What is above to the right of the last macroblock of the next
			// row.
			last := at + 15*y.stride + 16
			fill(y.pix[last:][:4], y.pix[last-1])
		}
		if col&3 == 3 || col == b.mbCols-1 {
			b.job.Done(&b.progress[row], col+1)
		}
	}
}

func fill(s []uint16, v uint16) {
	for i := range s {
		s[i] = v
	}
}

// rebuildBlocks predicts the 16 blocks of a macroblock from each other.
func (b *builder) rebuildBlocks(y *plane, at int, modes *[16]uint8, set blockSet, coefs []int16) []int16 {
	stride := y.stride
	right := (*[4]uint16)(y.pix[at-stride+16:]) // above the next macroblock
	for i, mode := range modes {
		pos := at + i>>2*4*stride + i&3*4
		// The edge: from the bottom left up to the corner, then to the
		// right.
		var e [13]uint16
		e[0], e[1], e[2], e[3] = y.pix[pos+3*stride-1], y.pix[pos+2*stride-1], y.pix[pos+stride-1], y.pix[pos-1]
		copy(e[4:], y.pix[pos-stride-1:][:9])
		if i&3 == 3 {
			copy(e[9:], right[:])
		}
		predictBlock(y.pix[pos:], stride, mode, &e)
		if set.some>>i&1 != 0 {
			coefs = addResidual(y, pos, set.more>>i&1 != 0, coefs)
		}
	}
	return coefs
}

// idct4 is the inverse transform of the 4 numbers of t that are step apart
// (section 14.3).
func idct4(t []int32, step int) {
	c0, c1, c2, c3 := t[0], t[step], t[2*step], t[3*step]
	a, b := c0+c2, c0-c2
	s := c1*35468>>16 - (c3 + c3*20091>>16)
	d := c1 + c1*20091>>16 + c3*35468>>16
	t[0], t[step], t[2*step], t[3*step] = a+d, b+s, b-s, a-d
}

// addResidual adds the inverse transform (section 14.4) of the first of coefs
// to a block, and returns the coefficients that follow.
func addResidual(p *plane, at int, more bool, coefs []int16) []int16 {
	pix, stride := p.pix[at:], p.stride
	if !more {
		codec.AddDC(pix, stride, 4, (int32(coefs[0])+4)>>3)
		return coefs[1:]
	}
	c := (*[16]int16)(coefs)
	if codec.HaveTransforms {
		codec.VP8Residual(pix, stride, c)
		return coefs[16:]
	}
	residual(pix, stride, c)
	return coefs[16:]
}

// residual is codec.VP8Residual in Go.
func residual(pix []uint16, stride int, c *[16]int16) {
	var t [16]int32
	for i, v := range c {
		t[i] = int32(v)
	}
	for i := range 4 {
		idct4(t[i:], 4)
	}
	for i := range 4 {
		idct4(t[4*i:], 1)
		q := (*[4]uint16)(pix[i*stride:])
		for x := range q {
			q[x] = clip(int32(q[x]) + (t[4*i+x]+4)>>3)
		}
	}
}

func clip(v int32) uint16 { return uint16(max(0, min(255, v))) }

// aroundStride is the length of the rows of builder.around.
const aroundStride = 32

// predictInter predicts a macroblock from a reference frame (section 18).
func (b *builder) predictInter(m *mbInfo, col, row int) {
	ref := b.refs[m.ref&3].pic
	x, y := 16*col, 16*row
	if m.mode != splitMV {
		b.predictPart(ref, 0, x, y, 16, m.mv, 2)
		v := b.chromaVector(m.mv)
		b.predictPart(ref, 1, x/2, y/2, 8, v, 3)
		b.predictPart(ref, 2, x/2, y/2, 8, v, 3)
		return
	}
	mvs := &b.vectors[b.mb(col, row)]
	if m.split < 3 {
		for i := range 4 {
			b.predictPart(ref, 0, x+i&1*8, y+i>>1*8, 8, mvs[i>>1*8+i&1*2], 2)
		}
	} else {
		for i, v := range mvs {
			b.predictPart(ref, 0, x+i&3*4, y+i>>2*4, 4, v, 2)
		}
	}
	for i := range 4 {
		// The average of the four vectors there, away from zero.
		at := i>>1*8 + i&1*2
		p, q, r, s := mvs[at], mvs[at+1], mvs[at+4], mvs[at+5]
		average := func(sum int) int16 {
			if sum < 0 {
				return int16((sum - 2) / 4)
			}
			return int16((sum + 2) / 4)
		}
		v := b.chromaVector(mv{
			average(int(p.x) + int(q.x) + int(r.x) + int(s.x)),
			average(int(p.y) + int(q.y) + int(r.y) + int(s.y)),
		})
		b.predictPart(ref, 1, x/2+i&1*4, y/2+i>>1*4, 4, v, 3)
		b.predictPart(ref, 2, x/2+i&1*4, y/2+i>>1*4, 4, v, 3)
	}
}

// chromaVector is the vector for U and V, in eighths of a sample. In version 3
// it has no fraction.
func (b *builder) chromaVector(v mv) mv {
	if b.hdr.version == 3 {
		v.x &^= 7
		v.y &^= 7
	}
	return v
}

// predictPart predicts a square of samples of a plane. The vector has
// fractions of the given number of bits.
func (b *builder) predictPart(ref *picture, plane, x, y, size int, v mv, fraction int) {
	d, s := &b.pic.planes[plane], &ref.planes[plane]
	dst, ds := d.pix[d.at(x, y):], d.stride
	x += int(v.x) >> fraction
	y += int(v.y) >> fraction
	mask := 1<<fraction - 1
	fx, fy := int(v.x)&mask<<(3-fraction), int(v.y)&mask<<(3-fraction)

	src, ss := s.pix, s.stride
	var at int // of the sample three to the left and three up
	if x < 3 || y < 3 || x+size+4 > s.w || y+size+4 > s.h {
		b.copyClamped(s, x-3, y-3, size+7)
		src, ss, at = b.around[:], aroundStride, 0
	} else {
		at = s.at(x-3, y-3)
	}
	filters := &sixTap
	if b.hdr.version != 0 {
		filters = &bilinear
	}
	switch {
	case fx == 0 && fy == 0:
		src = src[at+3*ss+3:]
		for i := range size {
			copy(dst[i*ds:][:size], src[i*ss:])
		}
	case fy == 0:
		codec.FilterH(dst, ds, src[at+3*ss:], ss, size, size, &filters[fx], 64, 7, 0, 255)
	case fx == 0:
		codec.FilterV(dst, ds, src[at+3:], ss, size, size, &filters[fy], 64, 7, 0, 255)
	default:
		// The outer two of the eight taps are zero, so their rows can be
		// anything.
		codec.FilterH(b.rows[32:], 32, src[at+ss:], ss, size, size+5, &filters[fx], 64, 7, 0, 255)
		codec.FilterV(dst, ds, b.rows[:], 32, size, size, &filters[fy], 64, 7, 0, 255)
	}
}

// copyClamped copies a square of samples of a plane to b.around. Outside the
// plane its samples at the edge go on.
func (b *builder) copyClamped(p *plane, x, y, size int) {
	left := min(size, max(0, -x))
	right := min(size, max(0, x+size-p.w))
	for i := range size {
		row := p.pix[p.at(0, max(0, min(p.h-1, y+i))):][:p.w]
		d := b.around[i*aroundStride:][:size]
		fill(d[:left], row[0])
		if left < size-right {
			copy(d[left:size-right], row[x+left:])
		}
		fill(d[size-right:], row[p.w-1])
	}
}
