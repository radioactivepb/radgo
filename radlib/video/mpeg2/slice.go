package mpeg2

import (
	"cmp"
	"slices"
)

// coded is a picture of the stream: a frame or a field.
type coded struct {
	pictureHeader
	mpeg1      bool
	tall       bool // slices have an extension of their row
	chroma     int
	mbW, mbH   int          // of the picture, half the rows for a field
	scan       [64]uint8    // to where slice.block has each coefficient
	matrices   [4][64]uint8 // in the order of the scan
	resetDC    int32
	slices     []sliceData
	done       []bool // by macroblock: each slice has its own
	pic        *picture
	refs       [2]*picture
	second     bool // the second field of its frame
	blockCount int  // of a macroblock
}

// sliceData is a slice to decode: macroblocks from first on, before end.
type sliceData struct {
	bits       bitReader // at the first macroblock, after its address
	first, end int
	scale      uint32
}

// newCoded returns the state for the picture whose headers were read.
func (d *Decoder) newCoded(pic *picture) *coded {
	p := &d.parser
	s := &p.active
	c := &coded{pictureHeader: p.pic, mpeg1: s.mpeg1, tall: !s.mpeg1 && s.height > 2800, chroma: s.chroma, pic: pic}
	c.mbW, c.mbH = pic.width/16, pic.height/16
	if c.structure != wholeFrame {
		c.mbH /= 2
	}
	scan := &zigzag
	if c.alternate {
		scan = &alternate
	}
	for i, pos := range scan {
		c.scan[i] = pos&7<<3 | pos>>3
	}
	for i := range c.matrices {
		var byPos [64]uint8
		for j, pos := range zigzag {
			byPos[pos] = p.matrices[i][j]
		}
		for j, pos := range scan {
			c.matrices[i][j] = byPos[pos]
		}
	}
	c.resetDC = 128 << c.dcPrecision
	c.done = make([]bool, c.mbW*c.mbH)
	c.blockCount = 4 + 2<<(s.chroma-1)
	return c
}

// addSlice adds a slice to the picture that is being collected. One whose
// head is damaged is left out.
func (w *work) addSlice(row int, data []byte) {
	c := w.fields[len(w.fields)-1]
	var u sliceData
	b := &u.bits
	b.init(data)
	if c.tall {
		row += int(b.get(3)) << 7
	}
	u.scale = b.get(5)
	for b.flag() {
		b.get(8)
		if b.over() {
			return
		}
	}
	n := b.increment(&getTables().increment)
	if n == 0 || row > c.mbH || u.scale == 0 {
		return
	}
	u.first = (row-1)*c.mbW + n - 1
	u.end = c.mbW * c.mbH
	if !c.mpeg1 {
		// Slices of MPEG-2 end with their row.
		u.end = row * c.mbW
	}
	if u.first < u.end {
		c.slices = append(c.slices, u)
	}
}

// order returns the slices so that no two of them have a macroblock in common.
func (c *coded) order() []sliceData {
	slices.SortStableFunc(c.slices, func(a, b sliceData) int { return cmp.Compare(a.first, b.first) })
	c.slices = slices.CompactFunc(c.slices, func(a, b sliceData) bool { return a.first == b.first })
	for i := range c.slices[:max(0, len(c.slices)-1)] {
		c.slices[i].end = min(c.slices[i].end, c.slices[i+1].first)
	}
	return c.slices
}

// conceal fills the macroblocks that were not decoded with those of the
// reference frame. It reports whether there are any.
func (c *coded) conceal() bool {
	damaged := false
	for i, ok := range c.done {
		if ok {
			continue
		}
		damaged = true
		s := slice{coded: c, mbX: i % c.mbW, mbY: i / c.mbW}
		if c.refs[0] == nil {
			s.gray()
			continue
		}
		s.predictFrame(0, [2]int32{}, false)
	}
	return damaged
}

// slice is the state of decoding a slice.
type slice struct {
	*coded
	tables   *codeTables
	bits     bitReader
	scale    int32
	mbX, mbY int
	dc       [3]int32
	// vectors are those that the next ones are predicted from: the first and
	// the second, each forward and backward, horizontal and vertical.
	vectors [2][2][2]int32
	block   [64]int32 // coefficients, with rows and columns exchanged
	samples [64]int32 // block after its transform

	// Of the last macroblock, for those that are skipped after it.
	last uint8
}

func (s *slice) resetDCs() { s.dc = [3]int32{s.resetDC, s.resetDC, s.resetDC} }

func (s *slice) setScale(code uint32) bool {
	switch {
	case s.nonlinear:
		s.scale = int32(nonlinearScale[code])
	default:
		s.scale = 2 * int32(code)
	}
	return code != 0
}

// decode decodes a slice, up to the first damage.
func (s *slice) decode(c *coded, u sliceData) {
	s.coded, s.bits = c, u.bits
	s.setScale(u.scale)
	s.resetDCs()
	s.vectors = [2][2][2]int32{}
	s.last = mbIntra
	b := &s.bits
	for at := u.first; ; {
		s.mbX, s.mbY = at%s.mbW, at/s.mbW
		if !s.macroblock() || b.over() {
			return
		}
		s.done[at] = true
		at++
		if b.fill(); b.cache>>41 == 0 {
			return // the next start code, or the end of the data
		}
		n := b.increment(&s.tables.increment)
		if n == 0 || n > u.end-at {
			return
		}
		if n > 1 {
			if s.typ == pictureI || s.typ == pictureD || s.typ == pictureB && s.last&mbIntra != 0 {
				return
			}
			s.resetDCs()
			for ; n > 1; n-- {
				s.mbX, s.mbY = at%s.mbW, at/s.mbW
				s.skipped()
				s.done[at] = true
				at++
			}
		}
	}
}

