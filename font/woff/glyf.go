package woff

import (
	"encoding/binary"
)

// The WOFF2 glyf transform (WOFF 2.0 section 5.1), reversed as
// google/woff2's ReconstructGlyf does.

type glyfInfo struct {
	numGlyphs   int
	indexFormat int
	xMins       []int16
}

type point struct {
	x, y    int
	onCurve bool
}

const (
	flagOnCurve  = 1
	flagXShort   = 2
	flagYShort   = 4
	flagRepeat   = 8
	flagXSame    = 16
	flagYSame    = 32
	flagOverlap  = 64
	compArgWords = 1
	compScale    = 8
	compMore     = 32
	compXYScale  = 64
	compTwoByTwo = 128
	compInstr    = 256
)

func withSign(flag, base int) int {
	if flag&1 != 0 {
		return base
	}
	return -base
}

// tripletDecode reads n points' coordinates. It returns the bytes used.
func tripletDecode(flags, in []byte, pts []point) (int, bool) {
	x, y := 0, 0
	if len(pts) > len(in) {
		return 0, false
	}
	j := 0
	for i := range pts {
		flag := int(flags[i])
		on := flag>>7 == 0
		flag &= 0x7f
		var nb int
		switch {
		case flag < 84:
			nb = 1
		case flag < 120:
			nb = 2
		case flag < 124:
			nb = 3
		default:
			nb = 4
		}
		if j+nb > len(in) {
			return 0, false
		}
		var dx, dy int
		b := in[j:]
		switch {
		case flag < 10:
			dy = withSign(flag, (flag&14)<<7+int(b[0]))
		case flag < 20:
			dx = withSign(flag, ((flag-10)&14)<<7+int(b[0]))
		case flag < 84:
			b0 := flag - 20
			b1 := int(b[0])
			dx = withSign(flag, 1+(b0&0x30)+(b1>>4))
			dy = withSign(flag>>1, 1+((b0&0x0c)<<2)+(b1&0x0f))
		case flag < 120:
			b0 := flag - 84
			dx = withSign(flag, 1+((b0/12)<<8)+int(b[0]))
			dy = withSign(flag>>1, 1+(((b0%12)>>2)<<8)+int(b[1]))
		case flag < 124:
			b2 := int(b[1])
			dx = withSign(flag, int(b[0])<<4+b2>>4)
			dy = withSign(flag>>1, (b2&0x0f)<<8+int(b[2]))
		default:
			dx = withSign(flag, int(b[0])<<8+int(b[1]))
			dy = withSign(flag>>1, int(b[2])<<8+int(b[3]))
		}
		j += nb
		x += dx
		y += dy
		if x > 1<<30 || x < -(1<<30) || y > 1<<30 || y < -(1<<30) {
			return 0, false
		}
		pts[i] = point{x, y, on}
	}
	return j, true
}

func put16(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }

// storePoints appends flags and coordinates in the reference encoder's
// layout (repeat flags, short vectors).
func storePoints(dst []byte, pts []point, overlap bool) []byte {
	lastFlag, repeat := -1, 0
	lastX, lastY := 0, 0
	for i, p := range pts {
		flag := 0
		if p.onCurve {
			flag = flagOnCurve
		}
		if overlap && i == 0 {
			flag |= flagOverlap
		}
		dx, dy := p.x-lastX, p.y-lastY
		switch {
		case dx == 0:
			flag |= flagXSame
		case dx > -256 && dx < 256:
			flag |= flagXShort
			if dx > 0 {
				flag |= flagXSame
			}
		}
		switch {
		case dy == 0:
			flag |= flagYSame
		case dy > -256 && dy < 256:
			flag |= flagYShort
			if dy > 0 {
				flag |= flagYSame
			}
		}
		if flag == lastFlag && repeat != 255 {
			dst[len(dst)-1] |= flagRepeat
			repeat++
		} else {
			if repeat != 0 {
				dst = append(dst, byte(repeat))
			}
			dst = append(dst, byte(flag))
			repeat = 0
		}
		lastX, lastY, lastFlag = p.x, p.y, flag
	}
	if repeat != 0 {
		dst = append(dst, byte(repeat))
	}
	for _, coord := range [2]bool{true, false} {
		last := 0
		for _, p := range pts {
			v := p.y
			if coord {
				v = p.x
			}
			d := v - last
			switch {
			case d == 0:
			case d > -256 && d < 256:
				if d < 0 {
					d = -d
				}
				dst = append(dst, byte(d))
			default:
				dst = put16(dst, d)
			}
			last = v
		}
	}
	return dst
}

// compositeSize returns the length of one composite glyph's component
// records and whether it has instructions.
func compositeSize(r *reader) (int, bool) {
	start := r.off
	instr := false
	flags := compMore
	for flags&compMore != 0 {
		flags = int(r.u16())
		instr = instr || flags&compInstr != 0
		n := 2
		if flags&compArgWords != 0 {
			n += 4
		} else {
			n += 2
		}
		switch {
		case flags&compScale != 0:
			n += 2
		case flags&compXYScale != 0:
			n += 4
		case flags&compTwoByTwo != 0:
			n += 8
		}
		r.take(n)
		if r.bad {
			return 0, false
		}
	}
	return r.off - start, instr
}

