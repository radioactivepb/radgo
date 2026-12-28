package webp

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/internal/vp8data"
)

// VP8 lossy key frames (RFC 6386). The decoder follows libwebp's
// arithmetic exactly, so output matches libwebp (and so Chrome) bit for bit.

var (
	errVP8    = errors.New("webp: invalid VP8 lossy data")
	errVP8EOF = errors.New("webp: truncated VP8 lossy data")
)

// boolDec is the VP8 boolean entropy decoder, in libwebp's formulation.
type boolDec struct {
	data  []byte
	pos   int
	value uint64
	rng   uint32 // range - 1
	bits  int    // number of valid bits left beyond the 8-bit window
	eof   bool
}

func (b *boolDec) init(data []byte) {
	*b = boolDec{data: data, rng: 255 - 1, bits: -8}
}

func (b *boolDec) load() {
	if len(b.data)-b.pos >= 8 {
		v := binary.BigEndian.Uint64(b.data[b.pos:]) >> 8
		b.pos += 7
		b.value = b.value<<56 | v
		b.bits += 56
		return
	}
	if b.pos < len(b.data) {
		b.bits += 8
		b.value = b.value<<8 | uint64(b.data[b.pos])
		b.pos++
	} else if !b.eof {
		b.value <<= 8
		b.bits += 8
		b.eof = true
	} else {
		b.bits = 0
	}
}

func (b *boolDec) bit(prob uint8) int {
	rng := b.rng
	if b.bits < 0 {
		b.load()
	}
	pos := uint(b.bits)
	split := (rng * uint32(prob)) >> 8
	value := uint32(b.value >> pos)
	bit := 0
	if value > split {
		rng -= split
		b.value -= uint64(split+1) << pos
		bit = 1
	} else {
		rng = split + 1
	}
	shift := 7 ^ (bits.Len32(rng) - 1)
	rng <<= uint(shift)
	b.bits -= shift
	b.rng = rng - 1
	return bit
}

func (b *boolDec) signed(v int) int {
	if b.bits < 0 {
		b.load()
	}
	pos := uint(b.bits)
	split := b.rng >> 1
	value := uint32(b.value >> pos)
	mask := int32(split-value) >> 31 // -1 or 0
	b.bits--
	b.rng += uint32(mask)
	b.rng |= 1
	b.value -= uint64((split+1)&uint32(mask)) << pos
	return (v ^ int(mask)) - int(mask)
}

func (b *boolDec) value8(n int) int {
	v := 0
	for n > 0 {
		n--
		v |= b.bit(0x80) << uint(n)
	}
	return v
}

func (b *boolDec) signedValue(n int) int {
	v := b.value8(n)
	if b.bit(0x80) == 1 {
		return -v
	}
	return v
}

// Intra prediction modes, in libwebp's numbering (which the bmodes
// probability table uses).
const (
	bDC = iota
	bTM
	bVE
	bHE
	bRD
	bVR
	bLD
	bVL
	bHD
	bHU
	numBModes
	bDCNoTop     = numBModes
	bDCNoLeft    = numBModes + 1
	bDCNoTopLeft = numBModes + 2
)

var kBands = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}
var kZigzag = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}

var (
	kCat3 = []uint8{173, 148, 140}
	kCat4 = []uint8{176, 155, 140, 135}
	kCat5 = []uint8{180, 157, 141, 134, 130}
	kCat6 = []uint8{254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129}
)
var kCat3456 = [4][]uint8{kCat3, kCat4, kCat5, kCat6}

type probArray = [11]uint8
type bandProbs = [3]probArray

type quantMatrix struct {
	y1, y2, uv [2]int
}

type filterInfo struct {
	limit, ilevel, hevThresh uint8
	inner                    bool
}

type mbInfo struct{ nz, nzDC uint8 }

// Work buffer layout (as in libwebp): 32-byte rows, Y with a 1-row,
// 8-column margin, then U and V side by side.
const (
	bps    = 32
	yOff   = bps*1 + 8
	uOff   = yOff + bps*16 + bps
	vOff   = uOff + 16
	yuvLen = bps*17 + bps*9
)

type vp8Decoder struct {
	br    boolDec
	parts [8]boolDec
	nPart int

	width, height int
	mbW, mbH      int

	// segment header
	useSegment, updateMap, absDelta bool
	segQuant, segFilter             [4]int
	segProbs                        [3]uint8

	// filter header
	simple                bool
	level, sharpness      int
	useLFDelta            bool
	refLFDelta, modeDelta [4]int
	filterType            int // 0 off, 1 simple, 2 complex

	dqm       [4]quantMatrix
	bands     [4][8]bandProbs
	useSkip   bool
	skipProb  uint8
	fstrength [4][2]filterInfo

	intraT []uint8 // 4 per MB column
	intraL [4]uint8
	mbInfo []mbInfo // index 0 is the left neighbour, 1.. are columns
	yuvT   []uint8  // top samples per MB column: 16 Y + 8 U + 8 V

	finfo []filterInfo // per MB, for the loop filter

	ybuf, ubuf, vbuf []uint8
	ystride, uvs     int
}

// vp8Frame is a decoded frame: planes padded to whole macroblocks.
type vp8Frame struct {
	w, h         int
	y, u, v      []uint8
	ystride, uvs int
}

func vp8Size(data []byte) (w, h int, err error) {
	if len(data) < 10 {
		return 0, 0, errVP8EOF
	}
	bits := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
	if bits&1 != 0 || (bits>>1)&7 > 3 || (bits>>4)&1 == 0 {
		return 0, 0, errVP8
	}
	if data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
		return 0, 0, errVP8
	}
	w = int(binary.LittleEndian.Uint16(data[6:]) & 0x3fff)
	h = int(binary.LittleEndian.Uint16(data[8:]) & 0x3fff)
	if w == 0 || h == 0 {
		return 0, 0, errVP8
	}
	return w, h, nil
}

