package dwg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
)

// The file container of R2004 (ODA spec chapter 4): a file header, then
// pages. Data sections, which have a name, take one page or more; two
// system sections, the section page map and the section map, say where the
// pages are and what they hold. R2010 and later use it too (§6 p. 67).

const (
	containerStart = 0x100 // of the first page (§4.4 p. 26)
	fileDataAt     = 0x80  // of the encrypted file header data (§4.1 p. 23)
	fileDataSize   = 0x6C
	pageAlign      = 0x20   // §4.3 p. 26
	pageSize       = 0x7400 // the normal page size (§4.5 pp. 27-29)
	sysHeaderSize  = 0x14   // §4.3 p. 25
	dataHeaderSize = 0x20   // §4.6 p. 31

	typePageMap    = 0x41630E3B // §4.3 p. 25
	typeSectionMap = 0x4163003B // §4.3 p. 25
	typeDataPage   = 0x4163043B // §4.6 p. 31
	dataPageMask   = 0x4164536B // §4.6 p. 30
)

// fileID starts the file header data (§4.1 p. 23), with its zero.
const fileID = "AcFssFcAJMB\x00"

// Names of data sections (§4.5 p. 29).
const (
	secEmpty       = ""
	secFileDepList = "AcDb:FileDepList"
	secPreview     = "AcDb:Preview"
	secSummaryInfo = "AcDb:SummaryInfo"
	secRevHistory  = "AcDb:RevHistory"
	secObjects     = "AcDb:AcDbObjects"
	secFreeSpace   = "AcDb:ObjFreeSpace"
	secTemplate    = "AcDb:Template"
	secHandles     = "AcDb:Handles"
	secClasses     = "AcDb:Classes"
	secAuxHeader   = "AcDb:AuxHeader"
	secHeader      = "AcDb:Header"
)

// magic is the number sequence of §4.1 p. 23: it masks the file header data
// and fills the space between pages.
var magic = func() (m [0x100]byte) {
	seed := uint32(1)
	for i := range m {
		seed = seed*0x343FD + 0x269EC3
		m[i] = byte(seed >> 16)
	}
	return
}()

// maskFileData masks or unmasks the file header data, in place.
func maskFileData(p []byte) {
	for i := range p {
		p[i] ^= magic[i]
	}
}

// pageChecksum is the checksum of §4.2 p. 25.
func pageChecksum(seed uint32, p []byte) uint32 {
	s1, s2 := seed&0xFFFF, seed>>16
	for len(p) > 0 {
		n := min(len(p), 0x15B0)
		for _, c := range p[:n] {
			s1 += uint32(c)
			s2 += s1
		}
		s1 %= 0xFFF1
		s2 %= 0xFFF1
		p = p[n:]
	}
	return s2<<16 | s1
}

// section is a data section to write.
type section struct {
	name     string
	data     []byte
	pageSize int
	stored   bool // not compressed
	unknown  bool // "Encrypted" is 2, unknown (§17 p. 95)
	id       int
	pages    []sectionPage
}

// sectionPage is an entry of the page list of a section (§4.5 p. 28).
type sectionPage struct {
	num, size int
	start     int64
}

// streamOrder is the order of the sections in the file (§4.5 p. 30), those
// that Write makes. R2007 has the same (PROVENANCE.md). The section map has
// another order (p. 29).
var streamOrder = []string{secSummaryInfo, secPreview, secFileDepList, secRevHistory, secObjects,
	secFreeSpace, secTemplate, secHandles, secClasses, secAuxHeader, secHeader}

// container writes an R2004 file.
type container struct {
	out   []byte
	pages [][2]int // number and size, in file order
	last  int      // the last page number
}

// pad fills the file up to the next page boundary with the magic numbers
// and returns the size of the page that started at at.
func (c *container) pad(at int) int {
	n := -len(c.out) & (pageAlign - 1)
	c.out = append(c.out, magic[:n]...)
	return len(c.out) - at
}

