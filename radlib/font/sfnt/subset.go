package sfnt

import (
	"encoding/binary"
	"fmt"
	"slices"
	"sort"
)

// Subset returns a font file holding only what is needed to draw the given
// glyphs, for embedding in documents such as PDF. Glyph IDs do not
// change: the other glyphs are kept as empty outlines, so text encoded
// with the original glyph IDs still works. Glyph 0 (.notdef), the
// components of composite glyphs and the base and accent glyphs of CFF
// seac glyphs are always kept. A CFF2 font cannot be subset yet: Subset
// and SubsetRenumbered return an error wrapping ErrUnsupported.
//
// The result keeps the tables that rendering needs (outlines, metrics and
// hinting programs, plus OS/2, post and name) and drops character maps,
// layout features, kerning and variations; a variable font becomes its
// default instance, also when f is another instance (see Instance).
func (f *Font) Subset(glyphs []GlyphID) ([]byte, error) {
	keep := make([]bool, f.numGlyphs)
	if f.numGlyphs > 0 {
		keep[0] = true
	}
	for _, g := range glyphs {
		if int(g) < f.numGlyphs {
			keep[g] = true
		}
	}
	return f.subset(keep, nil)
}

// SubsetRenumbered is like Subset, but the result holds only the given
// glyphs, renumbered: order[i] becomes glyph i of the result. This makes
// much smaller files than Subset for fonts with many glyphs. Glyph IDs
// in order must be below NumGlyphs, and .notdef should normally come
// first. A glyph may appear more than once (each copy becomes its own
// glyph), which lets a document give each missing character its own
// .notdef. The components of composite glyphs, and the base and accent
// glyphs of CFF seac glyphs, are appended after the glyphs of order when
// order lacks them, so the returned slice, the complete new order, can be
// longer than order.
//
// In a CID-keyed CFF font the charset is rewritten so that every glyph's
// CID equals its new glyph ID, and the Encoding of a name-keyed CFF font
// is dropped: address the result's glyphs by glyph ID.
func (f *Font) SubsetRenumbered(order []GlyphID) ([]byte, []GlyphID, error) {
	seen := make([]bool, f.numGlyphs)
	ord := make([]int, 0, len(order))
	for _, g := range order {
		if int(g) >= f.numGlyphs {
			return nil, nil, fmt.Errorf("%w: glyph %d out of range", ErrMalformed, g)
		}
		seen[g] = true
		ord = append(ord, int(g))
	}
	if len(ord) == 0 || len(ord) > 0xFFFF {
		return nil, nil, fmt.Errorf("%w: %d glyphs", ErrMalformed, len(ord))
	}
	if f.glyf != nil {
		// Close over composite components, appending the missing ones.
		for i := 0; i < len(ord) && len(ord) < 0xFFFF; i++ {
			for _, c := range compositeComponents(f.glyfData(ord[i])) {
				if c < f.numGlyphs && !seen[c] {
					seen[c] = true
					ord = append(ord, c)
				}
			}
		}
	}
	if f.cff != nil {
		// Close over seac accents the same way.
		for i := 0; i < len(ord) && len(ord) < 0xFFFF; i++ {
			for _, c := range f.cff.seacComponents(ord[i]) {
				if !seen[c] {
					seen[c] = true
					ord = append(ord, c)
				}
			}
		}
	}
	b, err := f.subset(nil, ord)
	if err != nil {
		return nil, nil, err
	}
	out := make([]GlyphID, len(ord))
	for i, g := range ord {
		out[i] = GlyphID(g)
	}
	return b, out, nil
}