func decodeVP8(data []byte, maxPixels int) (*vp8Frame, error) {
	w, h, err := vp8Size(data)
	if err != nil {
		return nil, err
	}
	if maxPixels > 0 && w*h > maxPixels {
		return nil, errTooBig
	}
	d := &vp8Decoder{width: w, height: h}
	d.mbW, d.mbH = (w+15)>>4, (h+15)>>4
	bits := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
	partLen := int(bits >> 5)
	buf := data[10:]
	if partLen > len(buf) {
		return nil, errVP8EOF
	}
	d.br.init(buf[:partLen])
	buf = buf[partLen:]
	br := &d.br
	br.bit(0x80) // colorspace
	br.bit(0x80) // clamp type
	d.parseSegmentHeader()
	d.parseFilterHeader()
	if err := d.parsePartitions(buf); err != nil {
		return nil, err
	}
	d.parseQuant()
	br.bit(0x80) // update_proba, ignored
	d.parseProba()
	if br.eof {
		return nil, errVP8EOF
	}
	// Every macroblock codes its i16/i4 flag (probability 145) and its
	// chroma mode flag (142) in the first partition, which narrows the
	// range by more than 1.6 bits whichever way they go. A partition with
	// fewer bits than macroblocks reaches its end before the last one, so
	// refuse it before allocating the planes from the header's size.
	if d.mbW*d.mbH > 8*partLen+16 {
		return nil, errVP8EOF
	}
	return d.decodeFrame()
}

func (d *vp8Decoder) parseSegmentHeader() {
	br := &d.br
	d.absDelta = true
	d.segProbs = [3]uint8{255, 255, 255}
	d.useSegment = br.bit(0x80) == 1
	if !d.useSegment {
		return
	}
	d.updateMap = br.bit(0x80) == 1
	if br.bit(0x80) == 1 {
		d.absDelta = br.bit(0x80) == 1
		for s := range d.segQuant {
			d.segQuant[s] = 0
			if br.bit(0x80) == 1 {
				d.segQuant[s] = br.signedValue(7)
			}
		}
		for s := range d.segFilter {
			d.segFilter[s] = 0
			if br.bit(0x80) == 1 {
				d.segFilter[s] = br.signedValue(6)
			}
		}
	}
	if d.updateMap {
		for s := range d.segProbs {
			d.segProbs[s] = 255
			if br.bit(0x80) == 1 {
				d.segProbs[s] = uint8(br.value8(8))
			}
		}
	}
}

func (d *vp8Decoder) parseFilterHeader() {
	br := &d.br
	d.simple = br.bit(0x80) == 1
	d.level = br.value8(6)
	d.sharpness = br.value8(3)
	d.useLFDelta = br.bit(0x80) == 1
	if d.useLFDelta && br.bit(0x80) == 1 {
		for i := range d.refLFDelta {
			if br.bit(0x80) == 1 {
				d.refLFDelta[i] = br.signedValue(6)
			}
		}
		for i := range d.modeDelta {
			if br.bit(0x80) == 1 {
				d.modeDelta[i] = br.signedValue(6)
			}
		}
	}
	switch {
	case d.level == 0:
		d.filterType = 0
	case d.simple:
		d.filterType = 1
	default:
		d.filterType = 2
	}
}

func (d *vp8Decoder) parsePartitions(buf []byte) error {
	d.nPart = 1 << uint(d.br.value8(2))
	last := d.nPart - 1
	if len(buf) < 3*last {
		return errVP8EOF
	}
	sz := buf
	part := buf[3*last:]
	for p := 0; p < last; p++ {
		n := int(sz[0]) | int(sz[1])<<8 | int(sz[2])<<16
		if n > len(part) {
			n = len(part)
		}
		d.parts[p].init(part[:n])
		part = part[n:]
		sz = sz[3:]
	}
	d.parts[last].init(part)
	if len(part) == 0 {
		return errVP8EOF
	}
	return nil
}

func clipQ(v, m int) int {
	if v < 0 {
		return 0
	}
	if v > m {
		return m
	}
	return v
}

func (d *vp8Decoder) parseQuant() {
	br := &d.br
	opt := func() int {
		if br.bit(0x80) == 1 {
			return br.signedValue(4)
		}
		return 0
	}
	baseQ := br.value8(7)
	dqy1DC := opt()
	dqy2DC := opt()
	dqy2AC := opt()
	dquvDC := opt()
	dquvAC := opt()
	for i := 0; i < 4; i++ {
		var q int
		if d.useSegment {
			q = d.segQuant[i]
			if !d.absDelta {
				q += baseQ
			}
		} else {
			if i > 0 {
				d.dqm[i] = d.dqm[0]
				continue
			}
			q = baseQ
		}
		m := &d.dqm[i]
		m.y1[0] = int(vp8data.DC[clipQ(q+dqy1DC, 127)])
		m.y1[1] = int(vp8data.AC[clipQ(q, 127)])
		m.y2[0] = int(vp8data.DC[clipQ(q+dqy2DC, 127)]) * 2
		m.y2[1] = (int(vp8data.AC[clipQ(q+dqy2AC, 127)]) * 101581) >> 16
		if m.y2[1] < 8 {
			m.y2[1] = 8
		}
		m.uv[0] = int(vp8data.DC[clipQ(q+dquvDC, 117)])
		m.uv[1] = int(vp8data.AC[clipQ(q+dquvAC, 127)])
	}
}

func (d *vp8Decoder) parseProba() {
	br := &d.br
	for t := 0; t < 4; t++ {
		for b := 0; b < 8; b++ {
			for c := 0; c < 3; c++ {
				for p := 0; p < 11; p++ {
					v := vp8data.CoefProbs[t][b][c][p]
					if br.bit(vp8data.CoefUpdates[t][b][c][p]) == 1 {
						v = uint8(br.value8(8))
					}
					d.bands[t][b][c][p] = v
				}
			}
		}
	}
	d.useSkip = br.bit(0x80) == 1
	if d.useSkip {
		d.skipProb = uint8(br.value8(8))
	}
}

