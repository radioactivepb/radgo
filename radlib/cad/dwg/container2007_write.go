package dwg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"unicode/utf16"
)

// The writing half of the container of R2007 (ODA spec chapter 5); see
// container2007.go for the reading half and PROVENANCE.md, "R2007
// (AC1021): the container", for what the files of AutoCAD settled.

// rsCode is a Reed-Solomon code with code words of 255 bytes (§5.13 pp.
// 65-66). Byte i of a code word is the coefficient of x^i; the parity bytes
// are the last.
type rsCode struct {
	k        int
	exp, log [256]uint8
	gen      []uint8 // the generator, from the highest power down, without its first 1
}

// newRS returns the code with k data bytes and the primitive polynomial
// poly. The spec has the polynomial, the files of AutoCAD the roots of the
// generator: a to the powers 1 to 255-k, with a = x (PROVENANCE.md).
func newRS(k, poly int) *rsCode {
	c := &rsCode{k: k}
	for i, x := 0, 1; i < 255; i++ {
		c.exp[i], c.log[x] = uint8(x), uint8(i)
		if x <<= 1; x&0x100 != 0 {
			x ^= poly
		}
	}
	// encode takes the bytes from the first to the last as powers from the
	// highest down, the reverse of the order in a code word, so that the
	// parity comes last. In that order the roots are the inverses.
	g := []uint8{1}
	for r := 1; r <= rsCodeword-k; r++ {
		root := c.exp[255-r]
		n := append(g, 0)
		for i := len(n) - 1; i > 0; i-- {
			n[i] ^= c.mul(n[i-1], root)
		}
		g = n
	}
	c.gen = g[1:]
	return c
}

func (c *rsCode) mul(a, b uint8) uint8 {
	if a == 0 || b == 0 {
		return 0
	}
	return c.exp[(int(c.log[a])+int(c.log[b]))%255]
}

// parity returns the parity bytes of a block of k bytes.
func (c *rsCode) parity(data []byte) []byte {
	p := make([]byte, len(c.gen))
	for _, v := range data {
		f := p[0] ^ v
		copy(p, p[1:])
		p[len(p)-1] = 0
		if f != 0 {
			for j, g := range c.gen {
				p[j] ^= c.mul(f, g)
			}
		}
	}
	return p
}

var (
	rsSystem = newRS(rsSystemK, 0x169) // 1, 0, 0, 1, 0, 1, 1, 0 from x^0 up, and x^8
	rsData   = newRS(rsDataK, 0x11D)   // 1, 0, 1, 1, 1, 0, 0, 0
)

// interleaved returns data as code words, interleaved (§5.13.2 p. 66): the
// reverse of deinterleave. fill fills up the last block.
func (c *rsCode) interleaved(data, fill []byte) []byte {
	blocks := (len(data) + c.k - 1) / c.k
	full := make([]byte, blocks*c.k)
	copy(full[copy(full, data):], fill)
	out := make([]byte, blocks*rsCodeword)
	for j := range blocks {
		block := full[j*c.k : (j+1)*c.k]
		for i, v := range block {
			out[i*blocks+j] = v
		}
		for i, v := range c.parity(block) {
			out[(c.k+i)*blocks+j] = v
		}
	}
	return out
}

// plain returns the parity bytes of data for a page that is not interleaved
// (§5.13.1 p. 66). fill fills up the last block; it counts in the parity
// and is not stored (PROVENANCE.md).
func (c *rsCode) plain(data, fill []byte) []byte {
	var out []byte
	for len(data) > 0 {
		n := min(len(data), c.k)
		block := append(append(make([]byte, 0, c.k), data[:n]...), fill[:c.k-n]...)
		out = append(out, c.parity(block)...)
		data = data[n:]
	}
	return out
}

// crcRandom is the CRC random encoding (§5.11 pp. 58-60): a table of
// pseudo-random numbers that fills up blocks and pages and hides values.
type crcRandom struct {
	table [0x270]uint32
	index int
	fill  []byte // the padding, 0x200 bytes
}

func newCRCRandom(seed uint64) *crcRandom {
	r := &crcRandom{index: 0x80} // the padding took the first 0x80
	r.table[0] = uint32(seed)*0x343fd + 0x269ec3
	r.table[1] = uint32(seed>>32)*0x343fd + 0x269ec3
	for i := 2; i < len(r.table); i++ {
		v := r.table[i-1]
		r.table[i] = (v>>30^v)*0x6c078965 + uint32(i)
	}
	for _, v := range r.table[:0x80] {
		r.fill = binaryLE32(r.fill, v)
	}
	return r
}