// subset builds a subset that either keeps glyph IDs (keep) or renumbers
// them (order).
func (f *Font) subset(keep []bool, order []int) ([]byte, error) {
	tables := map[string][]byte{}
	copyTable := func(name string) {
		if t := f.tables[tag(name)]; t != nil {
			tables[name] = slices.Clone([]byte(t))
		}
	}
	for _, name := range []string{"head", "hhea", "maxp", "hmtx", "OS/2", "name", "cvt ", "fpgm", "prep"} {
		copyTable(name)
	}
	// post version 3: no glyph names.
	if p := f.post; len(p) >= 32 {
		np := slices.Clone([]byte(p[:32]))
		binary.BigEndian.PutUint32(np, 0x00030000)
		tables["post"] = np
	}
	if order != nil {
		// Long metrics for every glyph, in the new order.
		hmtx := make([]byte, 0, 4*len(order))
		for _, g := range order {
			adv, lsb := f.hmtxMetrics(GlyphID(g))
			hmtx = binary.BigEndian.AppendUint16(hmtx, uint16(adv))
			hmtx = binary.BigEndian.AppendUint16(hmtx, uint16(int16(lsb)))
		}
		tables["hmtx"] = hmtx
		if h := tables["hhea"]; len(h) >= 36 {
			binary.BigEndian.PutUint16(h[34:], uint16(len(order)))
		}
		if m := tables["maxp"]; len(m) >= 6 {
			binary.BigEndian.PutUint16(m[4:], uint16(len(order)))
		}
	}
	switch {
	case f.cff != nil && f.cff.v2:
		return nil, fmt.Errorf("%w: subsetting CFF2 outlines", ErrUnsupported)
	case f.glyf != nil:
		var glyf, loca []byte
		if order != nil {
			glyf, loca = f.subsetGlyfOrder(order)
		} else {
			f.closeComposites(keep)
			glyf, loca = f.subsetGlyf(keep)
		}
		tables["glyf"], tables["loca"] = glyf, loca
		binary.BigEndian.PutUint16(tables["head"][50:], 1) // long loca
	case f.cff != nil:
		if order == nil {
			for g, k := range keep {
				if k {
					for _, c := range f.cff.seacComponents(g) {
						keep[c] = true
					}
				}
			}
		}
		cff, err := subsetCFF([]byte(f.tables[tag("CFF ")]), f.cff, keep, order)
		if err != nil {
			return nil, err
		}
		tables["CFF "] = cff
	default:
		return nil, fmt.Errorf("%w: no TrueType or CFF outlines", ErrUnsupported)
	}
	return assemble(tables, f.cff != nil), nil
}

// subsetGlyfOrder writes the glyphs of order, renumbered, patching the
// component references of composite glyphs.
func (f *Font) subsetGlyfOrder(order []int) (glyf, loca []byte) {
	newID := make(map[int]int, len(order))
	for i, g := range order {
		if _, ok := newID[g]; !ok {
			newID[g] = i
		}
	}
	loca = make([]byte, 0, 4*(len(order)+1))
	for _, g := range order {
		loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
		start := len(glyf)
		d := f.glyfData(g)
		glyf = append(glyf, d...)
		if len(d) >= 10 && d.i16(0) < 0 {
			patchComponents(glyf[start:], newID)
		}
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
	}
	loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
	return glyf, loca
}

// patchComponents rewrites the glyph indices of a composite glyph.
func patchComponents(d []byte, newID map[int]int) {
	p := 10
	for n := 0; p+4 <= len(d) && n < 1024; n++ {
		flags := binary.BigEndian.Uint16(d[p:])
		if id, ok := newID[int(binary.BigEndian.Uint16(d[p+2:]))]; ok {
			binary.BigEndian.PutUint16(d[p+2:], uint16(id))
		}
		p += 4
		if flags&1 != 0 {
			p += 4
		} else {
			p += 2
		}
		switch {
		case flags&0x8 != 0:
			p += 2
		case flags&0x40 != 0:
			p += 4
		case flags&0x80 != 0:
			p += 8
		}
		if flags&0x20 == 0 {
			break
		}
	}
}

// closeComposites adds the components of kept composite glyphs.
func (f *Font) closeComposites(keep []bool) {
	stack := []int{}
	for g, k := range keep {
		if k {
			stack = append(stack, g)
		}
	}
	for len(stack) > 0 {
		g := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range compositeComponents(f.glyfData(g)) {
			if c < len(keep) && !keep[c] {
				keep[c] = true
				stack = append(stack, c)
			}
		}
	}
}

