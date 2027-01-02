package sfnt

import (
	"fmt"
	"math"
	"sort"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/internal/varstore"
)

// cffFont holds the parsed parts of a CFF table needed to draw glyphs.
type cffFont struct {
	charStrings cffIndex
	gsubrs      cffIndex
	subrs       cffIndex   // non-CID fonts
	fdSubrs     []cffIndex // CID fonts: local subrs per Font DICT
	fdSelect    data
	fdFormat    uint8
	fdSorted    bool // fdSelect's ranges are in order: binary search applies
	numGlyphs   int
	scale       float32 // FontMatrix scale to font units; 0 means 1
	cid         bool    // CID-keyed
	charset     data    // custom charset: glyph to SID, or to CID in CID fonts
	charsetOff  int     // Top DICT charset operand: 0 to 2 name a predefined one

	// CFF2 (v2): the Font DICTs' default vsindex and the variation
	// store blend reads its region counts from (nil when there is none).
	v2        bool
	fdVsindex []int
	vstore    *varstore.Store

	// std maps StandardEncoding codes to glyphs for seac accents; it is
	// built on the first seac.
	stdOnce sync.Once
	std     [256]uint16
}

// cffIndex is a CFF INDEX structure.
type cffIndex struct {
	count   int
	offSize int
	offsets data // (count+1) offsets of offSize bytes
	payload data // the data block; offsets are 1-based into it
}

// readIndex parses an INDEX at d[off:] and returns it with the offset just
// past it.
func readIndex(d data, off int) (cffIndex, int, error) {
	count := int(d.u16(off))
	if off+2 > len(d) {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF INDEX", ErrMalformed)
	}
	if count == 0 {
		return cffIndex{}, off + 2, nil
	}
	offSize := int(d.u8(off + 2))
	if offSize < 1 || offSize > 4 {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF offset size %d", ErrMalformed, offSize)
	}
	offStart := off + 3
	offsets := d.slice(offStart, (count+1)*offSize)
	if offsets == nil {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF INDEX offsets", ErrMalformed)
	}
	idx := cffIndex{count: count, offSize: offSize, offsets: offsets}
	last := idx.offset(count)
	dataStart := offStart + (count+1)*offSize
	idx.payload = d.slice(dataStart, last-1)
	if idx.payload == nil || last < 1 {
		return cffIndex{}, 0, fmt.Errorf("%w: CFF INDEX data", ErrMalformed)
	}
	return idx, dataStart + last - 1, nil
}

func (x cffIndex) offset(i int) int {
	o := i * x.offSize
	switch x.offSize {
	case 1:
		return int(x.offsets.u8(o))
	case 2:
		return int(x.offsets.u16(o))
	case 3:
		return int(x.offsets.u24(o))
	}
	return int(x.offsets.u32(o))
}

// get returns entry i, or nil.
func (x cffIndex) get(i int) data {
	if i < 0 || i >= x.count {
		return nil
	}
	a, b := x.offset(i), x.offset(i+1)
	if a < 1 || b < a {
		return nil
	}
	return x.payload.slice(a-1, b-a)
}

// dict is a parsed CFF DICT: operator to operands.
type dict map[int][]float64

func parseDict(d data) (dict, error) { return parseDictV(d, false, nil) }

