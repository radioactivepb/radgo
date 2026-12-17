package sfnt

// gposKern holds the pair-positioning subtables of the GPOS 'kern'
// feature, in lookup order.
type gposKern struct {
	ok      bool
	lookups []kernLookup
}

// kernLookup is a distinct PairPos lookup: its distinct subtables (format
// 1 or 2 PairPos), in order, and how many lookup list entries name it.
type kernLookup struct {
	subs  []data
	count int
}

// parseGPOSKern reads the 'kern' lookups of a GPOS table. Lookup,
// subtable and pair set offsets may all name the same bytes, so each
// distinct lookup is read, and each distinct subtable checked, once
// (#381): an aliased lookup adds to the count of the first, and a
// subtable repeated within a lookup can never apply after its first
// occurrence did not. The work is linear in the table.
func parseGPOSKern(g data) *gposKern {
	k := &gposKern{}
	if g.u16(0) != 1 {
		return k
	}
	featList := g.from(int(g.u16(6)))
	lookupList := g.from(int(g.u16(8)))
	if featList == nil || lookupList == nil {
		return k
	}
	// Union of the lookups of every 'kern' feature, in lookup order.
	want := map[int]bool{}
	for i, n := 0, int(featList.u16(0)); i < n; i++ {
		rec := 2 + 6*i
		if featList.u32(rec) != tag("kern") {
			continue
		}
		feat := featList.from(int(featList.u16(rec + 4)))
		for j, m := 0, int(feat.u16(2)); j < m; j++ {
			want[int(feat.u16(4+2*j))] = true
		}
	}
	// Tables are suffixes of g, so a length names a position.
	lookupAt := map[int]int{} // lookup position -> index in k.lookups, or -1
	checked := map[int]bool{} // subtable positions that passed pairPosValid
	nLookups := int(lookupList.u16(0))
	for li := 0; li < nLookups; li++ {
		if !want[li] {
			continue
		}
		lk, ok := offset16(lookupList, 2+2*li)
		if !ok {
			return &gposKern{}
		}
		if lk != nil {
			if i, ok := lookupAt[len(lk)]; ok {
				if i >= 0 {
					k.lookups[i].count++
				}
				continue
			}
		}
		typ := lk.u16(0)
		var subs []data
		inLookup := map[int]bool{}
		for si, n := 0, int(lk.u16(4)); si < n; si++ {
			st, ok := offset16(lk, 6+2*si)
			if !ok {
				return &gposKern{}
			}
			t := typ
			if t == 9 && st != nil { // extension
				t = st.u16(2)
				o := int64(st.u32(4))
				if len(st) < 8 || o > int64(len(st)) {
					return &gposKern{}
				}
				if o == 0 {
					continue
				}
				st = st[o:]
			}
			if t != 2 || st == nil || inLookup[len(st)] {
				continue
			}
			inLookup[len(st)] = true
			if !checked[len(st)] {
				if !pairPosValid(st) {
					// HarfBuzz drops the whole GPOS table when any
					// part fails its sanitizer, and then kerns from
					// 'kern'.
					return &gposKern{}
				}
				checked[len(st)] = true
			}
			subs = append(subs, st)
		}
		idx := -1
		if len(subs) > 0 {
			idx = len(k.lookups)
			k.lookups = append(k.lookups, kernLookup{subs: subs, count: 1})
		}
		if lk != nil {
			lookupAt[len(lk)] = idx
		}
	}
	k.ok = len(k.lookups) > 0
	return k
}

func (k *gposKern) kern(a, b GlyphID) int {
	total := 0
	for _, lk := range k.lookups {
		for _, st := range lk.subs {
			if v, ok := pairPos(st, a, b); ok {
				total += v * lk.count
				break
			}
		}
	}
	return total
}

// valueSize returns the byte size of a ValueRecord with the given format.
func valueSize(f uint16) int {
	n := 0
	for ; f != 0; f &= f - 1 {
		n += 2
	}
	return n
}

// xKern reads the horizontal effect of a pair's two value records: the
// first glyph's x advance plus the second glyph's x placement.
func xKern(d data, off int, f1, f2 uint16) int {
	v := 0
	pos := off
	if f1&1 != 0 { // XPlacement of the first glyph: shifts it, not the gap
		pos += 2
	}
	if f1&2 != 0 {
		pos += 2
	}
	if f1&4 != 0 {
		v += int(d.i16(pos))
	}
	if f2&1 != 0 {
		v += int(d.i16(off + valueSize(f1)))
	}
	return v
}

// offset16 follows the 16-bit offset at pos in d. A zero offset is a
// null table, read as empty; ok is false for an offset past the end.
func offset16(d data, pos int) (t data, ok bool) {
	o := int(d.u16(pos))
	if o == 0 {
		return nil, true
	}
	if o > len(d) {
		return nil, false
	}
	return d[o:], true
}

// pairPosValid reports whether a PairPos subtable passes the range checks
// of HarfBuzz's sanitizer: its header, coverage and class definitions,
// and every pair set or class matrix fit. Device tables in the value
// records are not checked; Kern does not read them.
func pairPosValid(st data) bool {
	f1, f2 := st.u16(4), st.u16(6)
	recSize := int64(valueSize(f1) + valueSize(f2))
	switch st.u16(0) {
	case 1:
		n := int(st.u16(8))
		if len(st) < 10+2*n || !coverageValid(st, 2) {
			return false
		}
		for i := 0; i < n; i++ {
			set, ok := offset16(st, 10+2*i)
			if !ok || set != nil && (len(set) < 2 || int64(len(set)) < 2+int64(set.u16(0))*(2+recSize)) {
				return false
			}
		}
	case 2:
		if len(st) < 16 || !coverageValid(st, 2) || !classDefValid(st, 8) || !classDefValid(st, 10) {
			return false
		}
		n := int64(st.u16(12)) * int64(st.u16(14))
		return int64(len(st)) >= 16+n*recSize
	}
	return true
}