// dataPages writes the pages of s (§4.6 pp. 30-31). Every page holds a whole
// page of data; the last one is filled up with zeros. A compressed page of
// zeros only is left out (§4.5 p. 27), as AutoCAD does with the revision history.
func (c *container) dataPages(s *section) {
	for start := 0; start < len(s.data); start += s.pageSize {
		page := s.data[start:min(start+s.pageSize, len(s.data))]
		if len(page) < s.pageSize {
			page = append(make([]byte, 0, s.pageSize), page...)[:s.pageSize]
		}
		if !s.stored {
			if len(bytes.Trim(page, "\x00")) == 0 {
				continue
			}
			page = lzCompress(page)
		}
		at := len(c.out)
		c.last++
		c.out = append(c.out, make([]byte, dataHeaderSize)...)
		c.out = append(c.out, page...)
		size := c.pad(at)
		h := c.out[at : at+dataHeaderSize]
		sum := pageChecksum(0, page)
		putLE32(h, typeDataPage)
		putLE32(h[0x04:], uint32(s.id))
		putLE32(h[0x08:], uint32(len(page)))
		putLE32(h[0x0C:], uint32(size))
		binary.LittleEndian.PutUint64(h[0x10:], uint64(start))
		putLE32(h[0x1C:], sum)
		putLE32(h[0x18:], pageChecksum(sum, h))
		maskPageHeader(h, at)
		s.pages = append(s.pages, sectionPage{num: c.last, size: len(page), start: int64(start)})
		c.pages = append(c.pages, [2]int{c.last, size})
	}
}

// maskPageHeader masks or unmasks a data page header at file offset at.
func maskPageHeader(h []byte, at int) {
	for i := 0; i < dataHeaderSize; i += 4 {
		putLE32(h[i:], le32(h[i:])^dataPageMask^uint32(at))
	}
}

// systemPage encodes a system section page (§4.3 pp. 25-26), without the
// fill after it.
func systemPage(typ uint32, data []byte) []byte {
	comp := lzCompress(data)
	p := make([]byte, sysHeaderSize, 2*sysHeaderSize+len(comp))
	putLE32(p, typ)
	putLE32(p[0x04:], uint32(len(data)))
	putLE32(p[0x08:], uint32(len(comp)))
	putLE32(p[0x0C:], 2)
	putLE32(p[0x10:], pageChecksum(pageChecksum(0, p[:sysHeaderSize]), comp))
	p = append(p, comp...)
	end := make([]byte, sysHeaderSize)
	putLE32(end, typ)
	putLE32(end[0x0C:], 2)
	return append(p, end...)
}

// sectionMap encodes the section map (§4.5 pp. 27-28).
func sectionMap(secs []*section) []byte {
	n := uint32(len(secs))
	var p []byte
	for _, v := range []uint32{n, 2, pageSize, 0, n} {
		p = binaryLE32(p, v)
	}
	for _, s := range secs {
		p = binary.LittleEndian.AppendUint64(p, uint64(len(s.data)))
		compressed, encrypted := uint32(2), uint32(0)
		if s.stored {
			compressed = 1
		}
		if s.unknown {
			encrypted = 2
		}
		// The 1 is "Unknown (long)" (p. 28); AutoCAD writes it.
		for _, v := range []uint32{uint32(len(s.pages)), uint32(s.pageSize), 1, compressed, uint32(s.id), encrypted} {
			p = binaryLE32(p, v)
		}
		var name [64]byte
		copy(name[:], s.name)
		p = append(p, name[:]...)
		for _, g := range s.pages {
			p = binaryLE32(p, uint32(g.num))
			p = binaryLE32(p, uint32(g.size))
			p = binary.LittleEndian.AppendUint64(p, uint64(g.start))
		}
	}
	return p
}

