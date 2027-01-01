package mpeg4

// What blockInfo.flags has.
const (
	infoSkipped = 1 << iota
	infoFour    // a vector for each block
	infoFields  // a vector for each field
)

// blockInfo is what later macroblocks, and those of B pictures, need to know
// of a macroblock. Intra macroblocks have vectors of zero.
type blockInfo struct {
	vectors [4][2]int16 // of each block; for fields their average
	fields  [2][2]int16
	refs    [2]uint8 // the fields they refer to
	flags   uint8
}

// macroblock is what the stream says of a macroblock.
type macroblock struct {
	intra       bool
	skipped     bool
	global      bool // predicted with the motion of the picture
	four        bool // four vectors
	fields      bool // one for each field
	acPredicted bool
	ownDC       bool     // the DC coefficients have codes of their own
	fieldDCT    bool     // each block of luma has the rows of one field
	pattern     uint32   // the blocks that have coefficients, the first as the highest of six bits
	changed     bool     // the quantizer, in a partitioned packet
	quant       int32    // and its value
	dc          [6]int16 // differences, in a partitioned packet
	// vectors are those forward and backward: one, two or four. refs are the
	// fields that they refer to.
	vectors [2][4][2]int16
	refs    [2][2]uint8
}

// quantSteps are the changes of the quantizer by dquant.
var quantSteps = [4]int32{-1, -2, 1, 2}

func (s *state) stepQuant(step int32) { s.setQuant(max(1, min(31, s.quant+step))) }

// readType reads the type of a macroblock and the pattern of its chroma blocks,
// after what fills packets. In P pictures those are after a bit that is set for
// a macroblock that has nothing.
func (s *state) readType(m *macroblock) (typ int, ok bool) {
	b := &s.bits
	table := s.tables.typeI[:]
	if s.typ != pictureI {
		table = s.tables.typeP[:]
	}
	for !b.over() {
		if s.typ != pictureI && b.flag() {
			m.skipped = true
			m.global = s.typ == pictureS
			return mbInter, true
		}
		v, ok := b.next(table, typeBits)
		if !ok {
			return 0, false
		}
		if typ = v >> 2; typ == mbStuffing {
			continue
		}
		m.pattern = uint32(v & 3)
		m.intra = typ >= mbIntra
		m.four = typ == mbInter4
		return typ, true
	}
	return 0, false
}

func (s *state) readPattern(m *macroblock) bool {
	v, ok := s.bits.next(s.tables.pattern[:], patternBits)
	if !m.intra {
		v ^= 15
	}
	m.pattern |= uint32(v) << 2
	return ok
}

// macroblock decodes a macroblock of a picture that isn't a B picture.
func (s *state) macroblock() bool {
	b := &s.bits
	m := &s.mb
	*m = macroblock{}
	typ, ok := s.readType(m)
	if !ok {
		return false
	}
	if m.skipped {
		s.inter(m)
		return true
	}
	if s.typ == pictureS && typ < mbInter4 {
		m.global = b.flag()
	}
	if m.intra {
		m.acPredicted = b.flag()
	}
	if !s.readPattern(m) {
		return false
	}
	m.ownDC = s.quant < s.dcLimit
	if typ == mbInterQ || typ == mbIntraQ {
		s.stepQuant(quantSteps[b.get(2)])
	}
	if s.interlaced {
		if m.intra || m.pattern != 0 {
			m.fieldDCT = b.flag()
		}
		if typ < mbInter4 && !m.global {
			if m.fields = b.flag(); m.fields {
				m.refs[0] = [2]uint8{uint8(b.get(1)), uint8(b.get(1))}
			}
		}
	}
	if m.intra {
		s.pic.blocks[s.at] = blockInfo{}
		return s.intra(m)
	}
	if !s.readVectors(m) {
		return false
	}
	s.inter(m)
	return s.residual(m)
}

// intra decodes the blocks of an intra macroblock.
func (s *state) intra(m *macroblock) bool {
	s.around = [3]*edge{s.edgeAt(1, 0), s.edgeAt(0, 1), s.edgeAt(1, 1)}
	e := &s.edges[s.mbY&1][s.mbX]
	e.at, e.quant = s.at, s.quant
	for i := range 6 {
		if !s.intraBlock(m, i) {
			return false
		}
	}
	return true
}

// residual adds the blocks of a macroblock to its prediction.
func (s *state) residual(m *macroblock) bool {
	if m.pattern == 0 {
		return true
	}
	for i := range 6 {
		if m.pattern>>(5-i)&1 == 0 {
			continue
		}
		rows, ok := s.interCoefs()
		if !ok {
			return false
		}
		dst, stride := s.blockAt(i, m.fieldDCT)
		s.block.Residual(dst, stride, rows, true)
	}
	return true
}

// inter predicts a macroblock of a P picture and keeps what others need of it.
func (s *state) inter(m *macroblock) {
	info := &s.pic.blocks[s.at]
	switch {
	case m.global:
		if !s.split {
			s.keepVectors(m)
		}
		s.predictGlobal()
		return
	case m.skipped:
		*info = blockInfo{flags: infoSkipped}
	}
	s.predict(0, m, false)
}

// predict predicts a macroblock in one direction.
func (s *state) predict(dir int, m *macroblock, second bool) {
	switch {
	case m.four:
		s.predictFour(dir, &m.vectors[dir], second)
	case m.fields:
		s.predictFields(dir, &m.vectors[dir], m.refs[dir], second)
	default:
		s.predictWhole(dir, m.vectors[dir][0], second)
	}
}