// next returns the next random value. The order of its halves is AutoCAD's,
// not that of the spec (PROVENANCE.md).
func (r *crcRandom) next() uint64 {
	if r.index += 2; r.index >= len(r.table) {
		r.index = 0
	}
	return uint64(r.table[r.index])<<32 | uint64(r.table[r.index+1])
}

// encode hides the low ten bits of v; crcDecode takes them out.
func (r *crcRandom) encode(v uint32) uint64 {
	e := r.next()
	for i, bit := range crcBits {
		e = e&^(1<<bit) | uint64(v>>i&1)<<bit
	}
	return e
}

// pad appends random bytes to p, up to n bytes in all.
func (r *crcRandom) pad(p []byte, n int) []byte {
	for len(p) < n {
		p = append(p, r.fill[:min(n-len(p), len(r.fill))]...)
	}
	return p
}

// randomSeed is the seed of the CRC random encoding of every file, so that
// the same drawing gives the same bytes. AutoCAD takes another for each file.
const randomSeed = 0x2000010120000101

// layout2007 is how the pages of a section are stored (§5.2 pp. 41-44).
type layout2007 struct {
	hash     uint32
	pageSize int
	plain    bool // encoding 1: stored, not interleaved; the page has the section's size
}

var layouts2007 = map[string]layout2007{
	secPreview:     {0x40aa0473, 0x400, true},
	secSummaryInfo: {0x717a060f, 0x80, true},
	secRevHistory:  {0x60a205b3, 0x1000, false},
	secObjects:     {0x674c05a9, 0xf800, false},
	secFreeSpace:   {0x77e2061f, 0xf800, false},
	secTemplate:    {0x4a1404ce, 0x400, false},
	secHandles:     {0x3f6e0450, 0xf800, false},
	secClasses:     {0x3f54045f, 0xf800, false},
	secAuxHeader:   {0x54f0050a, 0x800, false},
	secHeader:      {0x32b803d9, 0x800, false},
	secEmpty:       {0, 0xf800, false},
}

// writer2007 writes an R2007 file.
type writer2007 struct {
	random *crcRandom
	out    []byte
	pages  [][2]int // size and number, in file order
}

// add appends a page.
func (w *writer2007) add(page []byte) (id int) {
	id = len(w.pages) + 1
	w.pages = append(w.pages, [2]int{len(page), id})
	w.out = append(w.out, page...)
	return id
}

// align is n rounded up to a multiple of a, a power of 2.
func align(n, a int) int { return (n + a - 1) &^ (a - 1) }

// dataPages writes the pages of a section and returns their entries of the
// section map (§5.2 p. 40).
func (w *writer2007) dataPages(data []byte, l layout2007) (list []byte) {
	for start := 0; start < len(data); start += l.pageSize {
		d := data[start:min(start+l.pageSize, len(data))]
		comp := d
		var page []byte
		if l.plain {
			// The bytes after the data are zeros up to a multiple of 8; the
			// parity follows them.
			page = append(append(page, d...), make([]byte, -len(d)&7)...)
			page = append(page, rsData.plain(page, w.random.fill)...)
			blocks := (l.pageSize + rsDataK - 1) / rsDataK
			page = w.random.pad(page, align(l.pageSize+blocks*(rsCodeword-rsDataK), pageAlign))
		} else {
			if len(bytes.Trim(d, "\x00")) == 0 && start+l.pageSize < len(data) {
				continue // a page of zeros is not stored
			}
			if c := lz7Compress(d); len(c) < len(d) {
				comp = c
			}
			page = append(append(page, comp...), make([]byte, -len(comp)&7)...)
			page = rsData.interleaved(page, w.random.fill)
			page = w.random.pad(page, align(len(page), pageAlign))
		}
		id := w.add(page)
		for _, v := range []uint64{uint64(start), uint64(l.pageSize), uint64(id), uint64(len(d)), uint64(len(comp)),
			uint64(checksum2007(0, d)), crc64(crcSeed1(0, len(comp)), comp, true)} {
			list = binary.LittleEndian.AppendUint64(list, v)
		}
	}
	return list
}