// writeContainer returns the file that holds secs, which are in the order
// of the section map. The empty section is added.
func writeContainer(secs []*section) ([]byte, error) {
	secs = append([]*section{{name: secEmpty, pageSize: pageSize}}, secs...)
	byName := map[string]*section{}
	for i, s := range secs {
		if i > 0 { // numbered down to 1 (§4.5 p. 28)
			s.id = len(secs) - i
		}
		byName[s.name] = s
	}
	c := &container{out: make([]byte, containerStart)}
	first := map[string]int{} // the file offset of each section
	total := 0
	for _, name := range streamOrder {
		s := byName[name]
		if s == nil { // a section that not every version has
			continue
		}
		if total += len(s.data); total > math.MaxInt32/2 {
			return nil, errFileSize
		}
		first[name] = len(c.out)
		c.dataPages(s)
	}

	// The two system pages: the section map, after one page number that is
	// left out (§4.4 p. 27, "with a gap of 1"), and the page map, which lists
	// itself last. AutoCAD gives the page map the size of the section map,
	// which is larger, in place of its own (PROVENANCE.md, "Observed").
	mapID := c.last + 2
	at := len(c.out)
	c.out = append(c.out, systemPage(typeSectionMap, sectionMap(secs))...)
	size := c.pad(at)
	c.last = mapID + 1
	c.pages = append(c.pages, [2]int{mapID, size}, [2]int{c.last, size})
	pageMapAt := len(c.out)
	var pageMap []byte
	for _, g := range c.pages {
		pageMap = binaryLE32(pageMap, uint32(g[0]))
		pageMap = binaryLE32(pageMap, uint32(g[1]))
	}
	page := systemPage(typePageMap, pageMap)
	if len(page) > size {
		return nil, fmt.Errorf("dwg: the page map of %d bytes is larger than the section map", len(page))
	}
	c.out = append(c.out, page...)
	if int64(len(c.out)) > math.MaxInt32-fileDataSize {
		return nil, errFileSize
	}

	// File header data (§4.1 pp. 23-24), masked, at the start and the end:
	// right after the page map, before the end that its listed size gives.
	// Like the address of the page map, that end counts from the first page.
	end := len(c.out)
	data := make([]byte, fileDataSize)
	copy(data, fileID)
	for _, f := range [][2]int{
		{0x10, fileDataSize}, {0x14, 4},
		{0x24, 1}, // unknown
		{0x28, c.last}, {0x2C, pageMapAt + size - containerStart}, {0x34, end},
		{0x40, len(c.pages)},
		{0x44, 0x20}, {0x48, 0x80}, {0x4C, 0x40},
		{0x50, c.last}, {0x54, pageMapAt - containerStart},
		{0x5C, mapID}, {0x60, c.last},
	} {
		putLE32(data[f[0]:], uint32(f[1]))
	}
	putLE32(data[0x68:], crc32.ChecksumIEEE(data)) // over its own zeros too
	maskFileData(data)
	c.out = append(c.out, data...)

	// File header (§4.1 pp. 22-23).
	h := c.out[:containerStart]
	copy(h, R2004)
	h[0x0C] = 3 // AutoCAD's; the spec has 0, 1 or 3
	putLE32(h[0x0D:], uint32(first[secPreview]+dataHeaderSize))
	h[0x11] = appVersion
	h[0x13], h[0x14] = codePage&0xFF, codePage>>8
	putLE32(h[0x20:], uint32(first[secSummaryInfo]+dataHeaderSize))
	putLE32(h[0x28:], fileDataAt)
	copy(h[fileDataAt:], data)
	copy(h[fileDataAt+fileDataSize:], magic[fileDataAt+fileDataSize:])
	return c.out, nil
}

// containerReader reads the sections of an R2004 file.
type containerReader struct {
	b      []byte
	left   int64 // bytes that may still be decompressed
	strict bool
	pages  map[int][2]int // number: offset, size
	secs   map[string]*readSection
	order  []string // the names in the section map, for the strict reader
}

