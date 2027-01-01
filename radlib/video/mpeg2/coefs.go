package mpeg2

// dcDifference reads the difference of a DC coefficient to the one before.
func (s *slice) dcDifference(chroma int) (int32, bool) {
	b := &s.bits
	b.fill()
	c := s.tables.dc[chroma][b.cache>>(64-dcBits)]
	b.skip(int(c.size))
	n := int(c.value)
	if n == 0 {
		return 0, c.size != 0
	}
	v := int32(b.cache >> (64 - n))
	b.skip(n)
	if v>>(n-1) == 0 {
		v -= 1<<n - 1
	}
	return v, true
}

// intraCoefs reads the coefficients of a block of an intra macroblock. It
// returns a bit for each row that may have any.
func (s *slice) intraCoefs(i int) (uint8, bool) {
	p := plane(i)
	matrix := 0
	if p > 0 {
		matrix = 2
	}
	diff, ok := s.dcDifference(matrix / 2)
	if !ok {
		return 0, false
	}
	s.dc[p] += diff
	dc := s.dc[p] << (3 - s.dcPrecision)
	s.block.Coefs[0] = dc
	if s.typ == pictureD {
		return 1, true
	}
	return s.coefs(0, uint32(dc), &s.matrices[matrix], &s.tables.coefs[s.intraTable], 0)
}

// interCoefs is intraCoefs for other macroblocks.
func (s *slice) interCoefs(i int) (uint8, bool) {
	matrix := 1
	if i >= 4 {
		matrix = 3
	}
	b := &s.bits
	b.fill()
	if b.cache>>63 == 0 {
		return s.coefs(-1, 0, &s.matrices[matrix], &s.tables.coefs[0], 1)
	}
	// The first coefficient can't be the end, so that a 1 has another
	// meaning there: the level 1.
	v := 3 * int32(s.matrices[matrix][0]) * s.scale >> 5
	if s.mpeg1 {
		v = odd(v)
	}
	if b.cache>>62&1 != 0 {
		v = -min(v, 2048)
	} else {
		v = min(v, 2047)
	}
	b.skip(2)
	s.block.Coefs[0] = v
	return s.coefs(0, uint32(v), &s.matrices[matrix], &s.tables.coefs[0], 1)
}

// odd makes a positive number odd, as MPEG-1 does so that all decoders round
// the same way.
func odd(v int32) int32 {
	if v == 0 {
		return 0
	}
	return (v - 1) | 1
}

// coefs reads the coefficients after n in the order of the scan and
// multiplies them. sum is the sum of those before; inter is 1 if the block
// isn't an intra block.
func (s *slice) coefs(n int, sum uint32, matrix *[64]uint8, table *coefTable, inter int32) (uint8, bool) {
	b := s.bits
	scan, scale, mpeg1 := &s.scan, s.scale, s.mpeg1
	rows := uint8(1)
	for {
		b.fill()
		var c coef
		if v := b.cache >> 48; v >= 1024 {
			c = table.short[v>>6]
		} else {
			c = table.long[v]
		}
		b.cache <<= (c.size - 1) & 63
		sign := int32(int64(b.cache) >> 63)
		b.cache <<= 1
		b.n -= int(c.size)
		level := int32(c.level)
		n += int(c.run) + 1
		if n > 63 {
			if c.run == runEnd {
				break
			}
			ok := c.run == runEscape
			if ok {
				n -= runEscape + 1
				var run int
				run, level = b.escape(mpeg1)
				n += run + 1
				sign = level >> 31
				level = (level ^ sign) - sign
			}
			if !ok || n > 63 || level == 0 {
				s.block.Coefs = [64]int32{}
				return 0, false
			}
		}
		v := (2*level + inter) * int32(matrix[n]) * scale >> 5
		if mpeg1 {
			v = odd(v)
		}
		v = min(v, 2047-sign)
		sum ^= uint32(v)
		pos := scan[n]
		s.block.Coefs[pos&63] = (v ^ sign) - sign
		rows |= 1 << (pos & 7)
	}
	s.bits = b
	if !mpeg1 && sum&1 == 0 {
		// So that all decoders round the same way (7.4.4).
		s.block.Coefs[63] ^= 1
		rows |= 1 << 7
	}
	return rows, true
}

// escape reads a run and a level that have no code of their own.
func (b *bitReader) escape(mpeg1 bool) (run int, level int32) {
	run = int(b.get(6))
	if !mpeg1 {
		return run, int32(b.get(12)<<20) >> 20
	}
	level = int32(b.get(8)<<24) >> 24
	switch level {
	case 0:
		level = int32(b.get(8))
	case -128:
		level = int32(b.get(8)) - 256
	}
	return run, level
}