// compositeComponents lists the glyphs a composite glyph refers to.
func compositeComponents(d data) []int {
	if len(d) < 10 || d.i16(0) >= 0 {
		return nil
	}
	var out []int
	p := 10
	for p+4 <= len(d) && len(out) < 1024 {
		flags := d.u16(p)
		out = append(out, int(d.u16(p+2)))
		p += 4
		if flags&1 != 0 { // ARG_1_AND_2_ARE_WORDS
			p += 4
		} else {
			p += 2
		}
		switch {
		case flags&0x8 != 0: // WE_HAVE_A_SCALE
			p += 2
		case flags&0x40 != 0: // X_AND_Y_SCALE
			p += 4
		case flags&0x80 != 0: // TWO_BY_TWO
			p += 8
		}
		if flags&0x20 == 0 { // MORE_COMPONENTS
			break
		}
	}
	return out
}

func (f *Font) subsetGlyf(keep []bool) (glyf, loca []byte) {
	loca = make([]byte, 0, 4*(len(keep)+1))
	for g := range keep {
		loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
		if keep[g] {
			glyf = append(glyf, f.glyfData(g)...)
			for len(glyf)%4 != 0 {
				glyf = append(glyf, 0)
			}
		}
	}
	loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
	return glyf, loca
}