// readSection is a section description (§4.5 pp. 27-28) with its pages.
type readSection struct {
	size       uint64
	count      int
	pageSize   uint32
	compressed uint32
	id         uint32
	encrypted  uint32
	list       []byte // the page entries, 16 bytes each
	backed     int64  // what section read from pages, without the zeros that have none
}

// maxExpansion limits what the pages of a file decompress to: this many
// times the file, plus a fixed amount for files of a few pages, each filled
// up with zeros. The spec sets no limit; a page can hold up to about 250
// times its size.
const maxExpansion = 64

// openContainer checks the file header and reads the two maps. It limits
// what the file may decompress to, in all, to max bytes.
func openContainer(b []byte, max int64, strict bool) (*containerReader, error) {
	if len(b) < containerStart {
		return nil, formatErr("file too short")
	}
	if f := le32(b[0x18:]); f&3 != 0 {
		return nil, unsupported("encrypted file (security flags %#x)", f)
	}
	c := &containerReader{b: b, strict: strict, pages: map[int][2]int{}, secs: map[string]*readSection{},
		left: min(max, maxExpansion*int64(len(b))+4<<20)}
	data := bytes.Clone(b[fileDataAt : fileDataAt+fileDataSize])
	maskFileData(data)
	if string(data[:len(fileID)]) != fileID {
		return nil, formatErr("file header data")
	}
	sum := le32(data[0x68:])
	putLE32(data[0x68:], 0)
	if crc32.ChecksumIEEE(data) != sum {
		return nil, formatErr("file header CRC")
	}
	if strict {
		if err := c.strictHeader(data); err != nil {
			return nil, err
		}
	}

	// The section page map (§4.4 pp. 26-27) and from it the offsets.
	at := binary.LittleEndian.Uint64(data[0x54:])
	if at > uint64(len(b)) {
		return nil, formatErr("section page map outside the file")
	}
	pm, err := c.systemPage(int64(at)+containerStart, int64(len(b)), typePageMap)
	if err != nil {
		return nil, err
	}
	pos := int64(containerStart)
	for len(pm) > 0 {
		if len(pm) < 8 {
			return nil, formatErr("section page map cut short")
		}
		num, size := int32(le32(pm)), int64(le32(pm[4:]))
		pm = pm[8:]
		// The last page, the page map itself, may be listed as larger than
		// it is and so reach past the end of the file.
		if pos > int64(len(b)) || size > int64(len(b)) || num > 0 && size < dataHeaderSize {
			return nil, formatErr("page %d of %d bytes", num, size)
		}
		if num <= 0 { // a gap, with four more longs
			if num == 0 || len(pm) < 16 || strict {
				return nil, formatErr("section page map gap %d", num)
			}
			pm = pm[16:]
		} else if _, dup := c.pages[int(num)]; dup {
			return nil, formatErr("page %d is listed twice", num)
		} else {
			c.pages[int(num)] = [2]int{int(pos), int(min(size, int64(len(b))-pos))}
		}
		pos += size
	}

	sm, ok := c.pages[int(le32(data[0x5C:]))]
	if !ok {
		return nil, formatErr("no page of the section map")
	}
	m, err := c.systemPage(int64(sm[0]), int64(sm[0]+sm[1]), typeSectionMap)
	if err != nil {
		return nil, err
	}
	return c, c.readSectionMap(m)
}

// strictHeader checks the header fields that writeContainer sets, and the
// copy at the end of the file.
func (c *containerReader) strictHeader(data []byte) error {
	end := int(le32(data[0x34:]))
	if end != len(c.b)-fileDataSize || !bytes.Equal(c.b[end:], c.b[fileDataAt:fileDataAt+fileDataSize]) {
		return formatErr("second file header at %#x", end)
	}
	if !bytes.Equal(c.b[fileDataAt+fileDataSize:containerStart], magic[fileDataAt+fileDataSize:]) {
		return formatErr("bytes before the first page")
	}
	maint := byte(0) // the maintenance version, which later versions have
	if string(c.b[:6]) != string(R2004) {
		maint = c.b[0x0B]
	}
	if !bytes.Equal(c.b[6:0x0D], []byte{0, 0, 0, 0, 0, maint, 3}) {
		return formatErr("bytes 6-12 % x", c.b[6:0x0D])
	}
	return nil
}