// parseDictV parses a CFF DICT, or with v2 a CFF2 one, which adds the
// operators vsindex (22), blend (23), vstore (24) and maxstack (25).
// Blended operands keep their default values; vs, which may be nil, gives
// the region counts blend needs.
func parseDictV(d data, v2 bool, vs *varstore.Store) (dict, error) {
	out := dict{}
	var ops []float64
	vsindex := 0
	for i := 0; i < len(d); {
		b0 := d[i]
		switch {
		case v2 && b0 == 23: // blend: n defaults, n*k deltas, n
			i++
			k := 0
			if vs != nil {
				if _, k = vs.DataRegions(vsindex); k < 0 {
					return nil, fmt.Errorf("%w: CFF2 DICT vsindex", ErrMalformed)
				}
			}
			if len(ops) < 1 {
				return nil, fmt.Errorf("%w: CFF2 DICT blend", ErrMalformed)
			}
			n := int(ops[len(ops)-1])
			ops = ops[:len(ops)-1]
			if n < 0 || n > len(ops) || n*(k+1) > len(ops) {
				return nil, fmt.Errorf("%w: CFF2 DICT blend", ErrMalformed)
			}
			base := len(ops) - n*(k+1)
			ops = append(ops[:base], ops[base:base+n]...)
			continue
		case v2 && b0 == 22: // vsindex
			i++
			if len(ops) > 0 {
				vsindex = int(ops[0])
			}
			out[22] = ops
			ops = nil
			continue
		case b0 <= 21 || v2 && b0 >= 22 && b0 <= 25:
			op := int(b0)
			i++
			if b0 == 12 {
				op = 1200 + int(d.u8(i))
				i++
			}
			out[op] = ops
			ops = nil
			continue
		case b0 == 28:
			ops = append(ops, float64(d.i16(i+1)))
			i += 3
		case b0 == 29:
			ops = append(ops, float64(int32(d.u32(i+1))))
			i += 5
		case b0 == 30:
			v, n := parseReal(d.from(i + 1))
			ops = append(ops, v)
			i += 1 + n
		case b0 >= 32 && b0 <= 246:
			ops = append(ops, float64(int(b0)-139))
			i++
		case b0 >= 247 && b0 <= 250:
			ops = append(ops, float64((int(b0)-247)*256+int(d.u8(i+1))+108))
			i += 2
		case b0 >= 251 && b0 <= 254:
			ops = append(ops, float64(-(int(b0)-251)*256-int(d.u8(i+1))-108))
			i += 2
		default:
			return nil, fmt.Errorf("%w: CFF DICT byte %d", ErrMalformed, b0)
		}
		if len(ops) > 48 && !v2 || len(ops) > cff2MaxStack {
			return nil, fmt.Errorf("%w: CFF DICT operand stack", ErrMalformed)
		}
	}
	return out, nil
}

// parseReal decodes a DICT real number (nibbles) and returns its value and
// the bytes consumed.
func parseReal(d data) (float64, int) {
	var s []byte
	for i := 0; i < len(d); i++ {
		for _, nib := range [2]byte{d[i] >> 4, d[i] & 15} {
			switch {
			case nib <= 9:
				s = append(s, '0'+nib)
			case nib == 0xa:
				s = append(s, '.')
			case nib == 0xb:
				s = append(s, 'E')
			case nib == 0xc:
				s = append(s, 'E', '-')
			case nib == 0xe:
				s = append(s, '-')
			case nib == 0xf:
				var v float64
				fmt.Sscan(string(s), &v)
				return v, i + 1
			}
		}
	}
	return 0, len(d)
}

func (d dict) int(op, i int) (int, bool) {
	v, ok := d[op]
	if !ok || i >= len(v) {
		return 0, false
	}
	return int(v[i]), true
}

// privateDictBudget bounds the total bytes of distinct Private DICTs that
// Parse and Subset read from a CFF table, as a multiple of the table's
// length. Real fonts' Private DICTs (with their Subrs) are disjoint parts
// of the table, so they stay under 1.
const privateDictBudget = 2

// checkFDArray reports an error when the Font DICTs of an FDArray INDEX
// total more than privateDictBudget times the table (tableLen bytes).
// INDEX offsets need not increase, so entries may alias or overlap and
// every Font DICT could span the whole payload (#390); real fonts' Font
// DICTs are disjoint and total under the INDEX's payload.
func checkFDArray(x cffIndex, tableLen int) error {
	budget := int64(privateDictBudget) * int64(tableLen)
	for i := 0; i < x.count; i++ {
		if budget -= int64(len(x.get(i))); budget < 0 {
			return fmt.Errorf("%w: CFF Font DICTs overlap", ErrMalformed)
		}
	}
	return nil
}