// assemble writes an sfnt file from tables.
func assemble(tables map[string][]byte, cff bool) []byte {
	names := make([]string, 0, len(tables))
	for n := range tables {
		names = append(names, n)
	}
	sort.Strings(names)
	n := len(names)
	out := make([]byte, 12+16*n)
	if cff {
		copy(out, "OTTO")
	} else {
		binary.BigEndian.PutUint32(out, 0x00010000)
	}
	es := 0
	for 1<<(es+1) <= n {
		es++
	}
	binary.BigEndian.PutUint16(out[4:], uint16(n))
	binary.BigEndian.PutUint16(out[6:], uint16(16<<es))
	binary.BigEndian.PutUint16(out[8:], uint16(es))
	binary.BigEndian.PutUint16(out[10:], uint16(16*n-16<<es))
	if head := tables["head"]; len(head) >= 12 {
		binary.BigEndian.PutUint32(head[8:], 0) // checkSumAdjustment
	}
	headOff := 0
	for i, name := range names {
		t := tables[name]
		rec := out[12+16*i:]
		copy(rec, name)
		binary.BigEndian.PutUint32(rec[4:], checksum(t))
		binary.BigEndian.PutUint32(rec[8:], uint32(len(out)))
		binary.BigEndian.PutUint32(rec[12:], uint32(len(t)))
		if name == "head" {
			headOff = len(out)
		}
		out = append(out, t...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	if headOff > 0 {
		binary.BigEndian.PutUint32(out[headOff+8:], 0xB1B0AFBA-checksum(out))
	}
	return out
}

func checksum(b []byte) uint32 {
	var s uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		s += binary.BigEndian.Uint32(w[:])
	}
	return s
}

// cffDictEntry is one operator of a CFF DICT with its operand bytes as
// written.
type cffDictEntry struct {
	op   int
	raw  []byte
	ints []int
}

// parseDictRaw splits a DICT into entries, keeping operand encodings.
func parseDictRaw(d []byte) ([]cffDictEntry, error) {
	var out []cffDictEntry
	start := 0
	var ints []int
	for i := 0; i < len(d); {
		b0 := d[i]
		switch {
		case b0 <= 21:
			op := int(b0)
			end := i
			i++
			if b0 == 12 {
				if i >= len(d) {
					return nil, fmt.Errorf("%w: CFF DICT", ErrMalformed)
				}
				op = 1200 + int(d[i])
				i++
			}
			out = append(out, cffDictEntry{op: op, raw: d[start:end], ints: ints})
			start, ints = i, nil
			continue
		case b0 == 28:
			if i+3 > len(d) {
				return nil, fmt.Errorf("%w: CFF DICT", ErrMalformed)
			}
			ints = append(ints, int(int16(binary.BigEndian.Uint16(d[i+1:]))))
			i += 3
		case b0 == 29:
			if i+5 > len(d) {
				return nil, fmt.Errorf("%w: CFF DICT", ErrMalformed)
			}
			ints = append(ints, int(int32(binary.BigEndian.Uint32(d[i+1:]))))
			i += 5
		case b0 == 30:
			i++
			for i < len(d) && d[i]&0x0F != 0x0F && d[i]&0xF0 != 0xF0 {
				i++
			}
			i++
			ints = append(ints, 0)
		case b0 >= 32 && b0 <= 246:
			ints = append(ints, int(b0)-139)
			i++
		case b0 >= 247 && b0 <= 250:
			if i+2 > len(d) {
				return nil, fmt.Errorf("%w: CFF DICT", ErrMalformed)
			}
			ints = append(ints, (int(b0)-247)*256+int(d[i+1])+108)
			i += 2
		case b0 >= 251 && b0 <= 254:
			if i+2 > len(d) {
				return nil, fmt.Errorf("%w: CFF DICT", ErrMalformed)
			}
			ints = append(ints, -(int(b0)-251)*256-int(d[i+1])-108)
			i += 2
		default:
			return nil, fmt.Errorf("%w: CFF DICT byte %d", ErrMalformed, b0)
		}
	}
	return out, nil
}

// dictInts returns the operands of op; when op repeats, the last one
// counts, as in parseDict.
func dictInts(es []cffDictEntry, op int) []int {
	for i := len(es) - 1; i >= 0; i-- {
		if es[i].op == op {
			return es[i].ints
		}
	}
	return nil
}

// encodeDict writes entries, replacing the operands of ops in repl with
// fixed 5-byte integers so the size does not depend on their values.
func encodeDict(es []cffDictEntry, repl map[int][]int) []byte {
	var out []byte
	for _, e := range es {
		if v, ok := repl[e.op]; ok {
			for _, x := range v {
				out = append(out, 29)
				out = binary.BigEndian.AppendUint32(out, uint32(int32(x)))
			}
		} else {
			out = append(out, e.raw...)
		}
		if e.op >= 1200 {
			out = append(out, 12, byte(e.op-1200))
		} else {
			out = append(out, byte(e.op))
		}
	}
	return out
}

// rawIndex returns the bytes of the INDEX at off and the offset after it.
func rawIndex(d []byte, off int) ([]byte, cffIndex, int, error) {
	if off < 0 || off > len(d) {
		return nil, cffIndex{}, 0, fmt.Errorf("%w: CFF INDEX offset", ErrMalformed)
	}
	x, end, err := readIndex(data(d), off)
	if err != nil {
		return nil, x, 0, err
	}
	if end < off || end > len(d) {
		return nil, x, 0, fmt.Errorf("%w: CFF INDEX", ErrMalformed)
	}
	return d[off:end], x, end, nil
}

func buildIndex(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte{0, 0}
	}
	total := 1
	for _, it := range items {
		total += len(it)
	}
	offSize := 1
	for total >= 1<<(8*offSize) {
		offSize++
	}
	out := binary.BigEndian.AppendUint16(nil, uint16(len(items)))
	out = append(out, byte(offSize))
	put := func(v int) {
		for i := offSize - 1; i >= 0; i-- {
			out = append(out, byte(v>>(8*i)))
		}
	}
	o := 1
	put(o)
	for _, it := range items {
		o += len(it)
		put(o)
	}
	for _, it := range items {
		out = append(out, it...)
	}
	return out
}