// systemPage2007 is a system page (§5.3 pp. 48-49) with what the file header
// says of it.
type systemPage2007 struct {
	page              []byte
	size, comp, times int // the size of the data, compressed, and how often it is there
	crc, crcComp      uint64
}

// systemPageSize is the size of a system page for size bytes (§5.3.1 p. 49):
// it holds them twice.
func systemPageSize(size int) int {
	return max(0x400, align((2*align(size, 8)+rsSystemK-1)/rsSystemK*rsCodeword, pageAlign))
}

// systemPage makes a system page of pageSize bytes, or of the size that fits
// data when pageSize is 0.
func (w *writer2007) systemPage(data []byte, pageSize int) (s systemPage2007) {
	if pageSize == 0 {
		pageSize = systemPageSize(len(data))
	}
	comp := data
	if c := lz7Compress(data); len(c) < len(data) {
		comp = c
	}
	s.size, s.comp = len(data), len(comp)
	s.crc, s.crcComp = crc64(crcSeed1(0, len(data)), data, true), crc64(crcSeed1(0, len(comp)), comp, true)
	full := append(append([]byte(nil), comp...), make([]byte, -len(comp)&7)...)
	s.times = pageSize / rsCodeword * rsSystemK / len(full)
	s.page = w.random.pad(rsSystem.interleaved(bytes.Repeat(full, s.times), w.random.fill), pageSize)
	return s
}

// writeContainer2007 returns the R2007 file that holds secs, which are in the
// order of the section map (§5 pp. 35-66). The empty section is added.
func (b *builder) writeContainer2007(secs []*section) ([]byte, error) {
	w := &writer2007{random: newCRCRandom(randomSeed)}
	lists, first, total := map[string][]byte{}, map[string]int{}, 0
	// The pages of the page map come first, and their size is known only when
	// the others are counted: the pages here have their offsets from the
	// first of the others.
	for _, name := range streamOrder {
		for _, s := range secs {
			if s.name != name {
				continue
			}
			if total += len(s.data); total > math.MaxInt32/2 {
				return nil, fmt.Errorf("%w: more than 1 GiB of data", ErrInvalid)
			}
			first[name] = len(w.out)
			lists[name] = w.dataPages(s.data, layouts2007[name])
		}
	}

	var sm []byte
	for _, s := range append(secs, &section{name: secEmpty}) {
		l := layouts2007[s.name]
		name, encoding := utf16.Encode([]rune(s.name)), uint64(4)
		if l.plain {
			encoding = 1
		}
		if len(name) > 0 {
			name = append(name, 0)
		}
		for _, v := range []uint64{uint64(len(s.data)), uint64(l.pageSize), 0, uint64(l.hash), uint64(2 * len(name)), 0,
			encoding, uint64(len(lists[s.name]) / 56)} {
			sm = binary.LittleEndian.AppendUint64(sm, v)
		}
		for _, u := range name {
			sm = append(sm, byte(u), byte(u>>8))
		}
		sm = append(sm, lists[s.name]...)
	}
	sections := w.systemPage(sm, 0)
	sm1 := w.add(sections.page)
	sm2 := w.add(sections.page)

	// The page map, which lists its own two pages in front (§5.2 p. 39: a
	// page fits five entries more than there are data pages).
	n := len(w.pages) + 2
	size := systemPageSize(16 * (n + 1))
	var pm []byte
	for _, p := range append([][2]int{{size, n - 1}, {size, n}}, w.pages...) {
		pm = binary.LittleEndian.AppendUint64(pm, uint64(p[0]))
		pm = binary.LittleEndian.AppendUint64(pm, uint64(p[1]))
	}
	pages := w.systemPage(pm, size)

	base := pages2007At + 2*size
	end := base + len(w.out)
	if int64(end) > math.MaxInt32-header2007Page {
		return nil, errFileSize
	}
	h := w.fileHeader(map[int]uint64{ // §5.2 pp. 37-39
		0x00: 0x70, // header size
		0x08: uint64(end + header2007Page),
		0x10: pages.crcComp,
		0x18: uint64(pages.times),
		0x28: uint64(size), // the second page map
		0x30: uint64(n),
		0x38: 0, // the page map
		0x40: uint64(n - 1),
		0x48: uint64(end - pages2007At), // the second file header
		0x50: uint64(pages.comp),
		0x58: uint64(pages.size),
		0x60: uint64(n),
		0x68: uint64(n), // the highest number
		0x70: 0x20,
		0x78: 0x40,
		0x80: pages.crc,
		0x88: 0xf800,
		0x90: 4,
		0x98: 1,
		0xA0: uint64(len(secs) + 1),
		0xA8: sections.crc,
		0xB0: uint64(sections.comp),
		0xB8: uint64(sm2),
		0xC0: uint64(sm1),
		0xC8: uint64(sections.size),
		0xD0: sections.crcComp,
		0xD8: uint64(sections.times),
		0xE8: 0x60100, // stream version
	})

	out := make([]byte, header2007At, end+header2007Page)
	b.versionBytes(out)
	out[0x0C] = 3 // as in R2004
	putLE32(out[0x0D:], uint32(base+first[secPreview]))
	out[0x13], out[0x14] = codePage&0xFF, codePage>>8
	putLE32(out[0x20:], uint32(base+first[secSummaryInfo]))
	putLE32(out[0x28:], header2007At)
	out = append(out, h...)
	out = append(append(out, pages.page...), pages.page...)
	out = append(out, w.out...)
	return append(out, h...), nil
}