// increment reads the distance to the next macroblock, 0 if there is none.
func (b *bitReader) increment(table *[1 << incrementBits]code) int {
	n := 0
	for {
		b.fill()
		c := table[b.cache>>(64-incrementBits)]
		if c.size == 0 || b.over() {
			return 0
		}
		b.skip(int(c.size))
		switch c.value {
		case incrementEscape:
			n += 33
		case incrementStuffing:
		default:
			return n + int(c.value) + 1
		}
	}
}

// skipped predicts a macroblock that has nothing in the stream.
func (s *slice) skipped() {
	if s.typ == pictureP {
		s.vectors = [2][2][2]int32{}
		s.predictFrame(0, [2]int32{}, false)
		return
	}
	second := false
	for i, has := range [2]uint8{mbForward, mbBackward} {
		if s.last&has != 0 {
			s.predictFrame(i, s.vectors[0][i], second)
			second = true
		}
	}
}

// Kinds of prediction, by their codes in frames.
const (
	motionFields = 1 + iota // two fields, or in fields one
	motionFrame             // or in fields two halves
	motionDual
)

// macroblock decodes a macroblock.
func (s *slice) macroblock() bool {
	b := &s.bits
	b.fill()
	c := s.tables.types[s.typ][b.cache>>(64-typeBits)]
	if c.size == 0 {
		return false
	}
	b.skip(int(c.size))
	typ := c.value
	s.last = typ

	motion := motionFrame
	if s.structure != wholeFrame {
		motion = motionFields
	}
	if typ&(mbForward|mbBackward) != 0 && (!s.frameOnly || s.structure != wholeFrame) {
		motion = int(b.get(2))
	}
	fieldDCT := false
	if s.structure == wholeFrame && !s.frameOnly && typ&(mbIntra|mbPattern) != 0 {
		fieldDCT = b.flag()
	}
	if typ&mbQuant != 0 && !s.setScale(b.get(5)) {
		return false
	}

	if typ&mbIntra != 0 {
		if s.concealment {
			// Vectors for a decoder that misses the macroblock.
			if s.structure != wholeFrame {
				b.get(1)
			}
			if !s.vector(0, 0, false, nil) || !b.flag() {
				return false
			}
			s.vectors[1][0] = s.vectors[0][0]
		} else {
			s.vectors = [2][2][2]int32{}
		}
		return s.intra(fieldDCT)
	}

	s.resetDCs()
	if typ&(mbForward|mbBackward) == 0 {
		s.vectors = [2][2][2]int32{}
		s.predictFrame(0, [2]int32{}, false)
	} else if !s.inter(typ, motion) {
		return false
	}
	if typ&mbPattern == 0 {
		return true
	}
	b.fill()
	c = s.tables.pattern[b.cache>>(64-patternBits)]
	if c.size == 0 {
		return false
	}
	b.skip(int(c.size))
	pattern := uint32(c.value) << (s.blockCount - 6)
	if s.blockCount > 6 {
		pattern |= b.get(s.blockCount - 6)
	} else if pattern == 0 {
		return false
	}
	for i := range s.blockCount {
		if pattern>>(s.blockCount-1-i)&1 == 0 {
			continue
		}
		rows, ok := s.interCoefs(i)
		if !ok {
			return false
		}
		dst, stride := s.blockAt(i, fieldDCT)
		s.residual(dst, stride, rows, true)
	}
	return true
}

// intra decodes the blocks of an intra macroblock.
func (s *slice) intra(fieldDCT bool) bool {
	for i := range s.blockCount {
		rows, ok := s.intraCoefs(i)
		if !ok {
			return false
		}
		dst, stride := s.blockAt(i, fieldDCT)
		s.residual(dst, stride, rows, false)
	}
	return s.typ != pictureD || s.bits.flag()
}

// plane returns the plane of a block: 0 for luma.
func plane(i int) int {
	if i < 4 {
		return 0
	}
	return 1 + i&1
}

// blockAt returns where a block goes.
func (s *slice) blockAt(i int, fieldDCT bool) ([]byte, int) {
	n := plane(i)
	stride := s.pic.strides[n]
	x, y := 16*s.mbX, 16*s.mbY
	right, low := i&1, i>>1
	if n > 0 {
		right, low = i>>3, i>>1&1
		if s.chroma < 3 {
			x /= 2
		}
		if s.chroma < 2 {
			y /= 2
			fieldDCT = false
		}
	}
	at := x + 8*right
	switch {
	case s.structure != wholeFrame:
		at += (2*(y+8*low) + s.structure - 1) * stride
		stride *= 2
	case fieldDCT:
		at += (y + low) * stride
		stride *= 2
	default:
		at += (y + 8*low) * stride
	}
	return s.pic.planes[n][at:], stride
}

// gray fills a macroblock.
func (s *slice) gray() {
	for i := range s.blockCount {
		dst, stride := s.blockAt(i, false)
		for y := range 8 {
			for x := range 8 {
				dst[y*stride+x] = 128
			}
		}
	}
}
