package dwg

import (
	"encoding/binary"
	"unicode/utf16"
)

// The file container of R2007 (ODA spec chapter 5, pp. 35-66): 0x80 bytes
// of meta data, a file header page of 0x400 bytes, then pages. As in R2004
// a page map says where the pages are and a section map which pages make
// up each named section, but the pages have no headers: every size and
// CRC is in the maps and in the file header. Pages are stored as
// Reed-Solomon code words; this reader takes the data bytes out of them
// and does not use the parity bytes (see deinterleave).

const (
	header2007At   = 0x80  // of the file header page (§5.2 p. 37)
	header2007Page = 0x400 // its size
	header2007Size = 0x110 // of the file header data (§5.2 p. 37)
	pages2007At    = header2007At + header2007Page

	rsCodeword = 255 // §5.13 p. 66
	rsSystemK  = 239 // data bytes of a block of a system page
	rsDataK    = 251 // and of a data page
)

// deinterleave returns the data bytes, k of each, of blocks Reed-Solomon
// code words of 255 bytes that are stored interleaved in src (§5.13.2
// p. 66): byte i of block j is at blocks*i+j. The data bytes come first in
// a code word. The parity bytes are left alone: the spec names the code
// and its primitive polynomial but not the roots of the generator, so the
// parity cannot be checked from the spec alone; the CRCs guard the data.
// len(src) must be at least 255*blocks.
func deinterleave(src []byte, blocks, k int) []byte {
	out := make([]byte, blocks*k)
	for j := range blocks {
		for i := range k {
			out[j*k+i] = src[i*blocks+j]
		}
	}
	return out
}

// reader2007 reads the sections of an R2007 file.
type reader2007 struct {
	b     []byte
	left  int64            // of the decompressed size allowed
	seed  uint64           // CrcSeed of the file header
	pages map[int64][2]int // number: offset, size
	secs  map[string]*section2007
	order []string // the names, in the order of the section map
}

// section2007 is a section description (§5.2 pp. 39-40) with its pages.
type section2007 struct {
	size                 uint64
	pageSize             uint64 // "Max size"; pages of the objects are larger (PROVENANCE.md)
	encryption, encoding uint64
	hash                 uint64
	list                 []byte // the page entries, 56 bytes each
	backed               int64  // what section read from pages, without the zeros that have none
}

func le64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// check2007 is the error of a CRC or checksum that does not match. Files
// saved by AutoCAD pass every one of these checks (PROVENANCE.md).
func check2007(kind string, ok bool) error {
	if ok {
		return nil
	}
	return formatErr("%s does not match", kind)
}

// open2007 checks the file header page of an R2007 file and reads the two
// maps. It limits what the file may decompress to, in all, to max bytes.
func open2007(b []byte, max int64) (*reader2007, error) {
	if len(b) < pages2007At {
		return nil, formatErr("file too short")
	}
	if f := le32(b[0x18:]); f&3 != 0 { // as R2004 (§5.2 p. 36)
		return nil, unsupported("encrypted file (security flags %#x)", f)
	}
	c := &reader2007{b: b, pages: map[int64][2]int{}, secs: map[string]*section2007{},
		left: min(max, maxExpansion*int64(len(b))+4<<20)}
	h, err := c.fileHeader()
	if err != nil {
		return nil, err
	}
	c.seed = le64(h[0xF0:])

	// The page map (§5.2 p. 39): pairs of a size and a number, in file
	// order from pages2007At.
	at := le64(h[0x38:])
	if at > uint64(len(b)) {
		return nil, formatErr("page map outside the file")
	}
	pm, err := c.systemPage("page map", int64(at)+pages2007At, int64(len(b)), h[0x50:], le64(h[0x58:]), le64(h[0x18:]),
		le64(h[0x20:]), le64(h[0x10:]), le64(h[0x80:]))
	if err != nil {
		return nil, err
	}
	pos := int64(pages2007At)
	for ; len(pm) >= 16; pm = pm[16:] {
		size, id := int64(le64(pm)), int64(le64(pm[8:]))
		if size == 0 && id == 0 { // what fills the map up
			continue
		}
		if size < 0 || size > int64(len(b)) || pos > int64(len(b)) || id == -id {
			return nil, formatErr("page %d of %d bytes", id, size)
		}
		if id > 0 { // a negative number marks a gap
			if _, dup := c.pages[id]; dup {
				return nil, formatErr("page %d is listed twice", id)
			}
			c.pages[id] = [2]int{int(pos), int(min(size, int64(len(b))-pos))}
		}
		pos += size
	}

	sm, ok := c.pages[int64(le64(h[0xC0:]))]
	if !ok {
		return nil, formatErr("no page of the section map")
	}
	m, err := c.systemPage("section map", int64(sm[0]), int64(sm[0]+sm[1]), h[0xB0:], le64(h[0xC8:]), le64(h[0xD8:]),
		le64(h[0xE0:]), le64(h[0xD0:]), le64(h[0xA8:]))
	if err != nil {
		return nil, err
	}
	return c, c.readSectionMap(m)
}

