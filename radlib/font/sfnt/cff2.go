package sfnt

import "fmt"

// CFF2 is the outline format of variable OpenType fonts with cubic
// outlines (Noto Sans CJK and Source Han in their variable builds, which
// Fedora installs by default). Its charstrings are Type 2 charstrings
// without widths, endchar, return or the arithmetic operators, plus
// blend and vsindex, which mix in the variation deltas (OpenType 1.9,
// "CFF2 - Compact Font Format (CFF) Version 2").

// cff2MaxStack is the CFF2 argument stack limit (the maxstack default of
// 513 the specification allows at most).
const cff2MaxStack = 513

// readIndex2 parses a CFF2 INDEX, whose count is 32 bits, at d[off:] and
// returns it with the offset just past it.
func readIndex2(d data, off int) (cffIndex, int, error) {
	if off < 0 || off > len(d)-4 {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 INDEX", ErrMalformed)
	}
	c := d.u32(off)
	if c == 0 {
		return cffIndex{}, off + 4, nil
	}
	// Every entry needs at least one offset byte: a count beyond the
	// data is malformed, and checking it first keeps (count+1)*offSize
	// from overflowing an int on 32-bit systems.
	if c > uint32(len(d)) {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 INDEX count", ErrMalformed)
	}
	count := int(c)
	offSize := int(d.u8(off + 4))
	if offSize < 1 || offSize > 4 {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 offset size %d", ErrMalformed, offSize)
	}
	offStart := off + 5
	if count+1 > (len(d)-offStart)/offSize {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 INDEX offsets", ErrMalformed)
	}
	offsets := d.slice(offStart, (count+1)*offSize)
	if offsets == nil {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 INDEX offsets", ErrMalformed)
	}
	idx := cffIndex{count: count, offSize: offSize, offsets: offsets}
	last := idx.offset(count)
	dataStart := offStart + (count+1)*offSize
	idx.payload = d.slice(dataStart, last-1)
	if idx.payload == nil || last < 1 {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF2 INDEX data", ErrMalformed)
	}
	return idx, dataStart + last - 1, nil
}

// parseCFF2 parses a CFF2 table.
func parseCFF2(d data, numGlyphs, unitsPerEm int) (*cffFont, error) {
	if d.u8(0) != 2 {
		return nil, fmt.Errorf("%w: CFF2 version %d", ErrUnsupported, d.u8(0))
	}
	hdrSize, topLen := int(d.u8(2)), int(d.u16(3))
	topData := d.slice(hdrSize, topLen)
	if hdrSize < 5 || topData == nil {
		return nil, fmt.Errorf("%w: CFF2 header", ErrMalformed)
	}
	top, err := parseDictV(topData, true, nil)
	if err != nil {
		return nil, err
	}
	c := &cffFont{numGlyphs: numGlyphs, v2: true}
	if c.gsubrs, _, err = readIndex2(d, hdrSize+topLen); err != nil {
		return nil, err
	}
	c.scale = fontMatrixScale(top[1207], unitsPerEm)
	csOff, ok := top.int(17, 0)
	if !ok {
		return nil, fmt.Errorf("%w: CFF2 CharStrings", ErrMissing)
	}
	if c.charStrings, _, err = readIndex2(d, csOff); err != nil {
		return nil, err
	}
	if c.charStrings.count < numGlyphs {
		c.numGlyphs = c.charStrings.count
	}
	if vo, ok := top.int(24, 0); ok {
		// The vstore operand points at a 16-bit length, then the
		// ItemVariationStore.
		n := int(d.u16(vo))
		vs := d.slice(vo+2, n)
		if vs == nil {
			return nil, fmt.Errorf("%w: CFF2 VariationStore", ErrMalformed)
		}
		if c.vstore, err = parseVarStore(vs); err != nil {
			return nil, err
		}
	}
	// A CFF2 font always has an FDArray, of one Font DICT at least.
	fdaOff, ok := top.int(1236, 0)
	if !ok {
		return nil, fmt.Errorf("%w: CFF2 FDArray", ErrMissing)
	}
	fda, _, err := readIndex2(d, fdaOff)
	if err == nil {
		err = checkFDArray(fda, len(d))
	}
	if err != nil {
		return nil, err
	}
	if fda.count == 0 || fda.count > 256 {
		return nil, fmt.Errorf("%w: CFF2 FDArray of %d", ErrMalformed, fda.count)
	}
	for i := 0; i < fda.count; i++ {
		fd, err := parseDictV(fda.get(i), true, nil)
		if err != nil {
			return nil, err
		}
		var subrs cffIndex
		vsindex := 0
		size, ok1 := fd.int(18, 0)
		poff, ok2 := fd.int(18, 1)
		if ok1 && ok2 {
			priv, err := parseDictV(d.slice(poff, size), true, c.vstore)
			if err != nil {
				return nil, err
			}
			if so, ok := priv.int(19, 0); ok {
				if subrs, _, err = readIndex2(d, poff+so); err != nil {
					return nil, err
				}
			}
			vsindex, _ = priv.int(22, 0)
		}
		c.fdSubrs = append(c.fdSubrs, subrs)
		c.fdVsindex = append(c.fdVsindex, vsindex)
	}
	if fdsOff, ok := top.int(1237, 0); ok {
		c.fdFormat = d.u8(fdsOff)
		c.fdSelect = d.from(fdsOff + 1)
		if c.fdSelect == nil || c.fdFormat != 0 && c.fdFormat != 3 && c.fdFormat != 4 {
			return nil, fmt.Errorf("%w: FDSelect format %d", ErrUnsupported, c.fdFormat)
		}
		c.fdSorted = fdSelectSorted(int(c.fdFormat), c.fdSelect)
	} else if fda.count > 1 {
		return nil, fmt.Errorf("%w: CFF2 FDSelect", ErrMissing)
	}
	return c, nil
}

// fdIndex returns glyph g's Font DICT index, or -1.
func (c *cffFont) fdIndex(g int) int {
	if c.v2 && c.fdSelect == nil {
		return 0
	}
	return fdSelectLookup(int(c.fdFormat), c.fdSelect, g, c.fdSorted)
}

// defaultVsindex returns the vsindex glyph g starts with: its Private
// DICT's, else 0.
func (c *cffFont) defaultVsindex(g int) int {
	if fd := c.fdIndex(g); fd >= 0 && fd < len(c.fdVsindex) {
		return c.fdVsindex[fd]
	}
	return 0
}

// blend runs the blend operator: of the n*(k+1) operands below n, where
// k is the number of regions of the current ItemVariationData, the first
// n are the default values and the rest their deltas, k for each. It
// leaves the n blended values.
func (t *t2) blend() error {
	if t.n < 1 {
		return t.err("blend")
	}
	t.n--
	n := int(t.stack[t.n])
	var regions data
	k := 0
	if t.c.vstore != nil {
		regions, k = t.c.vstore.DataRegions(t.vsindex)
		if k < 0 {
			return t.err("vsindex")
		}
	} else if t.vsindex != 0 {
		return t.err("vsindex")
	}
	if n < 0 || n > t.n || n*(k+1) > t.n {
		return t.err("blend")
	}
	base := t.n - n*(k+1)
	if t.scalars != nil && k > 0 {
		for i := 0; i < n; i++ {
			v := t.stack[base+i]
			deltas := t.stack[base+n+i*k : base+n+(i+1)*k]
			for j, dv := range deltas {
				r := int(regions.u16(2 * j))
				if r < len(t.scalars) {
					v += dv * t.scalars[r]
				}
			}
			t.stack[base+i] = v
		}
	}
	t.n = base + n
	return nil
}