// systemPage reads the system section page at file offset at, which ends
// before end (§4.3 pp. 25-26).
func (c *containerReader) systemPage(at, end int64, typ uint32) ([]byte, error) {
	if at%pageAlign != 0 || at+sysHeaderSize > end {
		return nil, formatErr("system page %#x at %#x", typ, at)
	}
	h := bytes.Clone(c.b[at : at+sysHeaderSize])
	size, comp, sum := int64(le32(h[4:])), int64(le32(h[8:])), le32(h[0x10:])
	if le32(h) != typ || le32(h[0x0C:]) != 2 {
		return nil, formatErr("system page at %#x has type %#x, want %#x", at, le32(h), typ)
	}
	if at+sysHeaderSize+comp > end {
		return nil, formatErr("system page at %#x reaches past its end", at)
	}
	// Each entry of the maps stands for a page of 32 bytes or more, or for
	// a section, so an honest map is smaller than the file.
	if size > int64(len(c.b))+1<<16 {
		return nil, formatErr("system page at %#x of %d bytes", at, size)
	}
	data := c.b[at+sysHeaderSize : at+sysHeaderSize+comp]
	putLE32(h[0x10:], 0)
	if pageChecksum(pageChecksum(0, h), data) != sum {
		return nil, formatErr("checksum of the system page at %#x", at)
	}
	out, err := c.decompress(nil, data, size)
	if err == nil && int64(len(out)) != size {
		err = formatErr("system page at %#x has %d bytes, not %d", at, len(out), size)
	}
	return out, err
}

// decompress appends the data of a page of up to size bytes to dst.
func (c *containerReader) decompress(dst, src []byte, size int64) ([]byte, error) {
	if err := c.take(size); err != nil {
		return nil, err
	}
	return lzDecompress(dst, src, int(size))
}

// backed is how much of a section that section returned came from pages.
func (c *containerReader) backed(name string) int64 { return c.secs[name].backed }

// take counts n bytes against the limit.
func (c *containerReader) take(n int64) error {
	if n > c.left {
		return tooLarge("its pages decompress to too much data")
	}
	c.left -= n
	return nil
}

// readSectionMap reads the section descriptions.
func (c *containerReader) readSectionMap(m []byte) error {
	short := formatErr("section map cut short")
	if len(m) < 20 {
		return short
	}
	n := le32(m)
	m = m[20:]
	for ; n > 0; n-- {
		if len(m) < 96 {
			return short
		}
		s := &readSection{size: binary.LittleEndian.Uint64(m), count: int(int32(le32(m[8:]))), pageSize: le32(m[0x0C:]),
			compressed: le32(m[0x14:]), id: le32(m[0x18:]), encrypted: le32(m[0x1C:])}
		name, _, _ := bytes.Cut(m[0x20:0x60], []byte{0})
		m = m[96:]
		if s.count < 0 || s.count > len(m)/16 {
			return short
		}
		s.list, m = m[:16*s.count], m[16*s.count:]
		if _, dup := c.secs[string(name)]; dup {
			return formatErr("two sections %q", name)
		}
		c.secs[string(name)] = s
		if c.strict {
			c.order = append(c.order, string(name))
		}
	}
	if c.strict && len(m) != 0 {
		return formatErr("%d bytes after the section map", len(m))
	}
	return nil
}