func (d *vp8Decoder) precomputeFilterStrengths() {
	if d.filterType == 0 {
		return
	}
	for s := 0; s < 4; s++ {
		base := d.level
		if d.useSegment {
			base = d.segFilter[s]
			if !d.absDelta {
				base += d.level
			}
		}
		for i4 := 0; i4 <= 1; i4++ {
			info := &d.fstrength[s][i4]
			level := base
			if d.useLFDelta {
				level += d.refLFDelta[0]
				if i4 == 1 {
					level += d.modeDelta[0]
				}
			}
			level = clipQ(level, 63)
			if level > 0 {
				il := level
				if d.sharpness > 0 {
					if d.sharpness > 4 {
						il >>= 2
					} else {
						il >>= 1
					}
					if il > 9-d.sharpness {
						il = 9 - d.sharpness
					}
				}
				if il < 1 {
					il = 1
				}
				info.ilevel = uint8(il)
				info.limit = uint8(2*level + il)
				switch {
				case level >= 40:
					info.hevThresh = 2
				case level >= 15:
					info.hevThresh = 1
				default:
					info.hevThresh = 0
				}
			} else {
				info.limit = 0
			}
			info.inner = i4 == 1
		}
	}
}

// mbData is what parsing one macroblock produces.
type mbData struct {
	coeffs    [384]int16
	isI4x4    bool
	imodes    [16]uint8
	uvmode    uint8
	segment   int
	skip      bool
	nonZeroY  uint32
	nonZeroUV uint32
}