// fileHeader decodes the file header page and returns the file header
// data, header2007Size bytes (§5.2 pp. 37-39).
func (c *reader2007) fileHeader() ([]byte, error) {
	p := deinterleave(c.b[header2007At:header2007At+3*rsCodeword], 3, rsSystemK)
	n := int64(int32(le32(p[0x18:])))
	var h []byte
	switch {
	case n == -header2007Size: // stored
		h = p[0x20 : 0x20+header2007Size]
	case n > 0 && n <= int64(len(p)-0x20):
		var err error
		if h, err = lz7Decompress(nil, p[0x20:0x20+n], header2007Size); err != nil || len(h) != header2007Size {
			return nil, formatErr("file header data")
		}
	default:
		return nil, formatErr("file header data of %d bytes", n)
	}
	// The CRC of the data counts itself as zero (§5.2.1.2 p. 47).
	z := append(append([]byte(nil), h[:0x108]...), make([]byte, 8)...)
	return h, check2007("file header CRC", crc64(crcSeed2(0, len(z)), z, false) == le64(h[0x108:]))
}

// systemPage reads the system section page at file offset at, which ends
// before end (§5.3 pp. 48-49). sizes holds its compressed size; size is its
// size when decompressed and factor says how many times the data is there.
func (c *reader2007) systemPage(what string, at, end int64, sizes []byte, size, factor, seed, crcComp, crcData uint64) ([]byte, error) {
	comp := le64(sizes)
	// Each entry of the maps stands for a page or for a section, so an
	// honest map is smaller than the file.
	if at%pageAlign != 0 || at > end || size == 0 || size > uint64(len(c.b))+1<<16 || comp == 0 || comp > size ||
		factor == 0 || factor > uint64(len(c.b))/comp {
		return nil, formatErr("%s at %#x: %d bytes from %d, %d times", what, at, size, comp, factor)
	}
	// The data, filled up to a multiple of 8, is there factor times; that
	// gives the number of code words (§5.3 p. 49).
	total := (comp + 7) &^ 7 * factor // at most 8 times the file: no overflow
	blocks := (total + rsSystemK - 1) / rsSystemK
	if blocks*rsCodeword > uint64(end-at) {
		return nil, formatErr("%s at %#x reaches past its end", what, at)
	}
	data := deinterleave(c.b[at:at+int64(blocks)*rsCodeword], int(blocks), rsSystemK)[:comp]
	out := data
	if comp < size {
		if err := c.take(int64(size)); err != nil {
			return nil, err
		}
		var err error
		if out, err = lz7Decompress(nil, data, int(size)); err != nil || uint64(len(out)) != size {
			return nil, formatErr("%s at %#x does not decompress to %d bytes", what, at, size)
		}
	}
	seed = uint64(crcDecode(seed))
	if err := check2007(what+" CRC, compressed", crc64(crcSeed1(seed, len(data)), data, true) == crcComp); err != nil {
		return nil, err
	}
	return out, check2007(what+" CRC", crc64(crcSeed1(seed, len(out)), out, true) == crcData)
}

// take counts n bytes against the limit.
func (c *reader2007) take(n int64) error {
	if n > c.left {
		return tooLarge("its pages decompress to too much data")
	}
	c.left -= n
	return nil
}