// charsetLen returns the length of a charset at off for n glyphs.
func charsetLen(d []byte, off, n int) (int, error) {
	if off < 0 || off >= len(d) {
		return 0, fmt.Errorf("%w: CFF charset", ErrMalformed)
	}
	switch d[off] {
	case 0:
		return 1 + 2*(n-1), nil
	case 1, 2:
		w := 1
		if d[off] == 2 {
			w = 2
		}
		p, covered := off+1, 1
		for covered < n {
			if p+2+w > len(d) {
				return 0, fmt.Errorf("%w: CFF charset", ErrMalformed)
			}
			left := int(d[p+2])
			if w == 2 {
				left = int(binary.BigEndian.Uint16(d[p+2:]))
			}
			covered += left + 1
			p += 2 + w
		}
		return p - off, nil
	}
	return 0, fmt.Errorf("%w: CFF charset format %d", ErrUnsupported, d[off])
}

// encodingLen returns the length of a custom Encoding at off.
func encodingLen(d []byte, off int) (int, error) {
	if off < 0 || off > len(d)-2 { // no off+2: off is a DICT operand and wraps
		return 0, fmt.Errorf("%w: CFF Encoding", ErrMalformed)
	}
	f, n := d[off], int(d[off+1])
	l := 2
	switch f & 0x7F {
	case 0:
		l += n
	case 1:
		l += 2 * n
	default:
		return 0, fmt.Errorf("%w: CFF Encoding format %d", ErrUnsupported, f)
	}
	if f&0x80 != 0 { // supplements
		if off+l >= len(d) {
			return 0, fmt.Errorf("%w: CFF Encoding", ErrMalformed)
		}
		l += 1 + 3*int(d[off+l])
	}
	return l, nil
}

// fdSelectLen returns the length of an FDSelect at off for n glyphs.
func fdSelectLen(d []byte, off, n int) (int, error) {
	if off < 0 || off >= len(d) { // off is a DICT operand and may be negative
		return 0, fmt.Errorf("%w: FDSelect", ErrMalformed)
	}
	switch d[off] {
	case 0:
		return 1 + n, nil
	case 3:
		if off+3 > len(d) {
			return 0, fmt.Errorf("%w: FDSelect", ErrMalformed)
		}
		nr := int(binary.BigEndian.Uint16(d[off+1:]))
		return 3 + 3*nr + 2, nil
	}
	return 0, fmt.Errorf("%w: FDSelect format %d", ErrUnsupported, d[off])
}

// privateRegion returns the bytes of a Private DICT and the local Subrs
// INDEX after it, which must stay at the same relative offset.
func privateRegion(d []byte, size, off int, noSubrs bool) ([]byte, error) {
	if off < 0 || size < 0 || off > len(d) || size > len(d)-off { // no off+size: it wraps
		return nil, fmt.Errorf("%w: CFF Private DICT", ErrMalformed)
	}
	end := off + size
	es, err := parseDictRaw(d[off : off+size])
	if err != nil {
		return nil, err
	}
	if noSubrs {
		return encodeDict(setDictEntry(es, 19, false), nil), nil
	}
	if s := dictInts(es, 19); len(s) >= 1 && s[0] > 0 {
		_, _, e, err := rawIndex(d, off+s[0])
		if err != nil {
			return nil, err
		}
		end = max(end, e)
	}
	return d[off:end], nil
}

