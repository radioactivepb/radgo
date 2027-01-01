package mpeg4

// The markers that end the first part of a partitioned packet: after the
// vectors, and after the DC coefficients.
const (
	motionMarker     = 0x1f001
	motionMarkerBits = 17
	dcMarker         = 0x6b001
	dcMarkerBits     = 19
)

// partitions decodes the macroblocks before end from a packet with three
// parts: what matters most of all macroblocks, patterns, and coefficients. A
// part that is damaged leaves something of the others.
func (s *state) partitions(end int) {
	start, quant := s.at, s.quant
	if n := end - start; cap(s.parts) < n {
		s.parts = make([]macroblock, n)
	}
	parts := s.parts[:end-start]

	marker, n := uint32(motionMarker), motionMarkerBits
	if s.typ == pictureI {
		marker, n = dcMarker, dcMarkerBits
	}
	for i := range parts {
		s.moveTo(start + i)
		if s.bits.peek(n) == marker {
			parts = parts[:i] // the next packet was lost
			break
		}
		if !s.firstPart(&parts[i]) || s.bits.over() {
			s.moveTo(start)
			return
		}
	}
	// Macroblocks that only fill the packet may be before it.
	fill := typeBits
	if s.typ != pictureI {
		fill++ // a bit that it isn't skipped
	}
	for s.bits.peek(n) != marker && s.bits.peek(fill) == 1 {
		s.bits.skip(fill)
	}
	known := len(parts) // those with a pattern
	if s.bits.get(n) != marker {
		known = 0
	}
	s.setQuant(quant)
	for i := range parts[:known] {
		s.moveTo(start + i)
		if !s.secondPart(&parts[i]) || s.bits.over() {
			known = i
			break
		}
	}
	s.moveTo(start)
	whole := true
	for i := range parts {
		m := &parts[i]
		whole = whole && i < known
		if !whole {
			s.out.damaged = true
			if m.intra {
				return
			}
			m.pattern = 0
		}
		s.setQuant(m.quant)
		if m.intra {
			if whole = s.intra(m); !whole {
				s.conceal() // some of its blocks are missing
			}
		} else {
			s.inter(m)
			whole = s.residual(m) && whole
		}
		whole = whole && !s.bits.over()
		if !whole {
			s.out.damaged = true
		}
		s.finished()
	}
}

// firstPart reads the type and the vectors of a macroblock, or in I pictures
// its DC coefficients.
func (s *state) firstPart(m *macroblock) bool {
	*m = macroblock{}
	typ, ok := s.readType(m)
	if !ok {
		return false
	}
	if s.typ == pictureI {
		s.pic.blocks[s.at] = blockInfo{}
		m.ownDC = s.quant < s.dcLimit
		if typ == mbIntraQ {
			s.stepQuant(quantSteps[s.bits.get(2)])
		}
		m.quant = s.quant
		return s.readDC(m)
	}
	m.changed = typ == mbInterQ || typ == mbIntraQ
	if m.skipped {
		if m.global {
			s.keepVectors(m)
		} else {
			s.pic.blocks[s.at] = blockInfo{flags: infoSkipped}
		}
		return true
	}
	if s.typ == pictureS && typ < mbInter4 {
		m.global = s.bits.flag()
	}
	if m.intra || m.global {
		s.keepVectors(m)
		return true
	}
	return s.readVectors(m)
}

func (s *state) readDC(m *macroblock) bool {
	if !m.ownDC {
		return true
	}
	for i := range m.dc {
		v, ok := s.dcDifference(i)
		if !ok {
			return false
		}
		m.dc[i] = int16(v)
	}
	return true
}

// secondPart reads which blocks of a macroblock have coefficients.
func (s *state) secondPart(m *macroblock) bool {
	if m.skipped {
		m.quant = s.quant
		return true
	}
	if m.intra {
		m.acPredicted = s.bits.flag()
	}
	if !s.readPattern(m) {
		return false
	}
	if s.typ == pictureI {
		return true
	}
	m.ownDC = m.intra && s.quant < s.dcLimit
	if m.changed {
		s.stepQuant(quantSteps[s.bits.get(2)])
	}
	m.quant = s.quant
	return s.readDC(m)
}