func parseCFF(d data, numGlyphs, unitsPerEm int) (*cffFont, error) {
	if d.u8(0) != 1 {
		return nil, fmt.Errorf("%w: CFF version %d", ErrUnsupported, d.u8(0))
	}
	off := int(d.u8(2))
	_, off, err := readIndex(d, off) // Name INDEX
	if err != nil {
		return nil, err
	}
	topIdx, off, err := readIndex(d, off)
	if err != nil {
		return nil, err
	}
	_, off, err = readIndex(d, off) // String INDEX
	if err != nil {
		return nil, err
	}
	c := &cffFont{numGlyphs: numGlyphs}
	if c.gsubrs, _, err = readIndex(d, off); err != nil {
		return nil, err
	}
	top, err := parseDict(topIdx.get(0))
	if err != nil {
		return nil, err
	}
	if t, ok := top.int(1206, 0); ok && t != 2 {
		return nil, fmt.Errorf("%w: CFF charstring type %d", ErrUnsupported, t)
	}
	c.scale = fontMatrixScale(top[1207], unitsPerEm)
	csOff, ok := top.int(17, 0)
	if !ok {
		return nil, fmt.Errorf("%w: CFF CharStrings", ErrMissing)
	}
	if c.charStrings, _, err = readIndex(d, csOff); err != nil {
		return nil, err
	}
	if c.charStrings.count < numGlyphs {
		c.numGlyphs = c.charStrings.count
	}
	// Up to 65535 Font DICTs may name the same Private DICT, or
	// overlapping ones nearly the size of the table (#275). Each distinct
	// one is parsed once, and their total size is held to
	// privateDictBudget times the table: real fonts' Private DICTs are
	// disjoint, so they never come near it.
	type privKey struct{ off, size int }
	privSeen := map[privKey]cffIndex{}
	privBudget := privateDictBudget * len(d)
	privateSubrs := func(pd dict) (cffIndex, error) {
		size, ok1 := pd.int(18, 0)
		poff, ok2 := pd.int(18, 1)
		if !ok1 || !ok2 {
			return cffIndex{}, nil
		}
		k := privKey{poff, size}
		if x, ok := privSeen[k]; ok {
			return x, nil
		}
		pd2 := d.slice(poff, size)
		if privBudget -= len(pd2); privBudget < 0 {
			return cffIndex{}, fmt.Errorf("%w: CFF Private DICTs overlap", ErrMalformed)
		}
		priv, err := parseDict(pd2)
		if err != nil {
			return cffIndex{}, err
		}
		so, ok := priv.int(19, 0)
		if !ok {
			privSeen[k] = cffIndex{}
			return cffIndex{}, nil
		}
		x, _, err := readIndex(d, poff+so)
		if err == nil {
			privSeen[k] = x
		}
		return x, err
	}
	if co, ok := top.int(15, 0); ok {
		c.charsetOff = co
		if co > 2 {
			c.charset = d.from(co)
		}
	}
	if _, cid := top[1230]; cid {
		c.cid = true
		fdaOff, ok1 := top.int(1236, 0)
		fdsOff, ok2 := top.int(1237, 0)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%w: CID font without FDArray/FDSelect", ErrMalformed)
		}
		fda, _, err := readIndex(d, fdaOff)
		if err == nil {
			err = checkFDArray(fda, len(d))
		}
		if err != nil {
			return nil, err
		}
		for i := 0; i < fda.count; i++ {
			fd, err := parseDict(fda.get(i))
			if err != nil {
				return nil, err
			}
			s, err := privateSubrs(fd)
			if err != nil {
				return nil, err
			}
			c.fdSubrs = append(c.fdSubrs, s)
		}
		c.fdFormat = d.u8(fdsOff)
		c.fdSelect = d.from(fdsOff + 1)
		if c.fdFormat != 0 && c.fdFormat != 3 {
			return nil, fmt.Errorf("%w: FDSelect format %d", ErrUnsupported, c.fdFormat)
		}
		c.fdSorted = fdSelectSorted(int(c.fdFormat), c.fdSelect)
	} else if c.subrs, err = privateSubrs(top); err != nil {
		return nil, err
	}
	return c, nil
}

// fontMatrixScale returns the factor from charstring units to font units
// for a FontMatrix, or 0 for none. The matrix is normally 1/unitsPerEm
// written as a short decimal (Inter has 0.00048828 for 1/2048), and
// FreeType and HarfBuzz then draw in plain font units: so must this, or
// every coordinate is off by a few thousandths. FreeType does the same
// test, rounding the em the matrix implies. A matrix that implies another
// em scales the outlines; a degenerate one is ignored.
func fontMatrixScale(m []float64, unitsPerEm int) float32 {
	if len(m) != 6 || !(m[0] > 0) || math.IsInf(m[0], 0) {
		return 0
	}
	if math.Round(1/m[0]) == float64(unitsPerEm) {
		return 0
	}
	s := m[0] * float64(unitsPerEm)
	if s < 1.0/64 || s > 64 {
		return 0
	}
	return float32(s)
}

// stdEncodingSID maps each code of the Standard Encoding to its standard
// string ID, 0 for none (CFF specification, appendix B; the same table as
// HarfBuzz's standard_encoding_to_sid).
var stdEncodingSID = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
	17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32,
	33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48,
	49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60, 61, 62, 63, 64,
	65, 66, 67, 68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79, 80,
	81, 82, 83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 96, 97, 98, 99, 100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110,
	0, 111, 112, 113, 114, 0, 115, 116, 117, 118, 119, 120, 121, 122, 0, 123,
	0, 124, 125, 126, 127, 128, 129, 130, 131, 0, 132, 133, 0, 134, 135, 136,
	137, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 138, 0, 139, 0, 0, 0, 0, 140, 141, 142, 143, 0, 0, 0, 0,
	0, 144, 0, 0, 0, 145, 0, 0, 146, 147, 148, 149, 0, 0, 0, 0,
}