// subsetCFF rebuilds a CFF table with the charstrings of dropped glyphs
// replaced by endchar, or, with order set, with only the glyphs of order
// in that order. With order set, subroutines are inlined and dropped
// where possible; otherwise they are kept whole.
func subsetCFF(d []byte, c *cffFont, keep []bool, order []int) ([]byte, error) {
	if len(d) < 4 || d[0] != 1 {
		return nil, fmt.Errorf("%w: CFF version", ErrUnsupported)
	}
	nameIdx, _, off, err := rawIndex(d, int(d[2]))
	if err != nil {
		return nil, err
	}
	_, topX, off, err := rawIndex(d, off)
	if err != nil {
		return nil, err
	}
	strIdx, strX, off, err := rawIndex(d, off)
	if err != nil {
		return nil, err
	}
	gsubrIdx, _, _, err := rawIndex(d, off)
	if err != nil {
		return nil, err
	}
	top, err := parseDictRaw(topX.get(0))
	if err != nil {
		return nil, err
	}
	cs := dictInts(top, 17)
	if len(cs) < 1 {
		return nil, fmt.Errorf("%w: CFF CharStrings", ErrMissing)
	}
	_, csX, _, err := rawIndex(d, cs[0])
	if err != nil {
		return nil, err
	}
	n := csX.count
	var items [][]byte
	desubrd := false
	if order != nil {
		for _, g := range order {
			if g >= n {
				return nil, fmt.Errorf("%w: CFF glyph count", ErrMalformed)
			}
			items = append(items, csX.get(g))
		}
		if c != nil {
			ds := &desubr{gsubrs: c.gsubrs}
			inl := make([][]byte, len(order))
			desubrd = true
			for i, g := range order {
				cs, err := ds.inline(data(items[i]), c.localSubrs(g))
				if err != nil {
					desubrd = false
					break
				}
				inl[i] = cs
			}
			if desubrd {
				items = inl
				gsubrIdx = []byte{0, 0}
			}
		}
	} else {
		items = make([][]byte, n)
		for g := 0; g < n; g++ {
			if g < len(keep) && keep[g] {
				items[g] = csX.get(g)
			} else {
				items[g] = []byte{14} // endchar
			}
		}
	}
	charStrings := buildIndex(items)

	var charset, fdSelect []byte
	if c := dictInts(top, 15); len(c) >= 1 && c[0] > 2 {
		l, err := charsetLen(d, c[0], n)
		if err != nil || l < 1 || c[0]+l > len(d) {
			return nil, fmt.Errorf("%w: CFF charset", ErrMalformed)
		}
		charset = d[c[0] : c[0]+l]
	}
	var encoding []byte
	if e := dictInts(top, 16); len(e) >= 1 && e[0] > 1 {
		l, err := encodingLen(d, e[0])
		if err != nil || l < 1 || e[0]+l > len(d) {
			return nil, fmt.Errorf("%w: CFF Encoding", ErrMalformed)
		}
		encoding = d[e[0] : e[0]+l]
	}
	cid := dictInts(top, 1230) != nil
	if order != nil {
		charset, encoding = renumberCharset(charset, order, cid), nil
		top = setDictEntry(top, 15, len(charset) > 0)
		top = setDictEntry(top, 16, false)
	}
	var fds []([]cffDictEntry)
	var privates [][]byte // distinct Private DICT regions (CID) or one
	var fdPriv []int      // CID: index in privates per FD, or -1
	var privFD []int      // CID: an FD naming each of privates
	if cid {
		fa, fs := dictInts(top, 1236), dictInts(top, 1237)
		if len(fa) < 1 || len(fs) < 1 {
			return nil, fmt.Errorf("%w: CID font without FDArray/FDSelect", ErrMalformed)
		}
		l, err := fdSelectLen(d, fs[0], n)
		if err != nil || l < 1 || fs[0]+l > len(d) {
			return nil, fmt.Errorf("%w: FDSelect", ErrMalformed)
		}
		fdSelect = d[fs[0] : fs[0]+l]
		if order != nil {
			re := []byte{0}
			format, sel := int(fdSelect[0]), data(fdSelect[1:])
			sorted := fdSelectSorted(format, sel)
			for _, g := range order {
				re = append(re, byte(max(0, fdSelectLookup(format, sel, g, sorted))))
			}
			fdSelect = re
		}
		_, faX, _, err := rawIndex(d, fa[0])
		if err == nil {
			err = checkFDArray(faX, len(d))
		}
		if err != nil {
			return nil, err
		}
		// Font DICTs naming the same Private DICT share one copy of it,
		// and distinct ones may total at most privateDictBudget times
		// the table (#275: aliased or overlapping regions otherwise cost
		// FDs x table size in time and output).
		type privKey struct{ size, off int }
		privSeen := map[privKey]int{} // -> index in privates
		privBudget := privateDictBudget * len(d)
		for i := 0; i < faX.count; i++ {
			fd, err := parseDictRaw(faX.get(i))
			if err != nil {
				return nil, err
			}
			fds = append(fds, fd)
			fdPriv = append(fdPriv, -1)
			p := dictInts(fd, 18)
			if len(p) < 2 {
				continue
			}
			k := privKey{p[0], p[1]}
			if j, ok := privSeen[k]; ok {
				fdPriv[i] = j
				continue
			}
			if privBudget -= max(p[0], 0); privBudget < 0 {
				return nil, fmt.Errorf("%w: CFF Private DICTs overlap", ErrMalformed)
			}
			priv, err := privateRegion(d, p[0], p[1], desubrd)
			if err != nil {
				return nil, err
			}
			if privBudget -= len(priv) - p[0]; privBudget < 0 {
				return nil, fmt.Errorf("%w: CFF Private DICTs overlap", ErrMalformed)
			}
			privSeen[k] = len(privates)
			fdPriv[i] = len(privates)
			privates = append(privates, priv)
			privFD = append(privFD, i)
		}
	} else if p := dictInts(top, 18); len(p) >= 2 {
		priv, err := privateRegion(d, p[0], p[1], desubrd)
		if err != nil {
			return nil, err
		}
		privates = append(privates, priv)
	}

	var sidTop map[int][]int
	var sidFD []map[int][]int
	if order != nil {
		strIdx, charset, sidTop, sidFD = compactStrings(strX, top, fds, charset, cid)
	}

	// Layout: header, Name, Top DICT, String, GSubrs, charset, FDSelect,
	// FDArray, CharStrings, Private DICTs. Offsets in DICTs are 5-byte
	// integers, so sizes are known before offsets.
	topRepl := map[int][]int{17: {0}}
	for op, v := range sidTop {
		topRepl[op] = v
	}
	if charset != nil {
		topRepl[15] = []int{0}
	}
	if encoding != nil {
		topRepl[16] = []int{0}
	}
	if cid {
		topRepl[1236], topRepl[1237] = []int{0}, []int{0}
	} else if len(privates) == 1 && privates[0] != nil {
		topRepl[18] = []int{0, 0}
	}
	fdRepl := func(i int) map[int][]int {
		r := map[int][]int{}
		if sidFD != nil {
			for op, v := range sidFD[i] {
				r[op] = v
			}
		}
		if fdPriv[i] >= 0 && privates[fdPriv[i]] != nil {
			r[18] = []int{0, 0}
		}
		return r
	}
	topLen := len(buildIndex([][]byte{encodeDict(top, topRepl)}))
	pos := 4 + len(nameIdx) + topLen + len(strIdx) + len(gsubrIdx)
	charsetOff := pos
	pos += len(charset)
	encodingOff := pos
	pos += len(encoding)
	fdSelectOff := pos
	pos += len(fdSelect)
	fdArrayOff := pos
	if cid {
		var fdItems [][]byte
		for i, fd := range fds {
			fdItems = append(fdItems, encodeDict(fd, fdRepl(i)))
		}
		pos += len(buildIndex(fdItems))
	}
	csOff := pos
	pos += len(charStrings)
	privOffs := make([]int, len(privates))
	for i, p := range privates {
		privOffs[i] = pos
		pos += len(p)
	}
	privSize := func(i int) int {
		if desubrd {
			return len(privates[i])
		}
		var es []cffDictEntry
		if cid {
			es = fds[privFD[i]]
		} else {
			es = top
		}
		return dictInts(es, 18)[0]
	}

	topRepl[17] = []int{csOff}
	if charset != nil {
		topRepl[15] = []int{charsetOff}
	}
	if encoding != nil {
		topRepl[16] = []int{encodingOff}
	}
	if cid {
		topRepl[1236], topRepl[1237] = []int{fdArrayOff}, []int{fdSelectOff}
	} else if _, ok := topRepl[18]; ok {
		topRepl[18] = []int{privSize(0), privOffs[0]}
	}
	out := []byte{1, 0, 4, d[3]}
	out = append(out, nameIdx...)
	out = append(out, buildIndex([][]byte{encodeDict(top, topRepl)})...)
	out = append(out, strIdx...)
	out = append(out, gsubrIdx...)
	out = append(out, charset...)
	out = append(out, encoding...)
	out = append(out, fdSelect...)
	if cid {
		var fdItems [][]byte
		for i, fd := range fds {
			r := fdRepl(i)
			if j := fdPriv[i]; j >= 0 && privates[j] != nil {
				r[18] = []int{privSize(j), privOffs[j]}
			}
			fdItems = append(fdItems, encodeDict(fd, r))
		}
		out = append(out, buildIndex(fdItems)...)
	}
	out = append(out, charStrings...)
	for _, p := range privates {
		out = append(out, p...)
	}
	return out, nil
}