func (w *writer) reconstructGlyf(src []byte, glyf, loca *table2, info *glyfInfo) error {
	r := &reader{b: src}
	r.u16() // reserved
	options := r.u16()
	info.numGlyphs = int(r.u16())
	info.indexFormat = int(r.u16())
	var streams [7]*reader
	off := 36
	for i := range streams {
		n := r.u32()
		if r.bad || off > len(src) || uint64(n) > uint64(len(src)-off) {
			return ErrCorrupt
		}
		streams[i] = &reader{b: src[off : off+int(n)]}
		off += int(n)
	}
	nContours, nPoints, flagS, glyphS, compS, bboxS, instrS := streams[0], streams[1], streams[2], streams[3], streams[4], streams[5], streams[6]
	var overlap []byte
	if options&1 != 0 {
		n := (info.numGlyphs + 7) >> 3
		if n > len(src)-off {
			return ErrCorrupt
		}
		overlap = src[off : off+n]
	}
	bboxBitmap := bboxS.take(((info.numGlyphs + 31) >> 5) << 2)
	if bboxS.bad {
		return ErrCorrupt
	}
	start := len(w.b)
	glyf.dstOff = start
	locaVals := make([]int, info.numGlyphs+1)
	info.xMins = make([]int16, info.numGlyphs)
	var buf []byte
	var pts []point
	var counts []int
	for i := 0; i < info.numGlyphs; i++ {
		buf = buf[:0]
		haveBBox := bboxBitmap[i>>3]&(0x80>>(i&7)) != 0
		nc := int(nContours.u16())
		if nContours.bad {
			return ErrCorrupt
		}
		switch {
		case nc == 0xffff:
			if !haveBBox {
				return ErrCorrupt
			}
			csize, instr := compositeSize(&reader{b: compS.b, off: compS.off})
			if csize == 0 {
				return ErrCorrupt
			}
			isize := 0
			if instr {
				isize = glyphS.u255()
			}
			buf = put16(buf, nc)
			buf = append(buf, bboxS.take(8)...)
			buf = append(buf, compS.take(csize)...)
			if instr {
				buf = put16(buf, isize)
				buf = append(buf, instrS.take(isize)...)
			}
			if bboxS.bad || compS.bad || glyphS.bad || instrS.bad {
				return ErrCorrupt
			}
		case nc > 0:
			counts = counts[:0]
			total := 0
			// The last contour end is a 16-bit value, so a glyph has at
			// most 65536 points; checking that while summing keeps the
			// sum from wrapping a 32-bit int and the point slice below
			// small (#274: it was sized before the check).
			const maxPoints = 1 << 16
			for j := 0; j < nc && total <= maxPoints; j++ {
				n := nPoints.u255()
				counts = append(counts, n)
				total += n
			}
			if nPoints.bad || total > len(flagS.b)-flagS.off || total > maxPoints {
				return ErrCorrupt
			}
			if cap(pts) < total {
				pts = make([]point, total)
			}
			pts = pts[:total]
			used, ok := tripletDecode(flagS.b[flagS.off:], glyphS.b[glyphS.off:], pts)
			if !ok {
				return ErrCorrupt
			}
			flagS.take(total)
			glyphS.take(used)
			isize := glyphS.u255()
			if glyphS.bad {
				return ErrCorrupt
			}
			buf = put16(buf, nc)
			if haveBBox {
				buf = append(buf, bboxS.take(8)...)
				if bboxS.bad {
					return ErrCorrupt
				}
			} else {
				xmin, ymin, xmax, ymax := 0, 0, 0, 0
				if total > 0 {
					xmin, xmax, ymin, ymax = pts[0].x, pts[0].x, pts[0].y, pts[0].y
				}
				for _, p := range pts {
					xmin, xmax = min(xmin, p.x), max(xmax, p.x)
					ymin, ymax = min(ymin, p.y), max(ymax, p.y)
				}
				buf = put16(put16(put16(put16(buf, xmin), ymin), xmax), ymax)
			}
			end := -1
			for _, c := range counts {
				end += c
				if end >= 65536 {
					return ErrCorrupt
				}
				buf = put16(buf, end)
			}
			buf = put16(buf, isize)
			buf = append(buf, instrS.take(isize)...)
			if instrS.bad {
				return ErrCorrupt
			}
			ov := overlap != nil && overlap[i>>3]&(0x80>>(i&7)) != 0
			buf = storePoints(buf, pts, ov)
		default:
			if haveBBox {
				return ErrCorrupt
			}
		}
		locaVals[i] = len(w.b) - start
		w.write(buf)
		w.pad()
		if w.err != nil {
			return w.err
		}
		glyf.csum += checksum(buf)
		if nc > 0 {
			info.xMins[i] = int16(binary.BigEndian.Uint16(buf[2:]))
		}
	}
	glyf.dstLen = len(w.b) - start
	locaVals[info.numGlyphs] = glyf.dstLen
	// loca
	var lb []byte
	for _, v := range locaVals {
		if info.indexFormat != 0 {
			lb = binary.BigEndian.AppendUint32(lb, uint32(v))
		} else {
			if v>>1 > 0xffff {
				return ErrCorrupt
			}
			lb = put16(lb, v>>1)
		}
	}
	if loca.origLen != int64(len(lb)) {
		return ErrCorrupt
	}
	loca.dstOff = w.write(lb)
	loca.dstLen = len(lb)
	loca.csum = checksum(lb)
	glyf.done = true
	return w.err
}