// stdGlyph returns the glyph a seac operand (a Standard Encoding code)
// names, or 0. As in HarfBuzz, it is the first glyph whose charset entry
// carries the code's SID; with the predefined ISOAdobe charset glyph IDs
// are SIDs.
func (c *cffFont) stdGlyph(code int) int {
	if code < 0 || code > 255 || stdEncodingSID[code] == 0 {
		return 0
	}
	sid := int(stdEncodingSID[code])
	if c.charset == nil {
		if c.charsetOff == 0 && code <= 228 {
			return sid
		}
		return 0
	}
	c.stdOnce.Do(func() {
		var codeOf [256]int // SID (at most 149) to code
		for code, sid := range stdEncodingSID {
			if sid != 0 {
				codeOf[sid] = code
			}
		}
		charsetEach(c.charset, c.numGlyphs, func(g, sid int) {
			if sid > 0 && sid < len(codeOf) && codeOf[sid] != 0 && c.std[codeOf[sid]] == 0 {
				c.std[codeOf[sid]] = uint16(g)
			}
		})
	})
	return int(c.std[code])
}

// charsetEach calls fn with every glyph from 1 to n-1 that charset cs
// (format 0, 1 or 2) covers and its SID or CID.
func charsetEach(cs data, n int, fn func(g, id int)) {
	switch cs.u8(0) {
	case 0:
		for g := 1; g < n && 2*g+1 <= len(cs); g++ {
			fn(g, int(cs.u16(1+2*(g-1))))
		}
	case 1, 2:
		w := 1
		if cs.u8(0) == 2 {
			w = 2
		}
		g := 1
		for p := 1; g < n && p+2+w <= len(cs); p += 2 + w {
			first, left := int(cs.u16(p)), int(cs.u8(p+2))
			if w == 2 {
				left = int(cs.u16(p + 2))
			}
			for i := 0; i <= left && g < n; i++ {
				fn(g, first+i)
				g++
			}
		}
	}
}

// cidOf maps a glyph of a CID-keyed font to its CID through the charset
// (identity when there is none).
func (c *cffFont) cidOf(g int) int {
	if g == 0 || c.charset == nil {
		return g
	}
	return charsetLookup(c.charset, g)
}

// charsetLookup maps a glyph to its SID (name-keyed) or CID through a
// charset in format 0, 1 or 2; it returns g when the charset does not
// cover it.
func charsetLookup(cs data, g int) int {
	switch cs.u8(0) {
	case 0:
		return int(cs.u16(1 + 2*(g-1)))
	case 1, 2:
		w := 1
		if cs.u8(0) == 2 {
			w = 2
		}
		gid := 1
		for p := 1; p+2+w <= len(cs); p += 2 + w {
			first := int(cs.u16(p))
			left := int(cs.u8(p + 2))
			if w == 2 {
				left = int(cs.u16(p + 2))
			}
			if g <= gid+left {
				return first + g - gid
			}
			gid += left + 1
		}
	}
	return g
}

// fdSelectRanges returns the layout of an FDSelect in format 3 or 4
// (fdsel without its format byte): the number of ranges the lookup
// reads, where the first range record starts, the record size, and the
// size of a glyph ID. ok is false for other formats.
func fdSelectRanges(format int, fdsel data) (n, start, rec, gidSize int, ok bool) {
	switch format {
	case 3:
		return int(fdsel.u16(0)), 2, 3, 2, true
	case 4: // CFF2: 32-bit range count and glyph IDs, 16-bit FD indexes
		n = int(fdsel.u32(0))
		// Only ranges whose record and the next range's first glyph
		// are inside the data count.
		if len(fdsel) < 14 {
			return 0, 4, 6, 4, true
		}
		return min(n, (len(fdsel)-14)/6+1), 4, 6, 4, true
	}
	return 0, 0, 0, 0, false
}

// rangeFirst returns the first glyph of range i (i == n is the sentinel).
func rangeFirst(fdsel data, start, rec, gidSize, i int) int {
	if gidSize == 4 {
		return int(fdsel.u32(start + rec*i))
	}
	return int(fdsel.u16(start + rec*i))
}

// rangeFD returns the Font DICT index of range i.
func rangeFD(fdsel data, start, rec, gidSize, i int) int {
	if gidSize == 4 {
		return int(fdsel.u16(start + rec*i + 4))
	}
	return int(fdsel.u8(start + rec*i + 2))
}

