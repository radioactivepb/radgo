// Package woff unwraps WOFF 1.0 and WOFF 2.0 web fonts into plain sfnt
// (TrueType/OpenType) bytes that font/sfnt can parse.
//
// WOFF 1.0 tables are zlib streams (compress/zlib). WOFF 2.0 uses Brotli
// (radlib-go compress/brotli) and the glyf/loca and hmtx transforms, which
// Decode reverses the way the reference decoder (google/woff2) does, so the
// rebuilt glyf, loca and hmtx tables are byte-for-byte what it produces.
// Font collections (ttcf flavor) come back as a TrueType collection.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package woff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
)

var (
	// ErrFormat reports data that is neither WOFF nor WOFF2.
	ErrFormat = errors.New("woff: not a WOFF or WOFF2 file")
	// ErrCorrupt reports a malformed WOFF or WOFF2 file.
	ErrCorrupt = errors.New("woff: corrupt file")
	// ErrTooLarge reports a font whose decoded size exceeds the limit
	// (Options.MaxSize).
	ErrTooLarge = errors.New("woff: decoded font too large")
	// ErrTooBig is the old name of ErrTooLarge; both hold the same value,
	// so errors.Is matches either.
	//
	// Deprecated: use ErrTooLarge.
	ErrTooBig = ErrTooLarge
)

// Options limit decoding. Nil or the zero value means the defaults.
type Options struct {
	// MaxSize is the largest decoded font, in bytes. Zero means
	// DefaultMaxSize. The decoded metadata XML is limited to MaxSize on
	// its own (a larger one is ErrCorrupt), so the total memory returned
	// can reach about twice MaxSize. A negative value means no limit
	// (beyond math.MaxInt/2 bytes), for trusted input only: a small file
	// can then declare fonts of up to about 1000 (WOFF 1.0) or 100 (WOFF2)
	// times its size, which are allocated before they are decompressed.
	// WOFF2 metadata (up to 4 GiB) is decompressed into a buffer that
	// grows with the data, never allocated at its declared size.
	MaxSize int
	// SkipMetadata leaves the metadata XML packed and unchecked: the
	// Metadata returned has only the private data block. A program that
	// does not use the metadata saves the work and memory, which MaxSize
	// bounds apart from the font's.
	SkipMetadata bool
}

// DefaultMaxSize is the largest decoded font Decode produces when no limit
// is given: 256 MiB.
const DefaultMaxSize = 256 << 20

// noLimitSize is the size limit for a negative MaxSize. It leaves room
// above it, so that on 64-bit platforms adding one more table length (a
// uint32) to a running total at or under the limit cannot overflow an
// int.
const noLimitSize = math.MaxInt / 2

// Metadata holds the optional extended metadata (decompressed XML) and
// private data blocks.
type Metadata struct {
	// XML is the decompressed extended metadata, a new slice.
	XML []byte
	// Private is the private data block. It aliases the input passed to
	// DecodeOptions: copy it before changing that input.
	Private []byte
}

// IsWOFF reports whether b starts with a WOFF or WOFF2 signature.
func IsWOFF(b []byte) bool {
	return len(b) >= 4 && (string(b[:4]) == "wOFF" || string(b[:4]) == "wOF2")
}

// Decode returns the sfnt bytes of a WOFF or WOFF2 font, refusing output
// larger than maxSize (DefaultMaxSize if maxSize is zero, no limit if it
// is negative, as for Options.MaxSize). It is the short form of
// DecodeOptions; its errors are the same.
func Decode(b []byte, maxSize int) ([]byte, error) {
	out, _, err := DecodeOptions(b, &Options{MaxSize: maxSize})
	return out, err
}

// DecodeMetadata is Decode that also returns the metadata blocks.
//
// Deprecated: use DecodeOptions.
func DecodeMetadata(b []byte, maxSize int) ([]byte, *Metadata, error) {
	return DecodeOptions(b, &Options{MaxSize: maxSize})
}