// section returns the data of a section, joined from its pages.
func (c *containerReader) section(name string) ([]byte, error) {
	s, ok := c.secs[name]
	switch {
	case !ok:
		return nil, formatErr("no section %q", name)
	case s.encrypted == 1:
		return nil, unsupported("encrypted section %q", name)
	case s.compressed != 1 && s.compressed != 2:
		return nil, formatErr("section %q: compression %d", name, s.compressed)
	case s.size > uint64(c.left):
		return nil, tooLarge("section %q of %d bytes", name, s.size)
	case s.size > 0 && s.pageSize == 0:
		return nil, formatErr("section %q: page size 0", name)
	}
	size, ps := int64(s.size), int64(s.pageSize)
	// Room for the whole section at once, and its last page. No more can
	// come: every byte counts against c.left.
	var out []byte
	if size > 0 {
		out = make([]byte, 0, min(c.left, (size+ps-1)/ps*ps))
	}
	zero := func(to int64) error { // pages of zeros are not stored
		if err := c.take(to - int64(len(out))); err != nil {
			return err
		}
		out = append(out, make([]byte, to-int64(len(out)))...)
		return nil
	}
	for l := s.list; len(l) > 0; l = l[16:] {
		num, start := int(le32(l)), binary.LittleEndian.Uint64(l[8:])
		if start < uint64(len(out)) || start >= s.size || start%uint64(ps) != 0 {
			return nil, formatErr("section %q: page %d starts at %#x", name, num, start)
		}
		if err := zero(int64(start)); err != nil {
			return nil, err
		}
		p, ok := c.pages[num]
		if !ok {
			return nil, formatErr("section %q: no page %d", name, num)
		}
		delete(c.pages, num) // a page is part of one section, once
		data, err := c.dataPage(p, s, start)
		if err != nil {
			return nil, formatErr("section %q, page %d: %v", name, num, err)
		}
		want := min(ps, size-int64(start)) // the part of the page that counts
		if s.compressed == 1 {
			if err := c.take(want); err != nil {
				return nil, err
			}
			out = append(out, data...)
		} else if out, err = c.decompress(out, data, ps); err != nil {
			return nil, err
		}
		if got := int64(len(out)) - int64(start); got < want || c.strict && got != ps {
			return nil, formatErr("section %q, page %d: %d bytes, not %d", name, num, got, want)
		}
		out = out[:int64(start)+want]
		s.backed += want
	}
	if int64(len(out)) < size {
		if err := zero(size); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// dataPage checks the page p of s (§4.6 pp. 30-31) and returns what it
// stores.
func (c *containerReader) dataPage(p [2]int, s *readSection, start uint64) ([]byte, error) {
	if p[0]%pageAlign != 0 || p[1] < dataHeaderSize {
		return nil, fmt.Errorf("at %#x, %d bytes", p[0], p[1])
	}
	h := bytes.Clone(c.b[p[0] : p[0]+dataHeaderSize])
	maskPageHeader(h, p[0])
	size, sum, hsum := int64(le32(h[8:])), le32(h[0x1C:]), le32(h[0x18:])
	if le32(h) != typeDataPage {
		return nil, fmt.Errorf("type %#x", le32(h))
	}
	if size > int64(p[1]-dataHeaderSize) {
		return nil, fmt.Errorf("%d bytes in a page of %d", size, p[1])
	}
	if at := binary.LittleEndian.Uint64(h[0x10:]); at != start {
		return nil, fmt.Errorf("start %#x, the section map says %#x", at, start)
	}
	if c.strict && (le32(h[4:]) != s.id || int(le32(h[0x0C:])) != p[1]) {
		return nil, fmt.Errorf("header of section %d, %d bytes", le32(h[4:]), le32(h[0x0C:]))
	}
	putLE32(h[0x18:], 0)
	data := c.b[p[0]+dataHeaderSize : int64(p[0])+dataHeaderSize+size]
	if pageChecksum(0, data) != sum || pageChecksum(sum, h) != hsum {
		return nil, fmt.Errorf("checksum")
	}
	return data, nil
}