// GlyphCID returns the CID of a glyph in a CID-keyed CFF font, from its
// charset, and false for other fonts (where documents use the glyph ID).
func (f *Font) GlyphCID(g GlyphID) (int, bool) {
	if f.cff == nil || !f.cff.cid || int(g) >= f.cff.numGlyphs {
		return 0, false
	}
	return f.cff.cidOf(int(g)), true
}

// renumberCharset returns a format 0 charset for the glyphs of order: the
// original SIDs of a name-keyed font, or CIDs equal to the new glyph IDs
// in a CID-keyed font. cs is the original custom charset, nil for the
// predefined ISOAdobe one (SID = glyph ID).
func renumberCharset(cs []byte, order []int, cid bool) []byte {
	if len(order) <= 1 {
		return nil
	}
	out := []byte{0}
	for i, g := range order[1:] {
		id := i + 1
		if !cid {
			id = g
			if cs != nil {
				id = charsetLookup(data(cs), g)
			}
		}
		out = binary.BigEndian.AppendUint16(out, uint16(id))
	}
	return out
}

// setDictEntry makes sure a DICT has an entry for op (with a placeholder
// operand, to be replaced) or, with present false, has none.
func setDictEntry(es []cffDictEntry, op int, present bool) []cffDictEntry {
	if !present {
		return slices.DeleteFunc(slices.Clone(es), func(e cffDictEntry) bool { return e.op == op })
	}
	if dictInts(es, op) != nil {
		return es
	}
	return append(slices.Clone(es), cffDictEntry{op: op, ints: []int{0}})
}