// fdSelectSorted reports whether the ranges of an FDSelect in format 3
// or 4, the sentinel included, start at glyphs in non-decreasing order,
// as the CFF and CFF2 specifications require. Then a binary search
// finds the same range as a scan from the start; a font that breaks the
// rule is scanned.
func fdSelectSorted(format int, fdsel data) bool {
	n, start, rec, gs, ok := fdSelectRanges(format, fdsel)
	if !ok {
		return false
	}
	for i := 0; i < n; i++ {
		if rangeFirst(fdsel, start, rec, gs, i) > rangeFirst(fdsel, start, rec, gs, i+1) {
			return false
		}
	}
	return true
}

// fdSelectLookup returns a glyph's Font DICT index from an FDSelect in
// format 0, 3 or (CFF2) 4 (fdsel without its format byte), or -1: the
// first range that holds g. sorted is fdSelectSorted's result.
func fdSelectLookup(format int, fdsel data, g int, sorted bool) int {
	if format == 0 {
		if g < len(fdsel) {
			return int(fdsel[g])
		}
		return -1
	}
	n, start, rec, gs, ok := fdSelectRanges(format, fdsel)
	if !ok {
		return -1
	}
	if sorted {
		// The range holding g, if any, is the last one starting at or
		// before g (#198: format 4 has up to 65,535 ranges, and this
		// runs twice per LoadGlyph).
		i := sort.Search(n, func(i int) bool { return rangeFirst(fdsel, start, rec, gs, i) > g }) - 1
		if i >= 0 && g < rangeFirst(fdsel, start, rec, gs, i+1) {
			return rangeFD(fdsel, start, rec, gs, i)
		}
		return -1
	}
	for i := 0; i < n; i++ {
		if g >= rangeFirst(fdsel, start, rec, gs, i) && g < rangeFirst(fdsel, start, rec, gs, i+1) {
			return rangeFD(fdsel, start, rec, gs, i)
		}
	}
	return -1
}

// localSubrs returns the local subroutines for glyph g.
func (c *cffFont) localSubrs(g int) cffIndex {
	if c.fdSubrs == nil {
		return c.subrs
	}
	fd := c.fdIndex(g)
	if fd < 0 || fd >= len(c.fdSubrs) {
		return cffIndex{}
	}
	return c.fdSubrs[fd]
}

func subrBias(n int) int {
	switch {
	case n < 1240:
		return 107
	case n < 33900:
		return 1131
	}
	return 32768
}

// t2 runs Type 2 charstrings.
type t2 struct {
	c        *cffFont
	inSeac   bool   // drawing the base or accent of a seac
	seacOut  *[]int // when set, seac records its two glyphs here instead
	o        *Outline
	gsubrs   cffIndex
	lsubrs   cffIndex
	stack    [cff2MaxStack]float32
	max      int // stack limit: 48 for CFF, cff2MaxStack for CFF2
	n        int
	x, y     float32
	nStems   int
	sawWidth bool
	open     bool
	trans    [32]float32
	scale    float32
	ops      int
	vsindex  int       // CFF2: ItemVariationData blend uses
	scalars  []float32 // CFF2: each region's scalar; nil draws the default
}

// init sets t up to run glyph g's charstring into o at the variation
// region scalars sc (nil for the default instance).
func (t *t2) init(c *cffFont, g int, o *Outline, sc []float32) {
	*t = t2{c: c, o: o, gsubrs: c.gsubrs, lsubrs: c.localSubrs(g), scale: c.scale, max: 48}
	if c.v2 {
		// CFF2 charstrings have no advance width operand, and a
		// longer stack.
		t.max, t.sawWidth, t.scalars = cff2MaxStack, true, sc
		t.vsindex = c.defaultVsindex(g)
	}
}

func (c *cffFont) load(g int, o *Outline, sc []float32) error {
	if g >= c.numGlyphs {
		return ErrNoGlyph
	}
	var t t2
	t.init(c, g, o, sc)
	err := t.run(c.charStrings.get(g), 0)
	o.work = t.ops + len(o.Segments)
	if err != nil && err != errEndChar {
		o.Segments = o.Segments[:0]
		return err
	}
	// The arithmetic operators can overflow float32 (32767 mul 32767 mul
	// ...). Infinite or NaN points would reach rasterizers as loop bounds.
	for _, s := range o.Segments {
		for _, p := range s.Args {
			if math.IsInf(float64(p.X), 0) || math.IsNaN(float64(p.X)) ||
				math.IsInf(float64(p.Y), 0) || math.IsNaN(float64(p.Y)) {
				o.Segments = o.Segments[:0]
				return t.err("coordinate overflow")
			}
		}
	}
	return nil
}