// coverageValid reports whether the Coverage table at the offset at pos
// in d fits. Formats other than 1 and 2 pass, as in HarfBuzz.
func coverageValid(d data, pos int) bool {
	c, ok := offset16(d, pos)
	if !ok || c == nil {
		return ok
	}
	switch c.u16(0) {
	case 1:
		return len(c) >= 4 && len(c) >= 4+2*int(c.u16(2))
	case 2:
		return len(c) >= 4 && len(c) >= 4+6*int(c.u16(2))
	}
	return len(c) >= 2
}

// classDefValid reports whether the ClassDef table at the offset at pos
// in d fits. Formats other than 1 and 2 pass, as in HarfBuzz.
func classDefValid(d data, pos int) bool {
	c, ok := offset16(d, pos)
	if !ok || c == nil {
		return ok
	}
	switch c.u16(0) {
	case 1:
		return len(c) >= 6 && len(c) >= 6+2*int(c.u16(4))
	case 2:
		return len(c) >= 4 && len(c) >= 4+6*int(c.u16(2))
	}
	return len(c) >= 2
}

// pairPos looks the pair a, b up in a PairPos subtable that passed
// pairPosValid.
func pairPos(st data, a, b GlyphID) (int, bool) {
	cov, _ := offset16(st, 2)
	ci, ok := coverage(cov, a)
	if !ok {
		return 0, false
	}
	f1, f2 := st.u16(4), st.u16(6)
	recSize := valueSize(f1) + valueSize(f2)
	switch st.u16(0) {
	case 1:
		if ci >= int(st.u16(8)) {
			return 0, false
		}
		set, _ := offset16(st, 10+2*ci)
		n := int(set.u16(0))
		stride := 2 + recSize
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			g := GlyphID(set.u16(2 + stride*m))
			switch {
			case b < g:
				hi = m
			case b > g:
				lo = m + 1
			default:
				return xKern(set, 2+stride*m+2, f1, f2), true
			}
		}
		return 0, false
	case 2:
		cd1, _ := offset16(st, 8)
		cd2, _ := offset16(st, 10)
		c1 := classOf(cd1, a)
		c2 := classOf(cd2, b)
		n1, n2 := int(st.u16(12)), int(st.u16(14))
		if c1 >= n1 || c2 >= n2 {
			return 0, false
		}
		return xKern(st, 16+(c1*n2+c2)*recSize, f1, f2), true
	}
	return 0, false
}

// coverage returns g's index in a Coverage table.
func coverage(c data, g GlyphID) (int, bool) {
	switch c.u16(0) {
	case 1:
		n := int(c.u16(2))
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			v := GlyphID(c.u16(4 + 2*m))
			switch {
			case g < v:
				hi = m
			case g > v:
				lo = m + 1
			default:
				return m, true
			}
		}
	case 2:
		n := int(c.u16(2))
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			r := 4 + 6*m
			start, end := GlyphID(c.u16(r)), GlyphID(c.u16(r+2))
			switch {
			case g < start:
				hi = m
			case g > end:
				lo = m + 1
			default:
				return int(c.u16(r+4)) + int(g-start), true
			}
		}
	}
	return 0, false
}

// classOf returns g's class in a ClassDef table (0 when unlisted).
func classOf(c data, g GlyphID) int {
	switch c.u16(0) {
	case 1:
		start, n := GlyphID(c.u16(2)), int(c.u16(4))
		if g >= start && int(g-start) < n {
			return int(c.u16(6 + 2*int(g-start)))
		}
	case 2:
		n := int(c.u16(2))
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			r := 4 + 6*m
			start, end := GlyphID(c.u16(r)), GlyphID(c.u16(r+2))
			switch {
			case g < start:
				hi = m
			case g > end:
				lo = m + 1
			default:
				return int(c.u16(r + 4))
			}
		}
	}
	return 0
}

// kernTable looks a pair up in a legacy kern table (Microsoft version 0
// or Apple version 1), summing horizontal format 0 subtables.
func kernTable(k data, a, b GlyphID) int {
	if len(k) < 4 {
		return 0
	}
	key := uint32(a)<<16 | uint32(b)
	total := 0
	lookup := func(st data) {
		n := int(st.u16(0))
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			p := 8 + 6*m
			v := st.u32(p)
			switch {
			case key < v:
				hi = m
			case key > v:
				lo = m + 1
			default:
				total += int(st.i16(p + 4))
				return
			}
		}
	}
	if k.u16(0) == 0 { // Microsoft
		off := 4
		for i, n := 0, int(k.u16(2)); i < n && off < len(k); i++ {
			length := int(k.u16(off + 2))
			cov := k.u16(off + 4)
			if cov>>8 == 0 && cov&1 != 0 && cov&(2|4) == 0 { // format 0, horizontal, kerning values
				lookup(k.from(off + 6))
			}
			if length < 6 {
				break
			}
			off += length
		}
		return total
	}
	if k.u32(0) == 0x00010000 { // Apple
		off := 8
		for i, n := 0, int64(k.u32(4)); int64(i) < n && off < len(k); i++ {
			length := int(k.u32(off))
			cov := k.u16(off + 4)
			if cov&0xff == 0 && cov&0xe000 == 0 {
				lookup(k.from(off + 8))
			}
			if length < 8 {
				break
			}
			off += length
		}
	}
	return total
}
