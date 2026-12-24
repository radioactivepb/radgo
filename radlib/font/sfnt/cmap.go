package sfnt

// cmapTable is the chosen Unicode subtable of the cmap table.
type cmapTable struct {
	sub    data
	format uint16
	symbol bool // Windows symbol encoding: characters live at U+F000+code
}

// cmapScore ranks a cmap subtable by its encoding record and format, the
// higher the better; 0 is a format this package does not read.
func cmapScore(pid, eid, format uint16) int {
	score := 0
	switch {
	case pid == 3 && eid == 10, pid == 0 && (eid == 4 || eid == 6):
		score = 50
	case pid == 3 && eid == 1, pid == 0 && eid <= 3:
		score = 40
	case pid == 0:
		score = 30
	case pid == 3 && eid == 0:
		score = 20
	case pid == 1 && eid == 0:
		score = 10
	}
	switch format {
	case 12, 13:
		return score + 5
	case 4:
		return score + 3
	case 0, 6:
		return score + 1
	}
	return 0 // format 14 (variation sequences), 2, 8, 10: not here
}

// parseCmap picks the best Unicode subtable: full-repertoire formats 12
// and 13 first, then BMP format 4, then anything Unicode, then symbol.
func parseCmap(c data) cmapTable {
	n := int(c.u16(2))
	best, bestScore := cmapTable{}, 0
	for i := 0; i < n && 4+8*i+8 <= len(c); i++ {
		pid, eid := c.u16(4+8*i), c.u16(6+8*i)
		sub := c.from(int(c.u32(8 + 8*i)))
		if sub == nil {
			continue
		}
		format := sub.u16(0)
		score := cmapScore(pid, eid, format)
		if score > bestScore {
			best, bestScore = cmapTable{sub: sub, format: format, symbol: pid == 3 && eid == 0}, score
		}
	}
	return best
}

func (c cmapTable) lookup(r rune) GlyphID {
	if c.sub == nil || r < 0 {
		return 0
	}
	if c.symbol {
		if g := c.lookupCode(uint32(r)); g != 0 {
			return g
		}
		if r < 0x100 {
			return c.lookupCode(0xf000 + uint32(r))
		}
		return 0
	}
	return c.lookupCode(uint32(r))
}

func (c cmapTable) lookupCode(r uint32) GlyphID {
	s := c.sub
	switch c.format {
	case 0:
		if r < 256 {
			return GlyphID(s.u8(6 + int(r)))
		}
	case 4:
		return cmap4(s, r)
	case 6:
		first, count := uint32(s.u16(6)), uint32(s.u16(8))
		if r >= first && r < first+count {
			return GlyphID(s.u16(10 + 2*int(r-first)))
		}
	case 12, 13:
		// Clamp the group count to the table; compared in 64 bits so
		// that a count of 2^31 or more is not negative on 32-bit.
		n := (len(s) - 16) / 12
		if c := int64(s.u32(12)); c < int64(n) {
			n = int(c)
		}
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			g := 16 + 12*m
			start, end := s.u32(g), s.u32(g+4)
			switch {
			case r < start:
				hi = m
			case r > end:
				lo = m + 1
			default:
				// In 64 bits so that a start glyph near 2^32 cannot
				// wrap to a small ID.
				id := uint64(s.u32(g + 8))
				if c.format == 12 {
					id += uint64(r - start)
				}
				if id > 0xffff { // glyph IDs are 16 bits; don't wrap
					return 0
				}
				return GlyphID(id)
			}
		}
	}
	return 0
}

func cmap4(s data, r uint32) GlyphID {
	if r > 0xffff {
		return 0
	}
	segX2 := int(s.u16(6))
	segs := segX2 / 2
	if segs == 0 || 14+4*segX2+2 > len(s) {
		return 0
	}
	endOff, startOff := 14, 16+segX2
	deltaOff, rangeOff := 16+2*segX2, 16+3*segX2
	lo, hi := 0, segs
	for lo < hi {
		m := (lo + hi) / 2
		end := uint32(s.u16(endOff + 2*m))
		if r > end {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= segs {
		return 0
	}
	start := uint32(s.u16(startOff + 2*lo))
	if r < start {
		return 0
	}
	delta := s.u16(deltaOff + 2*lo)
	ro := int(s.u16(rangeOff + 2*lo))
	if ro == 0 {
		return GlyphID(uint16(r) + delta)
	}
	g := s.u16(rangeOff + 2*lo + ro + 2*int(r-start))
	if g == 0 {
		return 0
	}
	return GlyphID(g + delta)
}