// seacComponents returns the base and accent glyphs glyph g draws through
// seac, or nil.
func (c *cffFont) seacComponents(g int) []int {
	if g >= c.numGlyphs || c.v2 {
		return nil // CFF2 has no seac
	}
	var out []int
	var t t2
	t.init(c, g, &Outline{}, nil)
	t.seacOut = &out
	t.run(c.charStrings.get(g), 0)
	return out
}

// seac draws the Standard Encoding characters bchar and then achar, the
// accent moved by (adx, ady): the accented-character form of endchar,
// from Type 1, that HarfBuzz and FreeType support. The two may not use
// seac themselves.
func (t *t2) seac(adx, ady, bchar, achar float32) error {
	if t.inSeac || !(bchar >= 0 && bchar <= 255 && achar >= 0 && achar <= 255) {
		return t.err("seac")
	}
	base, accent := t.c.stdGlyph(int(bchar)), t.c.stdGlyph(int(achar))
	if base == 0 || accent == 0 || base >= t.c.numGlyphs || accent >= t.c.numGlyphs {
		return t.err("seac")
	}
	if t.seacOut != nil {
		*t.seacOut = append(*t.seacOut, base, accent)
		return nil
	}
	for _, p := range [2]struct {
		g    int
		x, y float32
	}{{base, 0, 0}, {accent, adx, ady}} {
		var sub t2
		sub.init(t.c, p.g, t.o, nil)
		sub.inSeac, sub.x, sub.y, sub.ops = true, p.x, p.y, t.ops
		err := sub.run(t.c.charStrings.get(p.g), 0)
		t.ops = sub.ops
		if err != nil && err != errEndChar {
			return err
		}
	}
	return nil
}

var errEndChar = fmt.Errorf("endchar")

func (t *t2) pt(x, y float32) Point {
	if t.scale != 0 {
		return Point{x * t.scale, y * t.scale}
	}
	return Point{x, y}
}

func (t *t2) moveTo(dx, dy float32) {
	t.x += dx
	t.y += dy
	t.o.moveTo(t.pt(t.x, t.y))
	t.open = true
}

func (t *t2) lineTo(dx, dy float32) {
	t.x += dx
	t.y += dy
	t.o.lineTo(t.pt(t.x, t.y))
}

func (t *t2) curveTo(dxa, dya, dxb, dyb, dxc, dyc float32) {
	ax, ay := t.x+dxa, t.y+dya
	bx, by := ax+dxb, ay+dyb
	t.x, t.y = bx+dxc, by+dyc
	t.o.cubicTo(t.pt(ax, ay), t.pt(bx, by), t.pt(t.x, t.y))
}

// width drops the optional advance-width operand that may precede the
// first stack-clearing operator.
func (t *t2) width(extra bool) {
	if !t.sawWidth {
		t.sawWidth = true
		if extra && t.n > 0 {
			copy(t.stack[:], t.stack[1:t.n])
			t.n--
		}
	}
}

func (t *t2) err(what string) error { return fmt.Errorf("%w: charstring %s", ErrMalformed, what) }

