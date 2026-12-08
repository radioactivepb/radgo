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
// with the original glyph IDs still works. Glyph 0 (.notdef) and the
// components of composite glyphs are always kept.
//
// The result keeps the tables that rendering needs (outlines, metrics and
// hinting programs, plus OS/2, post and name) and drops character maps,
// layout features, kerning and variations; a variable font becomes its
// default instance.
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
	switch {
	case f.glyf != nil:
		f.closeComposites(keep)
		glyf, loca := f.subsetGlyf(keep)
		tables["glyf"], tables["loca"] = glyf, loca
		binary.BigEndian.PutUint16(tables["head"][50:], 1) // long loca
	case f.cff != nil:
		cff, err := subsetCFF([]byte(f.tables[tag("CFF ")]), keep)
		if err != nil {
			return nil, err
		}
		tables["CFF "] = cff
	default:
		return nil, fmt.Errorf("%w: no TrueType or CFF outlines", ErrUnsupported)
	}
	return assemble(tables, f.cff != nil), nil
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

func dictInts(es []cffDictEntry, op int) []int {
	for _, e := range es {
		if e.op == op {
			return e.ints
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
	x, end, err := readIndex(data(d), off)
	if err != nil {
		return nil, x, 0, err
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
	if off >= len(d) {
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
	if off+2 > len(d) {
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
	if off >= len(d) {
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
func privateRegion(d []byte, size, off int) ([]byte, error) {
	if off < 0 || size < 0 || off+size > len(d) {
		return nil, fmt.Errorf("%w: CFF Private DICT", ErrMalformed)
	}
	end := off + size
	es, err := parseDictRaw(d[off : off+size])
	if err != nil {
		return nil, err
	}
	if s := dictInts(es, 19); len(s) == 1 && s[0] > 0 {
		_, _, e, err := rawIndex(d, off+s[0])
		if err != nil {
			return nil, err
		}
		end = max(end, e)
	}
	return d[off:end], nil
}

// subsetCFF rebuilds a CFF table with the charstrings of dropped glyphs
// replaced by endchar. Subroutines are kept whole.
func subsetCFF(d []byte, keep []bool) ([]byte, error) {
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
	strIdx, _, off, err := rawIndex(d, off)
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
	if len(cs) != 1 {
		return nil, fmt.Errorf("%w: CFF CharStrings", ErrMissing)
	}
	_, csX, _, err := rawIndex(d, cs[0])
	if err != nil {
		return nil, err
	}
	n := csX.count
	items := make([][]byte, n)
	for g := 0; g < n; g++ {
		if g < len(keep) && keep[g] {
			items[g] = csX.get(g)
		} else {
			items[g] = []byte{14} // endchar
		}
	}
	charStrings := buildIndex(items)

	var charset, fdSelect []byte
	if c := dictInts(top, 15); len(c) == 1 && c[0] > 2 {
		l, err := charsetLen(d, c[0], n)
		if err != nil || c[0]+l > len(d) {
			return nil, fmt.Errorf("%w: CFF charset", ErrMalformed)
		}
		charset = d[c[0] : c[0]+l]
	}
	var encoding []byte
	if e := dictInts(top, 16); len(e) == 1 && e[0] > 1 {
		l, err := encodingLen(d, e[0])
		if err != nil || e[0]+l > len(d) {
			return nil, fmt.Errorf("%w: CFF Encoding", ErrMalformed)
		}
		encoding = d[e[0] : e[0]+l]
	}
	cid := dictInts(top, 1230) != nil
	var fds []([]cffDictEntry)
	var privates [][]byte // per FD (CID) or one
	if cid {
		fa, fs := dictInts(top, 1236), dictInts(top, 1237)
		if len(fa) != 1 || len(fs) != 1 {
			return nil, fmt.Errorf("%w: CID font without FDArray/FDSelect", ErrMalformed)
		}
		l, err := fdSelectLen(d, fs[0], n)
		if err != nil || fs[0]+l > len(d) {
			return nil, fmt.Errorf("%w: FDSelect", ErrMalformed)
		}
		fdSelect = d[fs[0] : fs[0]+l]
		_, faX, _, err := rawIndex(d, fa[0])
		if err != nil {
			return nil, err
		}
		for i := 0; i < faX.count; i++ {
			fd, err := parseDictRaw(faX.get(i))
			if err != nil {
				return nil, err
			}
			var priv []byte
			if p := dictInts(fd, 18); len(p) == 2 {
				if priv, err = privateRegion(d, p[0], p[1]); err != nil {
					return nil, err
				}
			}
			fds = append(fds, fd)
			privates = append(privates, priv)
		}
	} else if p := dictInts(top, 18); len(p) == 2 {
		priv, err := privateRegion(d, p[0], p[1])
		if err != nil {
			return nil, err
		}
		privates = append(privates, priv)
	}

	// Layout: header, Name, Top DICT, String, GSubrs, charset, FDSelect,
	// FDArray, CharStrings, Private DICTs. Offsets in DICTs are 5-byte
	// integers, so sizes are known before offsets.
	topRepl := map[int][]int{17: {0}}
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
		if privates[i] == nil {
			return nil
		}
		return map[int][]int{18: {0, 0}}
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
		var es []cffDictEntry
		if cid {
			es = fds[i]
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
			if r != nil {
				r[18] = []int{privSize(i), privOffs[i]}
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