// readSectionMap reads the section descriptions (§5.2 pp. 39-40).
func (c *reader2007) readSectionMap(m []byte) error {
	short := formatErr("section map cut short")
	for len(m) > 0 {
		if len(m) < 0x40 {
			return short
		}
		s := &section2007{size: le64(m), pageSize: le64(m[8:]), encryption: le64(m[0x10:]), hash: le64(m[0x18:]),
			encoding: le64(m[0x30:])}
		nameLen, count := le64(m[0x20:]), le64(m[0x38:])
		m = m[0x40:]
		// The length counts the bytes of the name, with its two zeros
		// (PROVENANCE.md; the spec has it count characters).
		if nameLen > 0x200 || nameLen%2 != 0 || nameLen > uint64(len(m)) {
			return short
		}
		u := make([]uint16, 0, nameLen/2)
		for i := uint64(0); i+1 < nameLen; i += 2 {
			if v := binary.LittleEndian.Uint16(m[i:]); v != 0 {
				u = append(u, v)
			}
		}
		name := string(utf16.Decode(u))
		m = m[nameLen:]
		if count > uint64(len(m))/56 {
			return short
		}
		s.list, m = m[:56*count], m[56*count:]
		if _, dup := c.secs[name]; dup {
			return formatErr("two sections %q", name)
		}
		c.secs[name] = s
		c.order = append(c.order, name)
	}
	return nil
}

// backed is how much of a section that section returned came from pages.
func (c *reader2007) backed(name string) int64 { return c.secs[name].backed }

// section returns the data of a section, joined from its pages (§5.2
// p. 40, §5.4 pp. 49-50).
func (c *reader2007) section(name string) ([]byte, error) {
	s, ok := c.secs[name]
	switch {
	case !ok:
		return nil, formatErr("no section %q", name)
	case s.encryption == 1:
		return nil, unsupported("encrypted section %q", name)
	case s.encoding != 1 && s.encoding != 4:
		return nil, formatErr("section %q: encoding %d", name, s.encoding)
	case s.size > uint64(c.left):
		return nil, tooLarge("section %q of %d bytes", name, s.size)
	}
	size := int64(s.size)
	// Room is made as the pages come: a section map can name many
	// sections of the largest size and no pages.
	var out []byte
	zero := func(to int64) error { // pages of zeros are not stored
		if err := c.take(to - int64(len(out))); err != nil {
			return err
		}
		out = append(out, make([]byte, to-int64(len(out)))...)
		return nil
	}
	for l := s.list; len(l) > 0; l = l[56:] {
		start, id, full, comp := le64(l), int64(le64(l[0x10:])), le64(l[0x18:]), le64(l[0x20:])
		if start < uint64(len(out)) || start >= s.size {
			return nil, formatErr("section %q: page %d starts at %#x", name, id, start)
		}
		if err := zero(int64(start)); err != nil {
			return nil, err
		}
		p, ok := c.pages[id]
		if !ok {
			return nil, formatErr("section %q: no page %d", name, id)
		}
		delete(c.pages, id) // a page is part of one section, once
		if full == 0 || full > uint64(c.left) || comp == 0 || comp > full || comp > uint64(p[1]) {
			return nil, formatErr("section %q, page %d: %d bytes from %d", name, id, full, comp)
		}
		if err := c.take(int64(full)); err != nil {
			return nil, err
		}
		data := c.b[p[0] : p[0]+p[1]]
		if s.encoding == 4 { // interleaved; otherwise the data is in front (§5.13.1 p. 66)
			blocks := (int(comp+7)&^7 + rsDataK - 1) / rsDataK
			if blocks*rsCodeword > p[1] {
				return nil, formatErr("section %q, page %d: %d code words in %d bytes", name, id, blocks, p[1])
			}
			data = deinterleave(data, blocks, rsDataK)
		}
		data = data[:comp]
		if err := check2007("page CRC", crc64(crcSeed1(c.seed, len(data)), data, true) == le64(l[0x30:])); err != nil {
			return nil, err
		}
		from := len(out)
		if comp < full {
			var err error
			if out, err = lz7Decompress(out, data, int(full)); err != nil || uint64(len(out)-from) != full {
				return nil, formatErr("section %q, page %d does not decompress to %d bytes", name, id, full)
			}
		} else {
			out = append(out, data...)
		}
		if err := check2007("page checksum", uint64(checksum2007(c.seed, out[from:])) == le64(l[0x28:])); err != nil {
			return nil, err
		}
		out = out[:min(int64(len(out)), size)]
		s.backed += int64(len(out) - from)
	}
	if int64(len(out)) < size {
		if err := zero(size); err != nil {
			return nil, err
		}
	}
	return out, nil
}