func (t *t2) run(cs data, depth int) error {
	if depth > 10 {
		return t.err("subroutines nested too deeply")
	}
	for i := 0; i < len(cs); {
		t.ops++
		if t.ops > 1<<16 {
			return t.err("too long")
		}
		b0 := cs[i]
		i++
		// Operands.
		if b0 == 28 || b0 >= 32 {
			var v float32
			switch {
			case b0 == 28:
				v = float32(cs.i16(i))
				i += 2
			case b0 <= 246:
				v = float32(int(b0) - 139)
			case b0 <= 250:
				v = float32((int(b0)-247)*256 + int(cs.u8(i)) + 108)
				i++
			case b0 <= 254:
				v = float32(-(int(b0)-251)*256 - int(cs.u8(i)) - 108)
				i++
			default:
				v = float32(int32(cs.u32(i))) / 65536
				i += 4
			}
			if t.n >= t.max {
				return t.err("stack overflow")
			}
			t.stack[t.n] = v
			t.n++
			continue
		}
		s := t.stack[:t.n]
		clear := true
		switch b0 {
		case 1, 3, 18, 23: // hstem, vstem, hstemhm, vstemhm
			t.width(t.n%2 == 1)
			t.nStems += t.n / 2
		case 19, 20: // hintmask, cntrmask
			t.width(t.n%2 == 1)
			t.nStems += t.n / 2
			i += (t.nStems + 7) / 8
		case 21: // rmoveto
			t.width(t.n > 2)
			s = t.stack[:t.n]
			if len(s) < 2 {
				return t.err("rmoveto")
			}
			t.moveTo(s[0], s[1])
		case 22: // hmoveto
			t.width(t.n > 1)
			s = t.stack[:t.n]
			if len(s) < 1 {
				return t.err("hmoveto")
			}
			t.moveTo(s[0], 0)
		case 4: // vmoveto
			t.width(t.n > 1)
			s = t.stack[:t.n]
			if len(s) < 1 {
				return t.err("vmoveto")
			}
			t.moveTo(0, s[0])
		case 5: // rlineto
			for j := 0; j+2 <= len(s); j += 2 {
				t.lineTo(s[j], s[j+1])
			}
		case 6, 7: // hlineto, vlineto
			horiz := b0 == 6
			for _, v := range s {
				if horiz {
					t.lineTo(v, 0)
				} else {
					t.lineTo(0, v)
				}
				horiz = !horiz
			}
		case 8: // rrcurveto
			for j := 0; j+6 <= len(s); j += 6 {
				t.curveTo(s[j], s[j+1], s[j+2], s[j+3], s[j+4], s[j+5])
			}
		case 24: // rcurveline
			j := 0
			for ; j+6 <= len(s)-2; j += 6 {
				t.curveTo(s[j], s[j+1], s[j+2], s[j+3], s[j+4], s[j+5])
			}
			if j+2 <= len(s) {
				t.lineTo(s[j], s[j+1])
			}
		case 25: // rlinecurve
			j := 0
			for ; j+2 <= len(s)-6; j += 2 {
				t.lineTo(s[j], s[j+1])
			}
			if j+6 <= len(s) {
				t.curveTo(s[j], s[j+1], s[j+2], s[j+3], s[j+4], s[j+5])
			}
		case 26: // vvcurveto
			j := 0
			var dx1 float32
			if len(s)%4 == 1 {
				dx1 = s[0]
				j = 1
			}
			for ; j+4 <= len(s); j += 4 {
				t.curveTo(dx1, s[j], s[j+1], s[j+2], 0, s[j+3])
				dx1 = 0
			}
		case 27: // hhcurveto
			j := 0
			var dy1 float32
			if len(s)%4 == 1 {
				dy1 = s[0]
				j = 1
			}
			for ; j+4 <= len(s); j += 4 {
				t.curveTo(s[j], dy1, s[j+1], s[j+2], s[j+3], 0)
				dy1 = 0
			}
		case 30, 31: // vhcurveto, hvcurveto
			horiz := b0 == 31
			for j := 0; j+4 <= len(s); j += 4 {
				var last float32
				if len(s)-j == 5 {
					last = s[j+4]
				}
				if horiz {
					t.curveTo(s[j], 0, s[j+1], s[j+2], last, s[j+3])
				} else {
					t.curveTo(0, s[j], s[j+1], s[j+2], s[j+3], last)
				}
				horiz = !horiz
			}
		case 10, 29: // callsubr, callgsubr
			if t.n < 1 {
				return t.err("callsubr")
			}
			t.n--
			subrs := t.lsubrs
			if b0 == 29 {
				subrs = t.gsubrs
			}
			idx := int(t.stack[t.n]) + subrBias(subrs.count)
			sub := subrs.get(idx)
			if sub == nil {
				return t.err("subroutine index")
			}
			if err := t.run(sub, depth+1); err != nil {
				return err
			}
			clear = false
		case 11: // return
			if t.c.v2 {
				return t.err("operator 11") // CFF2 subroutines end with their data
			}
			return nil
		case 15, 16: // CFF2 vsindex, blend
			if !t.c.v2 {
				return t.err(fmt.Sprintf("operator %d", b0))
			}
			if b0 == 15 {
				if t.n < 1 {
					return t.err("vsindex")
				}
				t.vsindex = int(t.stack[t.n-1])
			} else {
				if err := t.blend(); err != nil {
					return err
				}
				clear = false
			}
		case 14: // endchar
			if t.c.v2 {
				return t.err("operator 14") // no endchar in CFF2
			}
			t.width(t.n == 1 || t.n == 5)
			if t.n >= 4 {
				s := t.stack[t.n-4 : t.n]
				if err := t.seac(s[0], s[1], s[2], s[3]); err != nil {
					return err
				}
			}
			return errEndChar
		case 12:
			b1 := cs.u8(i)
			i++
			var err error
			clear, err = t.escape(b1)
			if err != nil {
				return err
			}
		default:
			return t.err(fmt.Sprintf("operator %d", b0))
		}
		if clear {
			t.n = 0
		}
	}
	return nil
}