func (d *vp8Decoder) decodeFrame() (*vp8Frame, error) {
	d.precomputeFilterStrengths()
	d.intraT = make([]uint8, 4*d.mbW)
	d.mbInfo = make([]mbInfo, d.mbW+1)
	d.yuvT = make([]uint8, 32*d.mbW)
	d.ystride, d.uvs = 16*d.mbW, 8*d.mbW
	d.ybuf = make([]uint8, d.ystride*16*d.mbH)
	d.ubuf = make([]uint8, d.uvs*8*d.mbH)
	d.vbuf = make([]uint8, d.uvs*8*d.mbH)
	if d.filterType > 0 {
		d.finfo = make([]filterInfo, d.mbW*d.mbH)
	}
	var yuv [yuvLen]uint8
	var mb mbData
	for mby := 0; mby < d.mbH; mby++ {
		tok := &d.parts[mby&(d.nPart-1)]
		d.intraL = [4]uint8{}
		d.mbInfo[0] = mbInfo{}
		for mbx := 0; mbx < d.mbW; mbx++ {
			d.parseIntraMode(mbx, &mb)
			if d.br.eof {
				return nil, errVP8EOF
			}
			skip := false
			if d.useSkip {
				skip = mb.skip
			}
			if !skip {
				skip = d.parseResiduals(mbx, &mb, tok)
			} else {
				left, cur := &d.mbInfo[0], &d.mbInfo[mbx+1]
				left.nz, cur.nz = 0, 0
				if !mb.isI4x4 {
					left.nzDC, cur.nzDC = 0, 0
				}
				mb.nonZeroY, mb.nonZeroUV = 0, 0
			}
			if tok.eof {
				return nil, errVP8EOF
			}
			if d.filterType > 0 {
				fi := d.fstrength[mb.segment][b2i(mb.isI4x4)]
				fi.inner = fi.inner || !skip
				d.finfo[mby*d.mbW+mbx] = fi
			}
			d.reconstruct(mbx, mby, &mb, yuv[:])
		}
	}
	if d.filterType > 0 {
		for mby := 0; mby < d.mbH; mby++ {
			for mbx := 0; mbx < d.mbW; mbx++ {
				d.filterMB(mbx, mby)
			}
		}
	}
	return &vp8Frame{w: d.width, h: d.height, y: d.ybuf, u: d.ubuf, v: d.vbuf, ystride: d.ystride, uvs: d.uvs}, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (d *vp8Decoder) parseIntraMode(mbx int, mb *mbData) {
	br := &d.br
	top := d.intraT[4*mbx : 4*mbx+4]
	left := d.intraL[:]
	if d.updateMap {
		if br.bit(d.segProbs[0]) == 0 {
			mb.segment = br.bit(d.segProbs[1])
		} else {
			mb.segment = br.bit(d.segProbs[2]) + 2
		}
	} else {
		mb.segment = 0
	}
	if d.useSkip {
		mb.skip = br.bit(d.skipProb) == 1
	}
	mb.isI4x4 = br.bit(145) == 0
	if !mb.isI4x4 {
		var ymode uint8
		if br.bit(156) == 1 {
			if br.bit(128) == 1 {
				ymode = bTM
			} else {
				ymode = bHE
			}
		} else {
			if br.bit(163) == 1 {
				ymode = bVE
			} else {
				ymode = bDC
			}
		}
		mb.imodes[0] = ymode
		for i := 0; i < 4; i++ {
			top[i] = ymode
			left[i] = ymode
		}
	} else {
		for y := 0; y < 4; y++ {
			ymode := left[y]
			for x := 0; x < 4; x++ {
				p := &vp8data.BlockModes[top[x]][ymode]
				switch {
				case br.bit(p[0]) == 0:
					ymode = bDC
				case br.bit(p[1]) == 0:
					ymode = bTM
				case br.bit(p[2]) == 0:
					ymode = bVE
				case br.bit(p[3]) == 0:
					if br.bit(p[4]) == 0 {
						ymode = bHE
					} else if br.bit(p[5]) == 0 {
						ymode = bRD
					} else {
						ymode = bVR
					}
				default:
					if br.bit(p[6]) == 0 {
						ymode = bLD
					} else if br.bit(p[7]) == 0 {
						ymode = bVL
					} else if br.bit(p[8]) == 0 {
						ymode = bHD
					} else {
						ymode = bHU
					}
				}
				top[x] = ymode
			}
			copy(mb.imodes[4*y:4*y+4], top)
			left[y] = ymode
		}
	}
	switch {
	case br.bit(142) == 0:
		mb.uvmode = bDC
	case br.bit(114) == 0:
		mb.uvmode = bVE
	case br.bit(183) == 1:
		mb.uvmode = bTM
	default:
		mb.uvmode = bHE
	}
}

func largeValue(br *boolDec, p *probArray) int {
	var v int
	if br.bit(p[3]) == 0 {
		if br.bit(p[4]) == 0 {
			v = 2
		} else {
			v = 3 + br.bit(p[5])
		}
	} else {
		if br.bit(p[6]) == 0 {
			if br.bit(p[7]) == 0 {
				v = 5 + br.bit(159)
			} else {
				v = 7 + 2*br.bit(165)
				v += br.bit(145)
			}
		} else {
			bit1 := br.bit(p[8])
			bit0 := br.bit(p[9+bit1])
			cat := 2*bit1 + bit0
			v = 0
			for _, t := range kCat3456[cat] {
				v += v + br.bit(t)
			}
			v += 3 + (8 << uint(cat))
		}
	}
	return v
}

// getCoeffs returns the position of the last non-zero coefficient plus one.
func getCoeffs(br *boolDec, bands *[8]bandProbs, ctx int, dq [2]int, n int, out []int16) int {
	p := &bands[kBands[n]][ctx]
	for ; n < 16; n++ {
		if br.bit(p[0]) == 0 {
			return n
		}
		for br.bit(p[1]) == 0 {
			n++
			if n == 16 {
				return 16
			}
			p = &bands[kBands[n]][0]
		}
		next := &bands[kBands[n+1]]
		var v int
		if br.bit(p[2]) == 0 {
			v = 1
			p = &next[1]
		} else {
			v = largeValue(br, p)
			p = &next[2]
		}
		q := dq[0]
		if n > 0 {
			q = dq[1]
		}
		out[kZigzag[n]] = int16(br.signed(v) * q)
	}
	return 16
}

func nzCodeBits(nzCoeffs uint32, nz int, dcNZ bool) uint32 {
	nzCoeffs <<= 2
	switch {
	case nz > 3:
		nzCoeffs |= 3
	case nz > 1:
		nzCoeffs |= 2
	case dcNZ:
		nzCoeffs |= 1
	}
	return nzCoeffs
}

// parseResiduals reads the coefficients of one macroblock and reports
// whether they are all zero.
func (d *vp8Decoder) parseResiduals(mbx int, mb *mbData, br *boolDec) bool {
	q := &d.dqm[mb.segment]
	dst := mb.coeffs[:]
	clear(dst)
	cur := &d.mbInfo[mbx+1]
	left := &d.mbInfo[0]
	var acProba *[8]bandProbs
	first := 0
	if !mb.isI4x4 {
		var dc [16]int16
		ctx := int(cur.nzDC + left.nzDC)
		nz := getCoeffs(br, &d.bands[1], ctx, q.y2, 0, dc[:])
		v := uint8(b2i(nz > 0))
		cur.nzDC, left.nzDC = v, v
		if nz > 1 {
			transformWHT(&dc, dst)
		} else {
			dc0 := int16((int(dc[0]) + 3) >> 3)
			for i := 0; i < 256; i += 16 {
				dst[i] = dc0
			}
		}
		first = 1
		acProba = &d.bands[0]
	} else {
		acProba = &d.bands[3]
	}
	tnz := cur.nz & 0x0f
	lnz := left.nz & 0x0f
	var nonZeroY, nonZeroUV uint32
	off := 0
	for y := 0; y < 4; y++ {
		l := lnz & 1
		var nzc uint32
		for x := 0; x < 4; x++ {
			ctx := int(l + tnz&1)
			nz := getCoeffs(br, acProba, ctx, q.y1, first, dst[off:off+16])
			l = uint8(b2i(nz > first))
			tnz = tnz>>1 | l<<7
			nzc = nzCodeBits(nzc, nz, dst[off] != 0)
			off += 16
		}
		tnz >>= 4
		lnz = lnz>>1 | l<<7
		nonZeroY = nonZeroY<<8 | nzc
	}
	outT := uint32(tnz)
	outL := uint32(lnz >> 4)
	for ch := 0; ch < 4; ch += 2 {
		var nzc uint32
		tnz = cur.nz >> uint(4+ch)
		lnz = left.nz >> uint(4+ch)
		for y := 0; y < 2; y++ {
			l := lnz & 1
			for x := 0; x < 2; x++ {
				ctx := int(l + tnz&1)
				nz := getCoeffs(br, &d.bands[2], ctx, q.uv, 0, dst[off:off+16])
				l = uint8(b2i(nz > 0))
				tnz = tnz>>1 | l<<3
				nzc = nzCodeBits(nzc, nz, dst[off] != 0)
				off += 16
			}
			tnz >>= 2
			lnz = lnz>>1 | l<<5
		}
		nonZeroUV |= nzc << uint(4*ch)
		outT |= uint32(tnz<<4) << uint(ch)
		outL |= uint32(lnz&0xf0) << uint(ch)
	}
	cur.nz = uint8(outT)
	left.nz = uint8(outL)
	mb.nonZeroY = nonZeroY
	mb.nonZeroUV = nonZeroUV
	return nonZeroY|nonZeroUV == 0
}

func transformWHT(in *[16]int16, out []int16) {
	var tmp [16]int
	for i := 0; i < 4; i++ {
		a0 := int(in[0+i]) + int(in[12+i])
		a1 := int(in[4+i]) + int(in[8+i])
		a2 := int(in[4+i]) - int(in[8+i])
		a3 := int(in[0+i]) - int(in[12+i])
		tmp[0+i] = a0 + a1
		tmp[8+i] = a0 - a1
		tmp[4+i] = a3 + a2
		tmp[12+i] = a3 - a2
	}
	o := 0
	for i := 0; i < 4; i++ {
		dc := tmp[0+i*4] + 3
		a0 := dc + tmp[3+i*4]
		a1 := tmp[1+i*4] + tmp[2+i*4]
		a2 := tmp[1+i*4] - tmp[2+i*4]
		a3 := dc - tmp[3+i*4]
		out[o+0] = int16((a0 + a1) >> 3)
		out[o+16] = int16((a3 + a2) >> 3)
		out[o+32] = int16((a0 - a1) >> 3)
		out[o+48] = int16((a3 - a2) >> 3)
		o += 64
	}
}

var kScan = [16]int{
	0 + 0*bps, 4 + 0*bps, 8 + 0*bps, 12 + 0*bps,
	0 + 4*bps, 4 + 4*bps, 8 + 4*bps, 12 + 4*bps,
	0 + 8*bps, 4 + 8*bps, 8 + 8*bps, 12 + 8*bps,
	0 + 12*bps, 4 + 12*bps, 8 + 12*bps, 12 + 12*bps,
}

func checkMode(mbx, mby int, mode uint8) uint8 {
	if mode == bDC {
		if mbx == 0 {
			if mby == 0 {
				return bDCNoTopLeft
			}
			return bDCNoLeft
		}
		if mby == 0 {
			return bDCNoTop
		}
	}
	return mode
}

func (d *vp8Decoder) reconstruct(mbx, mby int, mb *mbData, yuv []uint8) {
	// Left-most block: initialise the left samples.
	if mbx == 0 {
		for j := 0; j < 16; j++ {
			yuv[yOff+j*bps-1] = 129
		}
		for j := 0; j < 8; j++ {
			yuv[uOff+j*bps-1] = 129
			yuv[vOff+j*bps-1] = 129
		}
		if mby > 0 {
			yuv[yOff-1-bps], yuv[uOff-1-bps], yuv[vOff-1-bps] = 129, 129, 129
		} else {
			for i := 0; i < 16+4+1; i++ {
				yuv[yOff-bps-1+i] = 127
			}
			for i := 0; i < 8+1; i++ {
				yuv[uOff-bps-1+i] = 127
				yuv[vOff-bps-1+i] = 127
			}
		}
	} else {
		// Rotate in the left samples from the previous block.
		for j := -1; j < 16; j++ {
			copy(yuv[yOff+j*bps-4:yOff+j*bps], yuv[yOff+j*bps+12:yOff+j*bps+16])
		}
		for j := -1; j < 8; j++ {
			copy(yuv[uOff+j*bps-4:uOff+j*bps], yuv[uOff+j*bps+4:uOff+j*bps+8])
			copy(yuv[vOff+j*bps-4:vOff+j*bps], yuv[vOff+j*bps+4:vOff+j*bps+8])
		}
	}
	top := d.yuvT[32*mbx : 32*mbx+32]
	if mby > 0 {
		copy(yuv[yOff-bps:], top[0:16])
		copy(yuv[uOff-bps:], top[16:24])
		copy(yuv[vOff-bps:], top[24:32])
	}
	coeffs := mb.coeffs[:]
	bitsY := mb.nonZeroY
	if mb.isI4x4 {
		tr := yOff - bps + 16
		if mby > 0 {
			if mbx >= d.mbW-1 {
				v := top[15]
				yuv[tr], yuv[tr+1], yuv[tr+2], yuv[tr+3] = v, v, v, v
			} else {
				copy(yuv[tr:tr+4], d.yuvT[32*(mbx+1):32*(mbx+1)+4])
			}
		}
		for k := 1; k <= 3; k++ {
			copy(yuv[tr+4*k*bps:tr+4*k*bps+4], yuv[tr:tr+4])
		}
		for n := 0; n < 16; n++ {
			dst := yOff + kScan[n]
			predLuma4(mb.imodes[n], yuv, dst)
			doTransform(bitsY, coeffs[n*16:n*16+16], yuv, dst)
			bitsY <<= 2
		}
	} else {
		predLuma16(checkMode(mbx, mby, mb.imodes[0]), yuv, yOff)
		if bitsY != 0 {
			for n := 0; n < 16; n++ {
				doTransform(bitsY, coeffs[n*16:n*16+16], yuv, yOff+kScan[n])
				bitsY <<= 2
			}
		}
	}
	uvMode := checkMode(mbx, mby, mb.uvmode)
	predChroma8(uvMode, yuv, uOff)
	predChroma8(uvMode, yuv, vOff)
	doUVTransform(mb.nonZeroUV>>0, coeffs[16*16:], yuv, uOff)
	doUVTransform(mb.nonZeroUV>>8, coeffs[20*16:], yuv, vOff)
	if mby < d.mbH-1 {
		copy(top[0:16], yuv[yOff+15*bps:])
		copy(top[16:24], yuv[uOff+7*bps:])
		copy(top[24:32], yuv[vOff+7*bps:])
	}
	yo := mby*16*d.ystride + mbx*16
	for j := 0; j < 16; j++ {
		copy(d.ybuf[yo+j*d.ystride:yo+j*d.ystride+16], yuv[yOff+j*bps:])
	}
	uo := mby*8*d.uvs + mbx*8
	for j := 0; j < 8; j++ {
		copy(d.ubuf[uo+j*d.uvs:uo+j*d.uvs+8], yuv[uOff+j*bps:])
		copy(d.vbuf[uo+j*d.uvs:uo+j*d.uvs+8], yuv[vOff+j*bps:])
	}
}

func clip8(v int) uint8 {
	if uint(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return uint8(v)
}

func mul1(a int) int { return ((a * 20091) >> 16) + a }
func mul2(a int) int { return (a * 35468) >> 16 }

func store(dst []uint8, i, v int) {
	dst[i] = clip8(int(dst[i]) + (v >> 3))
}

func transformOne(in []int16, dst []uint8, o int) {
	var c [16]int
	for i := 0; i < 4; i++ {
		a := int(in[i]) + int(in[8+i])
		b := int(in[i]) - int(in[8+i])
		cc := mul2(int(in[4+i])) - mul1(int(in[12+i]))
		dd := mul1(int(in[4+i])) + mul2(int(in[12+i]))
		c[4*i+0] = a + dd
		c[4*i+1] = b + cc
		c[4*i+2] = b - cc
		c[4*i+3] = a - dd
	}
	for i := 0; i < 4; i++ {
		dc := c[i] + 4
		a := dc + c[8+i]
		b := dc - c[8+i]
		cc := mul2(c[4+i]) - mul1(c[12+i])
		dd := mul1(c[4+i]) + mul2(c[12+i])
		r := o + i*bps
		store(dst, r+0, a+dd)
		store(dst, r+1, b+cc)
		store(dst, r+2, b-cc)
		store(dst, r+3, a-dd)
	}
}

func transformAC3(in []int16, dst []uint8, o int) {
	a := int(in[0]) + 4
	c4 := mul2(int(in[4]))
	d4 := mul1(int(in[4]))
	c1 := mul2(int(in[1]))
	d1 := mul1(int(in[1]))
	row := func(y, dc int) {
		r := o + y*bps
		store(dst, r+0, dc+d1)
		store(dst, r+1, dc+c1)
		store(dst, r+2, dc-c1)
		store(dst, r+3, dc-d1)
	}
	row(0, a+d4)
	row(1, a+c4)
	row(2, a-c4)
	row(3, a-d4)
}

func transformDC(in []int16, dst []uint8, o int) {
	dc := int(in[0]) + 4
	for j := 0; j < 4; j++ {
		for i := 0; i < 4; i++ {
			store(dst, o+i+j*bps, dc)
		}
	}
}

func doTransform(bits uint32, src []int16, dst []uint8, o int) {
	switch bits >> 30 {
	case 3:
		transformOne(src, dst, o)
	case 2:
		transformAC3(src, dst, o)
	case 1:
		transformDC(src, dst, o)
	}
}

func doUVTransform(bits uint32, src []int16, dst []uint8, o int) {
	if bits&0xff == 0 {
		return
	}
	if bits&0xaa != 0 {
		transformOne(src[0:], dst, o)
		transformOne(src[16:], dst, o+4)
		transformOne(src[32:], dst, o+4*bps)
		transformOne(src[48:], dst, o+4*bps+4)
		return
	}
	for k, off := range [4]int{0, 4, 4 * bps, 4*bps + 4} {
		if src[k*16] != 0 {
			transformDC(src[k*16:], dst, o+off)
		}
	}
}

func trueMotion(dst []uint8, o, size int) {
	tl := int(dst[o-bps-1])
	for y := 0; y < size; y++ {
		l := int(dst[o+y*bps-1]) - tl
		r := o + y*bps
		for x := 0; x < size; x++ {
			dst[r+x] = clip8(int(dst[o-bps+x]) + l)
		}
	}
}

func fillBlock(dst []uint8, o, size int, v uint8) {
	for y := 0; y < size; y++ {
		r := dst[o+y*bps : o+y*bps+size]
		for i := range r {
			r[i] = v
		}
	}
}

func predLuma16(mode uint8, dst []uint8, o int) {
	switch mode {
	case bTM:
		trueMotion(dst, o, 16)
	case bVE:
		for j := 0; j < 16; j++ {
			copy(dst[o+j*bps:o+j*bps+16], dst[o-bps:o-bps+16])
		}
	case bHE:
		for j := 0; j < 16; j++ {
			v := dst[o+j*bps-1]
			r := dst[o+j*bps : o+j*bps+16]
			for i := range r {
				r[i] = v
			}
		}
	case bDC:
		dc := 16
		for j := 0; j < 16; j++ {
			dc += int(dst[o-1+j*bps]) + int(dst[o+j-bps])
		}
		fillBlock(dst, o, 16, uint8(dc>>5))
	case bDCNoTop:
		dc := 8
		for j := 0; j < 16; j++ {
			dc += int(dst[o-1+j*bps])
		}
		fillBlock(dst, o, 16, uint8(dc>>4))
	case bDCNoLeft:
		dc := 8
		for i := 0; i < 16; i++ {
			dc += int(dst[o+i-bps])
		}
		fillBlock(dst, o, 16, uint8(dc>>4))
	default:
		fillBlock(dst, o, 16, 0x80)
	}
}

func predChroma8(mode uint8, dst []uint8, o int) {
	switch mode {
	case bTM:
		trueMotion(dst, o, 8)
	case bVE:
		for j := 0; j < 8; j++ {
			copy(dst[o+j*bps:o+j*bps+8], dst[o-bps:o-bps+8])
		}
	case bHE:
		for j := 0; j < 8; j++ {
			v := dst[o+j*bps-1]
			r := dst[o+j*bps : o+j*bps+8]
			for i := range r {
				r[i] = v
			}
		}
	case bDC:
		dc := 8
		for i := 0; i < 8; i++ {
			dc += int(dst[o+i-bps]) + int(dst[o-1+i*bps])
		}
		fillBlock(dst, o, 8, uint8(dc>>4))
	case bDCNoLeft:
		dc := 4
		for i := 0; i < 8; i++ {
			dc += int(dst[o+i-bps])
		}
		fillBlock(dst, o, 8, uint8(dc>>3))
	case bDCNoTop:
		dc := 4
		for i := 0; i < 8; i++ {
			dc += int(dst[o-1+i*bps])
		}
		fillBlock(dst, o, 8, uint8(dc>>3))
	default:
		fillBlock(dst, o, 8, 0x80)
	}
}

func avg3(a, b, c int) uint8 { return uint8((a + 2*b + c + 2) >> 2) }
func avg2(a, b int) uint8    { return uint8((a + b + 1) >> 1) }

func predLuma4(mode uint8, dst []uint8, o int) {
	at := func(x, y int) int { return int(dst[o+x+y*bps]) }
	set := func(x, y int, v uint8) { dst[o+x+y*bps] = v }
	switch mode {
	case bDC:
		dc := 4
		for i := 0; i < 4; i++ {
			dc += at(i, -1) + at(-1, i)
		}
		fillBlock(dst, o, 4, uint8(dc>>3))
	case bTM:
		trueMotion(dst, o, 4)
	case bVE:
		vals := [4]uint8{
			avg3(at(-1, -1), at(0, -1), at(1, -1)),
			avg3(at(0, -1), at(1, -1), at(2, -1)),
			avg3(at(1, -1), at(2, -1), at(3, -1)),
			avg3(at(2, -1), at(3, -1), at(4, -1)),
		}
		for i := 0; i < 4; i++ {
			copy(dst[o+i*bps:o+i*bps+4], vals[:])
		}
	case bHE:
		A, B, C, D, E := at(-1, -1), at(-1, 0), at(-1, 1), at(-1, 2), at(-1, 3)
		rows := [4]uint8{avg3(A, B, C), avg3(B, C, D), avg3(C, D, E), avg3(D, E, E)}
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				set(x, y, rows[y])
			}
		}
	case bRD:
		I, J, K, L := at(-1, 0), at(-1, 1), at(-1, 2), at(-1, 3)
		X, A, B, C, D := at(-1, -1), at(0, -1), at(1, -1), at(2, -1), at(3, -1)
		set(0, 3, avg3(J, K, L))
		v := avg3(I, J, K)
		set(1, 3, v)
		set(0, 2, v)
		v = avg3(X, I, J)
		set(2, 3, v)
		set(1, 2, v)
		set(0, 1, v)
		v = avg3(A, X, I)
		set(3, 3, v)
		set(2, 2, v)
		set(1, 1, v)
		set(0, 0, v)
		v = avg3(B, A, X)
		set(3, 2, v)
		set(2, 1, v)
		set(1, 0, v)
		v = avg3(C, B, A)
		set(3, 1, v)
		set(2, 0, v)
		set(3, 0, avg3(D, C, B))
	case bLD:
		A, B, C, D := at(0, -1), at(1, -1), at(2, -1), at(3, -1)
		E, F, G, H := at(4, -1), at(5, -1), at(6, -1), at(7, -1)
		set(0, 0, avg3(A, B, C))
		v := avg3(B, C, D)
		set(1, 0, v)
		set(0, 1, v)
		v = avg3(C, D, E)
		set(2, 0, v)
		set(1, 1, v)
		set(0, 2, v)
		v = avg3(D, E, F)
		set(3, 0, v)
		set(2, 1, v)
		set(1, 2, v)
		set(0, 3, v)
		v = avg3(E, F, G)
		set(3, 1, v)
		set(2, 2, v)
		set(1, 3, v)
		v = avg3(F, G, H)
		set(3, 2, v)
		set(2, 3, v)
		set(3, 3, avg3(G, H, H))
	case bVR:
		I, J, K := at(-1, 0), at(-1, 1), at(-1, 2)
		X, A, B, C, D := at(-1, -1), at(0, -1), at(1, -1), at(2, -1), at(3, -1)
		v := avg2(X, A)
		set(0, 0, v)
		set(1, 2, v)
		v = avg2(A, B)
		set(1, 0, v)
		set(2, 2, v)
		v = avg2(B, C)
		set(2, 0, v)
		set(3, 2, v)
		set(3, 0, avg2(C, D))
		set(0, 3, avg3(K, J, I))
		set(0, 2, avg3(J, I, X))
		v = avg3(I, X, A)
		set(0, 1, v)
		set(1, 3, v)
		v = avg3(X, A, B)
		set(1, 1, v)
		set(2, 3, v)
		v = avg3(A, B, C)
		set(2, 1, v)
		set(3, 3, v)
		set(3, 1, avg3(B, C, D))
	case bVL:
		A, B, C, D := at(0, -1), at(1, -1), at(2, -1), at(3, -1)
		E, F, G, H := at(4, -1), at(5, -1), at(6, -1), at(7, -1)
		set(0, 0, avg2(A, B))
		v := avg2(B, C)
		set(1, 0, v)
		set(0, 2, v)
		v = avg2(C, D)
		set(2, 0, v)
		set(1, 2, v)
		v = avg2(D, E)
		set(3, 0, v)
		set(2, 2, v)
		set(0, 1, avg3(A, B, C))
		v = avg3(B, C, D)
		set(1, 1, v)
		set(0, 3, v)
		v = avg3(C, D, E)
		set(2, 1, v)
		set(1, 3, v)
		v = avg3(D, E, F)
		set(3, 1, v)
		set(2, 3, v)
		set(3, 2, avg3(E, F, G))
		set(3, 3, avg3(F, G, H))
	case bHU:
		I, J, K, L := at(-1, 0), at(-1, 1), at(-1, 2), at(-1, 3)
		set(0, 0, avg2(I, J))
		v := avg2(J, K)
		set(2, 0, v)
		set(0, 1, v)
		v = avg2(K, L)
		set(2, 1, v)
		set(0, 2, v)
		set(1, 0, avg3(I, J, K))
		v = avg3(J, K, L)
		set(3, 0, v)
		set(1, 1, v)
		v = avg3(K, L, L)
		set(3, 1, v)
		set(1, 2, v)
		l := uint8(L)
		set(3, 2, l)
		set(2, 2, l)
		set(0, 3, l)
		set(1, 3, l)
		set(2, 3, l)
		set(3, 3, l)
	case bHD:
		I, J, K, L := at(-1, 0), at(-1, 1), at(-1, 2), at(-1, 3)
		X, A, B, C := at(-1, -1), at(0, -1), at(1, -1), at(2, -1)
		v := avg2(I, X)
		set(0, 0, v)
		set(2, 1, v)
		v = avg2(J, I)
		set(0, 1, v)
		set(2, 2, v)
		v = avg2(K, J)
		set(0, 2, v)
		set(2, 3, v)
		set(0, 3, avg2(L, K))
		set(3, 0, avg3(A, B, C))
		set(2, 0, avg3(X, A, B))
		v = avg3(I, X, A)
		set(1, 0, v)
		set(3, 1, v)
		v = avg3(J, I, X)
		set(1, 1, v)
		set(3, 2, v)
		v = avg3(K, J, I)
		set(1, 2, v)
		set(3, 3, v)
		set(1, 3, avg3(L, K, J))
	}
}

