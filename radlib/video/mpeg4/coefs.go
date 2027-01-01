package mpeg4

// edge is what the blocks after an intra macroblock are predicted from.
type edge struct {
	at    int // the number of the macroblock, -1 for none
	quant int32
	dc    [6]int32
	// rows and columns are the first ones of each block, quantized.
	rows, columns [6][8]int16
}

// edgeAt returns the edge of the macroblock that is dx to the left and dy
// above, nil if it isn't an intra macroblock of this packet.
func (s *state) edgeAt(dx, dy int) *edge {
	at := s.at - dx - dy*s.mbW
	if s.mbX < dx || at < s.first {
		return nil
	}
	if e := &s.edges[(s.mbY-dy)&1][s.mbX-dx]; e.at == at {
		return e
	}
	return nil
}

// dcDifference reads the difference of a DC coefficient to its prediction.
func (s *state) dcDifference(i int) (int32, bool) {
	n, ok := s.bits.next(s.tables.dc[i>>2][:], dcBits)
	if !ok {
		return 0, false
	}
	v := s.bits.signed(n)
	return v, n <= 8 || s.bits.flag()
}

// noDC is the DC coefficient of blocks that there are none of.
const noDC = 1024

// intraBlock reads the coefficients of a block of an intra macroblock and puts
// its samples in their place.
func (s *state) intraBlock(m *macroblock, i int) bool {
	own := &s.edges[s.mbY&1][s.mbX]
	left, above, corner := s.around[0], s.around[1], s.around[2]
	l, a, c := i, i, i // the blocks of these
	if i < 4 {
		l, a, c = i^1, i^2, i^3
		if i&1 != 0 {
			left, corner = own, above
		}
		if i&2 != 0 {
			above = own
			if corner = s.around[0]; i&1 != 0 {
				corner = own
			}
		}
	}
	dc := func(e *edge, i int) int32 {
		if e == nil {
			return noDC
		}
		return e.dc[i]
	}
	// The neighbor to predict from is the one in whose direction the image
	// changes less.
	dcLeft, dcAbove, dcCorner := dc(left, l), dc(above, a), dc(corner, c)
	fromAbove := abs(dcLeft-dcCorner) < abs(dcCorner-dcAbove)
	from, block, predicted := left, l, dcLeft
	if fromAbove {
		from, block, predicted = above, a, dcAbove
	}

	t := &s.block.Coefs
	n, used := -1, 0
	if m.ownDC {
		diff := int32(m.dc[i])
		if !s.split {
			var ok bool
			if diff, ok = s.dcDifference(i); !ok {
				return false
			}
		}
		t[0] = diff
		n = 0
	}
	if m.pattern>>(5-i)&1 != 0 {
		scan := &s.scans[scanZigzag]
		if s.alternate || m.acPredicted && !fromAbove {
			scan = &s.scans[scanDown]
		} else if m.acPredicted {
			scan = &s.scans[scanAcross]
		}
		var ok bool
		if used, ok = s.intraCoefs(n, scan); !ok {
			*t = [64]int32{}
			return false
		}
	}
	if m.acPredicted && from != nil {
		line, step := &from.columns[block], 1
		if fromAbove {
			line, step = &from.rows[block], 8
		}
		for k := 1; k < 8; k++ {
			v := int32(line[k])
			if v == 0 {
				continue
			}
			if from.quant != s.quant {
				v = divide(v*from.quant, s.quant)
			}
			pos := k * step
			if t[pos] == 0 {
				s.used[used&127] = uint8(pos)
				used++
			}
			t[pos] = max(-2048, min(2047, t[pos]+v))
		}
	}
	scale := s.dcScale[i>>2]
	v := (t[0] + (predicted+scale/2)/scale) * scale
	t[0] = max(-2048, min(2047, v))
	own.dc[i] = max(0, t[0])
	row, column := &own.rows[i], &own.columns[i]
	for k := 1; k < 8; k++ {
		row[k], column[k] = int16(t[8*k]), int16(t[k])
	}

	rows := uint8(1)
	quant := s.quant
	if s.matrix {
		sum := t[0]
		for _, pos := range s.used[:used] {
			pos &= 63
			if pos == 0 {
				continue
			}
			v := t[pos] * int32(s.weights[0][pos]) * quant / 8
			v = max(-2048, min(2047, v))
			t[pos] = v
			sum ^= v
			rows |= 1 << (pos & 7)
		}
		if sum&1 == 0 {
			// So that all decoders round the same way (7.4.4.5).
			t[63] ^= 1
			rows |= 1 << 7
		}
	} else {
		add := (quant - 1) | 1
		for _, pos := range s.used[:used] {
			pos &= 63
			v := t[pos]
			if pos == 0 || v == 0 {
				continue
			}
			sign := v >> 31
			t[pos] = max(-2048, min(2047, 2*quant*v+(add^sign)-sign))
			rows |= 1 << (pos & 7)
		}
	}
	dst, stride := s.blockAt(i, m.fieldDCT)
	s.block.Residual(dst, stride, rows, false)
	return true
}