// escape runs a two-byte operator and reports whether it clears the stack.
func (t *t2) escape(op uint8) (bool, error) {
	s := t.stack[:t.n]
	need := func(n int) error {
		if len(s) < n {
			return t.err(fmt.Sprintf("operator 12 %d", op))
		}
		return nil
	}
	pop := func() float32 { t.n--; return t.stack[t.n] }
	if t.c.v2 && (op < 34 || op > 37) {
		// CFF2 keeps only the flex operators.
		return true, t.err(fmt.Sprintf("operator 12 %d", op))
	}
	push := func(v float32) {
		if t.n < t.max {
			t.stack[t.n] = v
			t.n++
		}
	}
	switch op {
	case 0: // dotsection, a deprecated Type 1 hint: ignored
	case 35: // flex
		if err := need(12); err != nil {
			return true, err
		}
		t.curveTo(s[0], s[1], s[2], s[3], s[4], s[5])
		t.curveTo(s[6], s[7], s[8], s[9], s[10], s[11])
	case 34: // hflex
		if err := need(7); err != nil {
			return true, err
		}
		t.curveTo(s[0], 0, s[1], s[2], s[3], 0)
		t.curveTo(s[4], 0, s[5], -s[2], s[6], 0)
	case 36: // hflex1
		if err := need(9); err != nil {
			return true, err
		}
		t.curveTo(s[0], s[1], s[2], s[3], s[4], 0)
		t.curveTo(s[5], 0, s[6], s[7], s[8], -(s[1] + s[3] + s[7]))
	case 37: // flex1
		if err := need(11); err != nil {
			return true, err
		}
		dx := s[0] + s[2] + s[4] + s[6] + s[8]
		dy := s[1] + s[3] + s[5] + s[7] + s[9]
		t.curveTo(s[0], s[1], s[2], s[3], s[4], s[5])
		if abs32(dx) > abs32(dy) {
			t.curveTo(s[6], s[7], s[8], s[9], s[10], -dy)
		} else {
			t.curveTo(s[6], s[7], s[8], s[9], -dx, s[10])
		}
	// Arithmetic and storage: rare in practice, cheap to support.
	case 9, 14, 26, 18, 27: // abs, neg, sqrt, drop, dup
		if err := need(1); err != nil {
			return false, err
		}
		v := pop()
		switch op {
		case 9:
			push(abs32(v))
		case 14:
			push(-v)
		case 26:
			push(float32(math.Sqrt(float64(abs32(v)))))
		case 27:
			push(v)
			push(v)
		}
		return false, nil
	case 3, 4, 10, 11, 12, 15, 24, 28: // and, or, add, sub, div, eq, mul, exch
		if err := need(2); err != nil {
			return false, err
		}
		b, a := pop(), pop()
		switch op {
		case 3:
			push(b2f(a != 0 && b != 0))
		case 4:
			push(b2f(a != 0 || b != 0))
		case 10:
			push(a + b)
		case 11:
			push(a - b)
		case 12:
			if b == 0 {
				push(0)
			} else {
				push(a / b)
			}
		case 15:
			push(b2f(a == b))
		case 24:
			push(a * b)
		case 28:
			push(b)
			push(a)
		}
		return false, nil
	case 5: // not
		if err := need(1); err != nil {
			return false, err
		}
		push(b2f(pop() == 0))
		return false, nil
	case 22: // ifelse
		if err := need(4); err != nil {
			return false, err
		}
		v2, v1, s2, s1 := pop(), pop(), pop(), pop()
		if v1 <= v2 {
			push(s1)
		} else {
			push(s2)
		}
		return false, nil
	case 23: // random
		push(0.5)
		return false, nil
	case 20: // put
		if err := need(2); err != nil {
			return false, err
		}
		i, v := int(pop()), pop()
		if i >= 0 && i < len(t.trans) {
			t.trans[i] = v
		}
		return false, nil
	case 21: // get
		if err := need(1); err != nil {
			return false, err
		}
		i := int(pop())
		if i >= 0 && i < len(t.trans) {
			push(t.trans[i])
		} else {
			push(0)
		}
		return false, nil
	case 29: // index
		if err := need(1); err != nil {
			return false, err
		}
		i := int(pop())
		if i < 0 || i >= t.n {
			i = 0
		}
		if t.n == 0 {
			return false, t.err("index")
		}
		push(t.stack[t.n-1-i])
		return false, nil
	case 30: // roll
		if err := need(2); err != nil {
			return false, err
		}
		j, n := int(pop()), int(pop())
		if n <= 0 || n > t.n {
			return false, nil
		}
		seg := t.stack[t.n-n : t.n]
		j = ((j % n) + n) % n
		tmp := append([]float32(nil), seg...)
		for k := range seg {
			seg[(k+j)%n] = tmp[k]
		}
		return false, nil
	default:
		return true, t.err(fmt.Sprintf("operator 12 %d", op))
	}
	return true, nil
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