// compactStrings rebuilds the String INDEX with only the strings that the
// DICTs and the (format 0) charset still use, returning the new INDEX and
// charset and the DICT operands to replace.
func compactStrings(strX cffIndex, top []cffDictEntry, fds [][]cffDictEntry, charset []byte, cid bool) ([]byte, []byte, map[int][]int, []map[int][]int) {
	const nStd = 391
	newSID := map[int]int{}
	var strs [][]byte
	sid := func(s int) int {
		if s < nStd || s-nStd >= strX.count {
			return s
		}
		if n, ok := newSID[s]; ok {
			return n
		}
		n := nStd + len(strs)
		newSID[s] = n
		strs = append(strs, strX.get(s-nStd))
		return n
	}
	sidOps := func(es []cffDictEntry, ops ...int) map[int][]int {
		r := map[int][]int{}
		for _, op := range ops {
			v := slices.Clone(dictInts(es, op))
			if len(v) == 0 {
				continue
			}
			v[0] = sid(v[0])
			if op == 1230 && len(v) >= 2 { // ROS: registry, ordering, supplement
				v[1] = sid(v[1])
			}
			r[op] = v
		}
		return r
	}
	topR := sidOps(top, 0, 1, 2, 3, 4, 1200, 1221, 1222, 1230)
	var fdR []map[int][]int
	for _, fd := range fds {
		fdR = append(fdR, sidOps(fd, 1238))
	}
	if !cid && len(charset) > 0 && charset[0] == 0 {
		charset = slices.Clone(charset)
		for p := 1; p+2 <= len(charset); p += 2 {
			binary.BigEndian.PutUint16(charset[p:], uint16(sid(int(binary.BigEndian.Uint16(charset[p:])))))
		}
	}
	return buildIndex(strs), charset, topR, fdR
}