// keepVectors sets the blockInfo of a macroblock that isn't skipped.
func (s *state) keepVectors(m *macroblock) {
	info := &s.pic.blocks[s.at]
	*info = blockInfo{}
	v := &m.vectors[0]
	switch {
	case m.intra:
	case m.global:
		a := s.warp.average(s.coded, s.mbX, s.mbY)
		info.vectors = [4][2]int16{a, a, a, a}
	case m.four:
		info.flags = infoFour
		info.vectors = *v
	case m.fields:
		info.flags = infoFields
		info.fields = [2][2]int16{v[0], v[1]}
		info.refs = m.refs[0]
		// Rows of a field are two of the picture, so that the sum is the
		// average for those.
		x := v[0][0] + v[1][0]
		a := [2]int16{x>>1 | x&1, v[0][1] + v[1][1]}
		info.vectors = [4][2]int16{a, a, a, a}
	default:
		info.vectors = [4][2]int16{v[0], v[0], v[0], v[0]}
	}
}

// Types of macroblocks in B pictures, by the zeros before the one of their
// code.
const (
	typeDirect = iota
	typeBoth
	typeBackward
	typeForward
)

// macroblockB decodes a macroblock of a B picture.
func (s *state) macroblockB() bool {
	b := &s.bits
	if s.mbX == 0 {
		s.vectors = [2][2][2]int32{}
	}
	later := s.refs[1]
	later.job.Wait(&later.rows, s.mbY+1)
	if later.pic.blocks[s.at].flags&infoSkipped != 0 {
		s.predictWhole(0, [2]int16{}, false)
		return true
	}
	if b.stuffed() {
		return false
	}
	m := &s.mb
	*m = macroblock{}
	if b.flag() {
		s.direct(m, [2]int32{})
		return true
	}
	noPattern := b.flag()
	typ := 0
	for ; !b.flag(); typ++ {
		if typ == typeForward {
			return false
		}
	}
	if !noPattern {
		m.pattern = b.get(6)
	}
	if typ != typeDirect && m.pattern != 0 && b.flag() {
		s.stepQuant(4*int32(b.get(1)) - 2)
	}
	if s.interlaced {
		if m.pattern != 0 {
			m.fieldDCT = b.flag()
		}
		if typ != typeDirect {
			m.fields = b.flag()
		}
		if m.fields {
			if typ != typeBackward {
				m.refs[0] = [2]uint8{uint8(b.get(1)), uint8(b.get(1))}
			}
			if typ != typeForward {
				m.refs[1] = [2]uint8{uint8(b.get(1)), uint8(b.get(1))}
			}
		}
	}
	if typ == typeDirect {
		var delta [2]int32
		for i := range delta {
			var ok bool
			if delta[i], ok = s.motion(0, 1); !ok {
				return false
			}
		}
		s.direct(m, delta)
		return s.residual(m)
	}
	for dir := range 2 {
		if typ == typeForward-dir || typ == typeBoth {
			if !s.readVectorsB(m, dir) {
				return false
			}
		}
	}
	second := false
	for dir := range 2 {
		if typ == typeForward-dir || typ == typeBoth {
			s.predict(dir, m, second)
			second = true
		}
	}
	return s.residual(m)
}

// readVectorsB reads the vectors of a macroblock of a B picture in one
// direction.
func (s *state) readVectorsB(m *macroblock, dir int) bool {
	from := &s.vectors[dir]
	n := 1
	if m.fields {
		n = 2
	}
	for i := range n {
		y := from[i][1]
		if m.fields {
			y /= 2
		}
		x, ok := s.motion(from[i][0], s.fcode[dir])
		if !ok {
			return false
		}
		if y, ok = s.motion(y, s.fcode[dir]); !ok {
			return false
		}
		m.vectors[dir][i] = [2]int16{int16(x), int16(y)}
		if m.fields {
			y *= 2
		}
		from[i] = [2]int32{x, y}
	}
	if !m.fields {
		from[1] = from[0]
	}
	return true
}

// direct predicts a macroblock with the vectors of the one at the same place
// in the reference picture after it, as far as the time goes (7.6.9.5).
func (s *state) direct(m *macroblock, delta [2]int32) {
	info := &s.refs[1].pic.blocks[s.at]
	scale := func(i int, v [2]int16, since, between int64) {
		for k, d := range delta {
			p := int64(v[k])
			forward := p*since/between + int64(d)
			backward := forward - p
			if d == 0 {
				backward = p * (since - between) / between
			}
			m.vectors[0][i][k], m.vectors[1][i][k] = int16(forward), int16(backward)
		}
	}
	switch {
	case info.flags&infoFields != 0:
		m.fields = true
		for i, v := range info.fields {
			from := int64(info.refs[i])
			shift := int64(i) - from
			if !s.topFirst {
				shift = -shift
			}
			scale(i, v, s.sinceFields+shift, s.allOfFields+shift)
			m.refs[0][i], m.refs[1][i] = info.refs[i], uint8(i)
		}
	case info.flags&infoFour != 0 || s.quarter:
		m.four = true
		for i, v := range info.vectors {
			scale(i, v, s.since, s.between)
		}
	default:
		scale(0, info.vectors[0], s.since, s.between)
	}
	s.predict(0, m, false)
	s.predict(1, m, true)
}