func abs(v int32) int32 { return max(v, -v) }

// divide divides by a positive number and rounds to the nearest, halves away
// from zero.
func divide(a, b int32) int32 {
	if a < 0 {
		return -((-a + b/2) / b)
	}
	return (a + b/2) / b
}

// intraCoefs reads the quantized coefficients after n in the order of the
// scan, and returns how many places of s.used they have.
func (s *state) intraCoefs(n int, scan *[64]uint8) (int, bool) {
	b := s.bits
	table := &s.tables.intra
	used := 0
	for {
		b.fill()
		c := table.find(b.cache)
		var level int32
		if c.run < 64 {
			b.skip(int(c.size) - 1)
			sign := int32(int64(b.cache) >> 63)
			b.skip(1)
			level = (int32(c.level) ^ sign) - sign
		} else {
			var ok bool
			if c, level, ok = s.rareCoef(&b, 0); !ok {
				return 0, false
			}
		}
		n += int(c.run) + 1
		if n > 63 {
			return 0, false
		}
		pos := scan[n]
		s.block.Coefs[pos&63] = level
		s.used[used&127] = pos
		used++
		if c.last != 0 {
			s.bits = b
			return used, true
		}
	}
}

// interCoefs reads the coefficients of a block of another macroblock and
// multiplies them. It returns a bit for each row that may have any.
func (s *state) interCoefs() (uint8, bool) {
	b := s.bits
	table := &s.tables.inter
	scan := &s.scans[scanZigzag]
	if s.alternate {
		scan = &s.scans[scanDown]
	}
	t := &s.block.Coefs
	quant, matrix := s.quant, s.matrix
	add := (quant - 1) | 1
	n, rows, sum := -1, uint8(1), int32(0)
	for {
		b.fill()
		c := table.find(b.cache)
		var level, sign int32
		if c.run < 64 {
			b.skip(int(c.size) - 1)
			sign = int32(int64(b.cache) >> 63)
			b.skip(1)
			level = int32(c.level)
		} else {
			var ok bool
			if c, level, ok = s.rareCoef(&b, 1); !ok {
				*t = [64]int32{}
				return 0, false
			}
			sign = level >> 31
			level = (level ^ sign) - sign
		}
		n += int(c.run) + 1
		if n > 63 {
			*t = [64]int32{}
			return 0, false
		}
		pos := scan[n] & 63
		var v int32
		if matrix {
			v = (2*level + 1) * int32(s.weights[1][pos]) * quant >> 4
		} else {
			v = 2*quant*level + add
		}
		v = min(v, 2047-sign)
		sum ^= v
		t[pos] = (v ^ sign) - sign
		rows |= 1 << (pos & 7)
		if c.last != 0 {
			break
		}
	}
	s.bits = b
	if matrix && sum&1 == 0 {
		t[63] ^= 1
		rows |= 1 << 7
	}
	return rows, true
}

// rareCoef reads a coefficient whose code isn't in the usual table. kind is 0
// for intra blocks and 1 for others.
func (s *state) rareCoef(b *bitReader, kind int) (coef, int32, bool) {
	table := &s.tables.intra
	if kind != 0 {
		table = &s.tables.inter
	}
	c := table.find(b.cache)
	if c.run != runEscape {
		return c, 0, false
	}
	b.skip(int(c.size))
	// What follows is the code of a smaller level, that of a shorter run, or
	// the numbers themselves.
	longer := 0
	switch {
	case !b.flag():
		longer = 1
	case !b.flag():
		longer = 2
	default:
		c.last = uint8(b.get(1))
		c.run = uint8(b.get(6))
		b.get(1)
		level := int32(b.get(12)<<20) >> 20
		b.get(1)
		b.fill()
		return c, level, level != 0
	}
	b.fill()
	c = table.find(b.cache)
	if c.run >= 64 {
		return c, 0, false
	}
	b.skip(int(c.size) - 1)
	level := int32(c.level)
	if longer == 1 {
		level += int32(table.maxLevel[c.last&1][c.run&63])
	} else {
		c.run += table.maxRun[c.last&1][c.level&31] + 1
	}
	if b.flag() {
		level = -level
	}
	return c, level, true
}