// DecodeOptions returns the sfnt bytes of a WOFF or WOFF2 font and its
// metadata blocks (nil when it has none). opt may be nil for the
// defaults.
//
// The errors are the package's sentinels, returned as they are: ErrFormat
// when b is not WOFF or WOFF2, ErrTooLarge when the font would decode to
// more than Options.MaxSize bytes, and ErrCorrupt for anything else
// malformed (including metadata declared larger than MaxSize, a WOFF 1.0
// table or metadata block declaring more than zlib can expand its
// compressed bytes to (1032:1), and a WOFF2 font declaring over 100 times
// its file size, as google/woff2 refuses).
func DecodeOptions(b []byte, opt *Options) ([]byte, *Metadata, error) {
	maxSize, skip := 0, false
	if opt != nil {
		maxSize, skip = opt.MaxSize, opt.SkipMetadata
	}
	switch {
	case maxSize == 0:
		maxSize = DefaultMaxSize
	case maxSize < 0:
		maxSize = noLimitSize
	}
	if len(b) < 4 {
		return nil, nil, ErrFormat
	}
	switch string(b[:4]) {
	case "wOFF":
		return decode1(b, maxSize, skip)
	case "wOF2":
		return decode2(b, maxSize, skip)
	}
	return nil, nil, ErrFormat
}

func u16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func u32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

func pad4(n int) int { return (n + 3) &^ 3 }

// within reports whether the block of n bytes at off ends inside a buffer
// of size bytes. When it reports true, off, n and off+n all fit in an int.
//
// Header and directory fields are 32-bit. They stay uint32 (or uint64
// sums) until they are compared with a length or limit held in an int,
// and are converted to int only after that check: under GOARCH=386,
// int(uint32) is negative for 2^31 and over, which passed every "greater
// than" check and then panicked in a slice expression or make.
func within(off, n uint32, size int) bool {
	return uint64(off)+uint64(n) <= uint64(size)
}

func checksum(b []byte) uint32 {
	var s uint32
	for len(b) >= 4 {
		s += u32(b)
		b = b[4:]
	}
	if len(b) > 0 {
		var t [4]byte
		copy(t[:], b)
		s += u32(t[:])
	}
	return s
}

// offsetTable writes an sfnt header for n tables.
func offsetTable(dst []byte, flavor uint32, n int) {
	binary.BigEndian.PutUint32(dst, flavor)
	binary.BigEndian.PutUint16(dst[4:], uint16(n))
	p := 0
	for 1<<(p+1) <= n {
		p++
	}
	sr := (1 << p) << 4
	binary.BigEndian.PutUint16(dst[6:], uint16(sr))
	binary.BigEndian.PutUint16(dst[8:], uint16(p))
	binary.BigEndian.PutUint16(dst[10:], uint16(n<<4-sr))
}

// maxInflateRatio bounds what zlib can produce: a deflate stream yields at
// most 258 bytes (one longest match) per 2 bits, 1032 bytes per input
// byte. inflateSlack covers the first literal and rounding.
const (
	maxInflateRatio = 1032
	inflateSlack    = 1 << 10
)

// inflatable reports whether comp bytes of zlib data can decode to orig
// bytes. A WOFF 1.0 file declaring more is corrupt, and checking first
// keeps a tiny file from making Decode allocate up to MaxSize (#277).
func inflatable(comp, orig uint64) bool {
	return orig <= comp*maxInflateRatio+inflateSlack
}

func inflate(src []byte, size int) ([]byte, error) {
	out := make([]byte, size)
	if err := inflateInto(src, out); err != nil {
		return nil, err
	}
	return out, nil
}

// inflateInto decompresses src, which must decode to exactly len(out)
// bytes, into out.
func inflateInto(src, out []byte) error {
	zr, err := zlib.NewReader(bytes.NewReader(src))
	if err != nil {
		return ErrCorrupt
	}
	defer zr.Close()
	if _, err := io.ReadFull(zr, out); err != nil {
		return ErrCorrupt
	}
	var one [1]byte
	if n, _ := zr.Read(one[:]); n != 0 {
		return ErrCorrupt
	}
	return nil
}