// Loop filter (RFC 6386 section 15), on the padded frame planes.

// Lookup tables for the loop filter, indexed with an offset so negative
// inputs work: absTab[255+v], sclip1Tab[1020+v], sclip2Tab[112+v],
// clip1Tab[255+v]. Built once; never written afterwards.
var (
	absTab    [511]uint8
	sclip1Tab [2041]int8
	sclip2Tab [225]int8
	clip1Tab  [766]uint8
)

func init() {
	for i := range absTab {
		absTab[i] = uint8(absi(i - 255))
	}
	for i := range sclip1Tab {
		v := i - 1020
		sclip1Tab[i] = int8(max(-128, min(127, v)))
	}
	for i := range sclip2Tab {
		v := i - 112
		sclip2Tab[i] = int8(max(-16, min(15, v)))
	}
	for i := range clip1Tab {
		clip1Tab[i] = uint8(max(0, min(255, i-255)))
	}
}

func sclip1(v int) int  { return int(sclip1Tab[1020+v]) }
func sclip2(v int) int  { return int(sclip2Tab[112+v]) }
func ab(v int) int      { return int(absTab[255+v]) }
func clip1(v int) uint8 { return clip1Tab[255+v] }

func absi(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func doFilter2(p []uint8, i, step int) {
	p1, p0, q0, q1 := int(p[i-2*step]), int(p[i-step]), int(p[i]), int(p[i+step])
	a := 3*(q0-p0) + sclip1(p1-q1)
	a1 := sclip2((a + 4) >> 3)
	a2 := sclip2((a + 3) >> 3)
	p[i-step] = clip1(p0 + a2)
	p[i] = clip1(q0 - a1)
}

func doFilter4(p []uint8, i, step int) {
	p1, p0, q0, q1 := int(p[i-2*step]), int(p[i-step]), int(p[i]), int(p[i+step])
	a := 3 * (q0 - p0)
	a1 := sclip2((a + 4) >> 3)
	a2 := sclip2((a + 3) >> 3)
	a3 := (a1 + 1) >> 1
	p[i-2*step] = clip1(p1 + a3)
	p[i-step] = clip1(p0 + a2)
	p[i] = clip1(q0 - a1)
	p[i+step] = clip1(q1 - a3)
}

func doFilter6(p []uint8, i, step int) {
	p2, p1, p0 := int(p[i-3*step]), int(p[i-2*step]), int(p[i-step])
	q0, q1, q2 := int(p[i]), int(p[i+step]), int(p[i+2*step])
	a := sclip1(3*(q0-p0) + sclip1(p1-q1))
	a1 := (27*a + 63) >> 7
	a2 := (18*a + 63) >> 7
	a3 := (9*a + 63) >> 7
	p[i-3*step] = clip1(p2 + a3)
	p[i-2*step] = clip1(p1 + a2)
	p[i-step] = clip1(p0 + a1)
	p[i] = clip1(q0 - a1)
	p[i+step] = clip1(q1 - a2)
	p[i+2*step] = clip1(q2 - a3)
}

func hev(p []uint8, i, step, thresh int) bool {
	p1, p0, q0, q1 := int(p[i-2*step]), int(p[i-step]), int(p[i]), int(p[i+step])
	return ab(p1-p0) > thresh || ab(q1-q0) > thresh
}

func needsFilter(p []uint8, i, step, t int) bool {
	p1, p0, q0, q1 := int(p[i-2*step]), int(p[i-step]), int(p[i]), int(p[i+step])
	return 4*ab(p0-q0)+ab(p1-q1) <= t
}

func needsFilter2(p []uint8, i, step, t, it int) bool {
	p3, p2, p1, p0 := int(p[i-4*step]), int(p[i-3*step]), int(p[i-2*step]), int(p[i-step])
	q0, q1, q2, q3 := int(p[i]), int(p[i+step]), int(p[i+2*step]), int(p[i+3*step])
	if 4*ab(p0-q0)+ab(p1-q1) > t {
		return false
	}
	return ab(p3-p2) <= it && ab(p2-p1) <= it && ab(p1-p0) <= it &&
		ab(q3-q2) <= it && ab(q2-q1) <= it && ab(q1-q0) <= it
}

func simpleFilter16(p []uint8, i, hstride, vstride, thresh int) {
	t2 := 2*thresh + 1
	for k := 0; k < 16; k++ {
		if needsFilter(p, i+k*vstride, hstride, t2) {
			doFilter2(p, i+k*vstride, hstride)
		}
	}
}

func filterLoop26(p []uint8, i, hstride, vstride, size, thresh, ithresh, hevT int) {
	t2 := 2*thresh + 1
	for ; size > 0; size-- {
		if needsFilter2(p, i, hstride, t2, ithresh) {
			if hev(p, i, hstride, hevT) {
				doFilter2(p, i, hstride)
			} else {
				doFilter6(p, i, hstride)
			}
		}
		i += vstride
	}
}

func filterLoop24(p []uint8, i, hstride, vstride, size, thresh, ithresh, hevT int) {
	t2 := 2*thresh + 1
	for ; size > 0; size-- {
		if needsFilter2(p, i, hstride, t2, ithresh) {
			if hev(p, i, hstride, hevT) {
				doFilter2(p, i, hstride)
			} else {
				doFilter4(p, i, hstride)
			}
		}
		i += vstride
	}
}

func (d *vp8Decoder) filterMB(mbx, mby int) {
	fi := d.finfo[mby*d.mbW+mbx]
	limit := int(fi.limit)
	if limit == 0 {
		return
	}
	ys := d.ystride
	y := d.ybuf
	yi := mby*16*ys + mbx*16
	if d.filterType == 1 {
		if mbx > 0 {
			simpleFilter16(y, yi, 1, ys, limit+4)
		}
		if fi.inner {
			for k := 1; k <= 3; k++ {
				simpleFilter16(y, yi+4*k, 1, ys, limit)
			}
		}
		if mby > 0 {
			simpleFilter16(y, yi, ys, 1, limit+4)
		}
		if fi.inner {
			for k := 1; k <= 3; k++ {
				simpleFilter16(y, yi+4*k*ys, ys, 1, limit)
			}
		}
		return
	}
	uvs := d.uvs
	u, v := d.ubuf, d.vbuf
	ci := mby*8*uvs + mbx*8
	il, hv := int(fi.ilevel), int(fi.hevThresh)
	if mbx > 0 {
		filterLoop26(y, yi, 1, ys, 16, limit+4, il, hv)
		filterLoop26(u, ci, 1, uvs, 8, limit+4, il, hv)
		filterLoop26(v, ci, 1, uvs, 8, limit+4, il, hv)
	}
	if fi.inner {
		for k := 1; k <= 3; k++ {
			filterLoop24(y, yi+4*k, 1, ys, 16, limit, il, hv)
		}
		filterLoop24(u, ci+4, 1, uvs, 8, limit, il, hv)
		filterLoop24(v, ci+4, 1, uvs, 8, limit, il, hv)
	}
	if mby > 0 {
		filterLoop26(y, yi, ys, 1, 16, limit+4, il, hv)
		filterLoop26(u, ci, uvs, 1, 8, limit+4, il, hv)
		filterLoop26(v, ci, uvs, 1, 8, limit+4, il, hv)
	}
	if fi.inner {
		for k := 1; k <= 3; k++ {
			filterLoop24(y, yi+4*k*ys, ys, 1, 16, limit, il, hv)
		}
		filterLoop24(u, ci+4*uvs, uvs, 1, 8, limit, il, hv)
		filterLoop24(v, ci+4*uvs, uvs, 1, 8, limit, il, hv)
	}
}