// fileHeader makes the file header page (§5.2.1 pp. 44-48) from the fields of
// the file header data that are numbers. The CRC seed is 0.
func (w *writer2007) fileHeader(fields map[int]uint64) []byte {
	le := binary.LittleEndian
	data := make([]byte, header2007Size)
	for at, v := range fields {
		le.PutUint64(data[at:], v)
	}
	r := w.random
	le.PutUint64(data[0xE0:], r.encode(0)) // the seed of the section map
	le.PutUint64(data[0x20:], r.encode(0)) // and of the page map
	random1, random2 := r.next(), r.next()
	check := checkData(random1, random2, r.encode(0))
	le.PutUint64(data[0xF8:], r.encode(0)) // CrcSeedEncoded
	le.PutUint64(data[0x100:], randomSeed)
	le.PutUint64(data[0x108:], crc64(crcSeed2(0, len(data)), data, false))

	comp, size := lz7Compress(data), 0
	if size = len(comp); size >= len(data) {
		comp, size = data, -len(data)
	}
	// The block of §5.2.1.5 p. 47, as often as it fits.
	sequence := r.next()
	seq := le.AppendUint64(le.AppendUint64(nil, sequence), rotate(sequence, sequence))
	block := le.AppendUint64(nil, crc64(crcSeed1(0, len(seq)), seq, false))
	block = append(block, seq[:8]...)
	block = le.AppendUint64(block, crc64(crcSeed2(0, len(comp)), comp, false)) // the spec does not say which seed
	block = le.AppendUint64(block, uint64(uint32(int32(size))))
	block = append(block, comp...)
	block = r.pad(block, align(len(block), 8))
	full := bytes.Repeat(block, 3*rsSystemK/len(block))
	page := r.pad(rsSystem.interleaved(r.pad(full, 3*rsSystemK), nil), header2007Page-len(check))
	return append(page, check...)
}

// rotate is the function Encode of §5.2.1.1.5 p. 45.
func rotate(v, control uint64) uint64 { return bits.RotateLeft64(v, int(control&0x1f)) }

// checkData is the check data at the end of the file header page
// (§5.2.1.1.5 pp. 45-46) from two random values and the encoded CRC seed.
func checkData(random1, random2, seed uint64) []byte {
	le := binary.LittleEndian
	// Each value is rotated by the one before it; 0 stands for that one.
	sum := func(values [8]uint64, seed uint64, mirrored bool) uint64 {
		var p []byte
		last := random2
		for _, v := range values {
			if v == 0 {
				v = last
			}
			last = rotate(v, last)
			p = le.AppendUint64(p, last)
		}
		return crc64(seed, p, mirrored)
	}
	normal := sum([8]uint64{random1, 0, random2, 0, random1, 0, 0, 0}, ^random2, false)
	mirrored := sum([8]uint64{random1, normal, random2, normal, random1, normal, random2, 0}, ^random1, true)
	var p []byte
	for _, v := range []uint64{normal, mirrored, random1, random2, seed} {
		p = le.AppendUint64(p, v)
	}
	return p
}