// decode1 handles WOFF 1.0 (W3C Recommendation, 2012).
func decode1(b []byte, maxSize int, skipMeta bool) ([]byte, *Metadata, error) {
	if len(b) < 44 {
		return nil, nil, ErrCorrupt
	}
	flavor := u32(b[4:])
	if uint64(u32(b[8:])) != uint64(len(b)) {
		return nil, nil, ErrCorrupt
	}
	n := int(u16(b[12:]))
	if n == 0 || u16(b[14:]) != 0 {
		return nil, nil, ErrCorrupt
	}
	total := uint64(u32(b[16:]))
	if total > uint64(maxSize) {
		return nil, nil, ErrTooLarge
	}
	metaOff, metaLen, metaOrig := u32(b[24:]), u32(b[28:]), u32(b[32:])
	privOff, privLen := u32(b[36:]), u32(b[40:])
	if 44+20*n > len(b) {
		return nil, nil, ErrCorrupt
	}
	type entry struct {
		tag             uint32
		off, comp, orig int
		csum            uint32
	}
	es := make([]entry, n)
	sum := uint64(12 + 16*n)
	for i := range es {
		d := b[44+20*i:]
		tag, off, comp, orig := u32(d), u32(d[4:]), u32(d[8:]), u32(d[12:])
		if off&3 != 0 || comp > orig || uint64(off) < uint64(44+20*n) || !within(off, comp, len(b)) {
			return nil, nil, ErrCorrupt
		}
		if i > 0 && tag <= es[i-1].tag {
			return nil, nil, ErrCorrupt // directory must be sorted, no duplicates
		}
		sum += (uint64(orig) + 3) &^ 3
		if sum > uint64(maxSize) {
			return nil, nil, ErrTooLarge
		}
		if comp < orig && !inflatable(uint64(comp), uint64(orig)) {
			return nil, nil, ErrCorrupt
		}
		// off+comp <= len(b) and orig <= sum <= maxSize: all fit an int.
		es[i] = entry{tag, int(off), int(comp), int(orig), u32(d[16:])}
	}
	if total != sum {
		return nil, nil, ErrCorrupt
	}
	out := make([]byte, int(sum))
	offsetTable(out, flavor, n)
	pos := 12 + 16*n
	for i, e := range es {
		src := b[e.off : e.off+e.comp]
		dst := out[pos : pos+e.orig]
		if e.comp < e.orig {
			if err := inflateInto(src, dst); err != nil {
				return nil, nil, err
			}
		} else {
			copy(dst, src)
		}
		d := out[12+16*i:]
		binary.BigEndian.PutUint32(d, e.tag)
		binary.BigEndian.PutUint32(d[4:], e.csum)
		binary.BigEndian.PutUint32(d[8:], uint32(pos))
		binary.BigEndian.PutUint32(d[12:], uint32(e.orig))
		pos += pad4(e.orig)
	}
	md := &Metadata{}
	if metaOff != 0 && !skipMeta {
		if !within(metaOff, metaLen, len(b)) || uint64(metaOrig) > uint64(maxSize) || !inflatable(uint64(metaLen), uint64(metaOrig)) {
			return nil, nil, ErrCorrupt
		}
		off := int(metaOff)
		x, err := inflate(b[off:off+int(metaLen)], int(metaOrig))
		if err != nil {
			return nil, nil, err
		}
		md.XML = x
	}
	if privOff != 0 {
		if !within(privOff, privLen, len(b)) {
			return nil, nil, ErrCorrupt
		}
		off := int(privOff)
		md.Private = b[off : off+int(privLen)]
	}
	return out, md, nil
}

var knownTags = [63]string{
	"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post", "cvt ",
	"fpgm", "glyf", "loca", "prep", "CFF ", "VORG", "EBDT", "EBLC", "gasp",
	"hdmx", "kern", "LTSH", "PCLT", "VDMX", "vhea", "vmtx", "BASE", "GDEF",
	"GPOS", "GSUB", "EBSC", "JSTF", "MATH", "CBDT", "CBLC", "COLR", "CPAL",
	"SVG ", "sbix", "acnt", "avar", "bdat", "bloc", "bsln", "cvar", "fdsc",
	"feat", "fmtx", "fvar", "gvar", "hsty", "just", "lcar", "mort", "morx",
	"opbd", "prop", "trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

func tagOf(s string) uint32 { return u32([]byte(s)) }

var (
	tagGlyf = tagOf("glyf")
	tagLoca = tagOf("loca")
	tagHmtx = tagOf("hmtx")
	tagHhea = tagOf("hhea")
	tagHead = tagOf("head")
)

// reader is a bounds-checked big-endian cursor.
type reader struct {
	b   []byte
	off int
	bad bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n < 0 || n > len(r.b)-r.off {
		r.bad = true
		return nil
	}
	s := r.b[r.off : r.off+n]
	r.off += n
	return s
}

func (r *reader) u8() uint8 {
	if s := r.take(1); s != nil {
		return s[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if s := r.take(2); s != nil {
		return u16(s)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if s := r.take(4); s != nil {
		return u32(s)
	}
	return 0
}

func (r *reader) base128() uint32 {
	var v uint32
	for i := 0; i < 5; i++ {
		c := r.u8()
		if r.bad || (i == 0 && c == 0x80) || v&0xfe000000 != 0 {
			r.bad = true
			return 0
		}
		v = v<<7 | uint32(c&0x7f)
		if c&0x80 == 0 {
			return v
		}
	}
	r.bad = true
	return 0
}

func (r *reader) u255() int {
	c := r.u8()
	switch c {
	case 253:
		return int(r.u16())
	case 254:
		return int(r.u8()) + 253*2
	case 255:
		return int(r.u8()) + 253
	}
	return int(c)
}

type table2 struct {
	tag            uint32
	transformed    bool
	origLen        int64 // a uint32, so held where it never wraps
	srcLen         int
	srcOff         int
	dstOff, dstLen int
	csum           uint32
	done           bool
}

type font2 struct {
	flavor  uint32
	indices []int
}

// decode2 handles WOFF 2.0 (W3C Recommendation, 2018).
func decode2(b []byte, maxSize int, skipMeta bool) ([]byte, *Metadata, error) {
	r := &reader{b: b}
	r.take(4)
	flavor := r.u32()
	if uint64(r.u32()) != uint64(len(b)) {
		return nil, nil, ErrCorrupt
	}
	n := int(r.u16())
	r.u16() // reserved
	total := r.u32()
	compLen := r.u32()
	r.take(4) // version
	metaOff, metaLen, metaOrig := r.u32(), r.u32(), r.u32()
	privOff, privLen := r.u32(), r.u32()
	if r.bad || n == 0 {
		return nil, nil, ErrCorrupt
	}
	if uint64(total) > uint64(maxSize) {
		return nil, nil, ErrTooLarge
	}
	tables := make([]table2, n)
	src := 0
	for i := range tables {
		t := &tables[i]
		flag := r.u8()
		if flag&0x3f == 0x3f {
			t.tag = r.u32()
		} else {
			t.tag = tagOf(knownTags[flag&0x3f])
		}
		ver := flag >> 6
		if t.tag == tagGlyf || t.tag == tagLoca {
			t.transformed = ver == 0
		} else {
			t.transformed = ver != 0
		}
		orig := r.base128()
		srcLen := orig
		if t.transformed {
			srcLen = r.base128()
			if t.tag == tagLoca && srcLen != 0 {
				return nil, nil, ErrCorrupt
			}
			if t.tag != tagGlyf && t.tag != tagLoca && t.tag != tagHmtx {
				return nil, nil, ErrCorrupt // unknown transform
			}
		}
		t.origLen = int64(orig)
		t.srcOff = src
		if r.bad {
			return nil, nil, ErrCorrupt
		}
		// src <= maxSize here, so maxSize-src cannot overflow.
		if uint64(srcLen) > uint64(maxSize-src) {
			return nil, nil, ErrTooLarge
		}
		t.srcLen = int(srcLen)
		src += t.srcLen
	}
	uncompressed := src
	var fonts []font2
	collVersion := uint32(0)
	if flavor == tagOf("ttcf") {
		collVersion = r.u32()
		if collVersion != 0x00010000 && collVersion != 0x00020000 {
			return nil, nil, ErrCorrupt
		}
		nf := r.u255()
		if r.bad || nf == 0 {
			return nil, nil, ErrCorrupt
		}
		for i := 0; i < nf; i++ {
			nt := r.u255()
			f := font2{flavor: r.u32()}
			if r.bad || nt == 0 {
				return nil, nil, ErrCorrupt
			}
			glyfIdx, locaIdx := -1, -1
			for j := 0; j < nt; j++ {
				k := r.u255()
				if r.bad || k >= n {
					return nil, nil, ErrCorrupt
				}
				f.indices = append(f.indices, k)
				switch tables[k].tag {
				case tagGlyf:
					glyfIdx = k
				case tagLoca:
					locaIdx = k
				}
			}
			if (glyfIdx >= 0) != (locaIdx >= 0) || (glyfIdx >= 0 && locaIdx != glyfIdx+1) {
				return nil, nil, ErrCorrupt
			}
			fonts = append(fonts, f)
		}
	} else {
		f := font2{flavor: flavor}
		for i := range tables {
			f.indices = append(f.indices, i)
		}
		fonts = append(fonts, f)
	}
	compOff := r.off
	if !within(0, compLen, len(b)-compOff) {
		return nil, nil, ErrCorrupt
	}
	compEnd := compOff + int(compLen)
	// Block order: compressed data, metadata, private data, each 4-aligned.
	end := pad4(compEnd)
	md := &Metadata{}
	if metaOff != 0 {
		if uint64(metaOff) != uint64(end) || !within(metaOff, metaLen, len(b)) || !skipMeta && uint64(metaOrig) > uint64(maxSize) {
			return nil, nil, ErrCorrupt
		}
		if !skipMeta {
			x, err := brotliGrow(b[end:end+int(metaLen)], int(metaOrig))
			if err != nil {
				return nil, nil, err
			}
			md.XML = x
		}
		end = pad4(end + int(metaLen))
	}
	if privOff != 0 {
		if uint64(privOff) != uint64(end) || !within(privOff, privLen, len(b)) {
			return nil, nil, ErrCorrupt
		}
		md.Private = b[end : end+int(privLen)]
		end = pad4(end + int(privLen))
	}
	if end != pad4(len(b)) {
		return nil, nil, ErrCorrupt
	}
	if uncompressed < 1 || uncompressed/100 > len(b) {
		return nil, nil, ErrCorrupt // implausible ratio, as google/woff2
	}
	data, err := brotliExact(b[compOff:compEnd], uncompressed)
	if err != nil {
		return nil, nil, err
	}
	w := &writer{max: maxSize}
	// Headers: the sfnt (or TTC) header and every font's directory, with
	// entries sorted by tag; offsets and checksums are filled in later.
	entryPos := make([]map[uint32]int, len(fonts))
	hdrSum := make([]uint32, len(fonts))
	if collVersion != 0 {
		w.u32(tagOf("ttcf"))
		w.u32(collVersion)
		w.u32(uint32(len(fonts)))
		offs := w.grow(4 * len(fonts))
		if collVersion == 0x00020000 {
			w.grow(12)
		}
		for i := range fonts {
			binary.BigEndian.PutUint32(w.b[offs+4*i:], uint32(len(w.b)))
			hdrSum[i] = w.fontHeader(&fonts[i], tables, &entryPos[i])
		}
	} else {
		hdrSum[0] = w.fontHeader(&fonts[0], tables, &entryPos[0])
	}
	if w.err != nil {
		return nil, nil, w.err
	}
	for i := range fonts {
		if err := w.reconstruct(data, &fonts[i], tables, entryPos[i], hdrSum[i], i == 0); err != nil {
			return nil, nil, err
		}
	}
	return w.b, md, nil
}

// brotliGrow is brotliExact for the metadata block, which has no ratio
// check: the buffer grows with the data actually decoded instead of
// being allocated at the declared size, so a few bytes declaring 256 MiB
// cost what they decode to (#397).
func brotliGrow(src []byte, size int) ([]byte, error) {
	rd := brotli.NewReader(bytes.NewReader(src))
	defer rd.Close()
	buf := bytes.NewBuffer(make([]byte, 0, min(size, 4096+16*len(src))))
	n, err := buf.ReadFrom(io.LimitReader(rd, int64(size)+1))
	if err != nil || n != int64(size) {
		return nil, ErrCorrupt
	}
	return buf.Bytes(), nil
}

func brotliExact(src []byte, size int) ([]byte, error) {
	rd := brotli.NewReader(bytes.NewReader(src))
	defer rd.Close()
	out := make([]byte, size)
	if _, err := io.ReadFull(rd, out); err != nil {
		return nil, ErrCorrupt
	}
	var one [1]byte
	if n, _ := rd.Read(one[:]); n != 0 {
		return nil, ErrCorrupt
	}
	return out, nil
}

type writer struct {
	b   []byte
	max int
	err error
}

func (w *writer) grow(n int) int {
	p := len(w.b)
	if p+n > w.max {
		w.err = ErrTooLarge
		return p
	}
	w.b = append(w.b, make([]byte, n)...)
	return p
}

func (w *writer) u32(v uint32) {
	p := w.grow(4)
	if w.err == nil {
		binary.BigEndian.PutUint32(w.b[p:], v)
	}
}

func (w *writer) write(s []byte) int {
	p := w.grow(len(s))
	if w.err == nil {
		copy(w.b[p:], s)
	}
	return p
}

func (w *writer) pad() {
	if n := pad4(len(w.b)) - len(w.b); n > 0 {
		w.grow(n)
	}
}

// fontHeader writes one font's offset table and empty, tag-sorted entries.
func (w *writer) fontHeader(f *font2, tables []table2, pos *map[uint32]int) uint32 {
	sort.SliceStable(f.indices, func(i, j int) bool { return tables[f.indices[i]].tag < tables[f.indices[j]].tag })
	start := w.grow(12)
	if w.err != nil {
		return 0
	}
	offsetTable(w.b[start:], f.flavor, len(f.indices))
	*pos = map[uint32]int{}
	for _, k := range f.indices {
		p := w.grow(16)
		if w.err != nil {
			return 0
		}
		binary.BigEndian.PutUint32(w.b[p:], tables[k].tag)
		(*pos)[tables[k].tag] = p
	}
	return checksum(w.b[start:])
}

func (w *writer) reconstruct(data []byte, f *font2, tables []table2, pos map[uint32]int, fontSum uint32, first bool) error {
	// Visit tables in their WOFF2 order (the order data is laid out in),
	// not the sorted directory order.
	order := append([]int(nil), f.indices...)
	sort.Ints(order)
	var glyf, loca, hhea *table2
	for _, k := range order {
		switch tables[k].tag {
		case tagGlyf:
			glyf = &tables[k]
		case tagLoca:
			loca = &tables[k]
		case tagHhea:
			hhea = &tables[k]
		}
	}
	if (glyf == nil) != (loca == nil) || (glyf != nil && glyf.transformed != loca.transformed) {
		return ErrCorrupt
	}
	var info glyfInfo
	numHMetrics := 0
	if hhea != nil {
		if hhea.srcLen < 36 {
			return ErrCorrupt
		}
		numHMetrics = int(u16(data[hhea.srcOff+34:]))
	}
	for _, k := range order {
		t := &tables[k]
		if t.done {
			if first {
				return ErrCorrupt
			}
		} else {
			src := data[t.srcOff : t.srcOff+t.srcLen]
			switch {
			case !t.transformed:
				if t.tag == tagHead {
					if len(src) < 12 {
						return ErrCorrupt
					}
					binary.BigEndian.PutUint32(src[8:], 0)
				}
				t.dstOff = w.write(src)
				t.dstLen = len(src)
				t.csum = checksum(src)
			case t.tag == tagGlyf:
				if err := w.reconstructGlyf(src, t, loca, &info); err != nil {
					return err
				}
			case t.tag == tagLoca:
				// Written right after glyf, which must come first.
				if glyf == nil || !glyf.done {
					return ErrCorrupt
				}
			case t.tag == tagHmtx:
				if glyf == nil || !glyf.done {
					return ErrCorrupt
				}
				h, err := reconstructHmtx(src, info.numGlyphs, numHMetrics, info.xMins)
				if err != nil {
					return err
				}
				t.dstOff = w.write(h)
				t.dstLen = len(h)
				t.csum = checksum(h)
			}
			if w.err != nil {
				return w.err
			}
			w.pad()
			t.done = true
		}
		p := pos[t.tag]
		e := w.b[p+4 : p+16]
		binary.BigEndian.PutUint32(e, t.csum)
		binary.BigEndian.PutUint32(e[4:], uint32(t.dstOff))
		binary.BigEndian.PutUint32(e[8:], uint32(t.dstLen))
		fontSum += t.csum + checksum(w.b[p+4:p+16])
	}
	for _, k := range f.indices {
		if t := &tables[k]; t.tag == tagHead {
			if t.dstLen < 12 {
				return ErrCorrupt
			}
			binary.BigEndian.PutUint32(w.b[t.dstOff+8:], 0xB1B0AFBA-fontSum)
		}
	}
	return w.err
}

func reconstructHmtx(src []byte, numGlyphs, numHMetrics int, xMins []int16) ([]byte, error) {
	r := &reader{b: src}
	flags := r.u8()
	propLSB := flags&1 == 0
	monoLSB := flags&2 == 0
	if flags&0xfc != 0 || (propLSB && monoLSB) || numHMetrics < 1 || numHMetrics > numGlyphs {
		return nil, ErrCorrupt
	}
	adv := make([]uint16, numHMetrics)
	for i := range adv {
		adv[i] = r.u16()
	}
	lsb := make([]int16, numGlyphs)
	for i := range lsb {
		if (i < numHMetrics && propLSB) || (i >= numHMetrics && monoLSB) {
			lsb[i] = int16(r.u16())
		} else {
			lsb[i] = xMins[i]
		}
	}
	if r.bad {
		return nil, ErrCorrupt
	}
	out := make([]byte, 0, 2*numGlyphs+2*numHMetrics)
	for i := 0; i < numGlyphs; i++ {
		if i < numHMetrics {
			out = binary.BigEndian.AppendUint16(out, adv[i])
		}
		out = binary.BigEndian.AppendUint16(out, uint16(lsb[i]))
	}
	return out, nil
}
