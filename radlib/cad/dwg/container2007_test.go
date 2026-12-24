package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"testing"
	"unicode/utf16"
)

// lz7Compress compresses src for lz7Decompress, with every kind of copy
// instruction of §5.10.2. Tests only: Write makes no R2007 files.
func lz7Compress(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	type token struct { // bytes as they are, then a copy of n bytes from off back
		lit    []byte
		off, n int
	}
	var toks []token
	seen := map[[3]byte]int{}
	start := 0
	for i := 0; i+3 <= len(src); {
		key := [3]byte(src[i : i+3])
		j, ok := seen[key]
		seen[key] = i
		if !ok || i-j > 0xFFFF {
			i++
			continue
		}
		n := 3
		for i+n < len(src) && src[j+n] == src[i+n] && n < 0x1234 {
			n++
		}
		toks = append(toks, token{src[start:i], i - j, n})
		i += n
		start = i
	}
	toks = append(toks, token{lit: src[start:]})

	var out []byte
	literal := func(l []byte, head bool) {
		if n := len(l); head && n < 23 {
			out = append(out, byte(n-8))
		} else if head {
			out = append(out, 0x0F)
			if n -= 23; n < 0xff {
				out = append(out, byte(n))
			} else {
				out = append(out, 0xff)
				for n -= 0xff; n >= 0xffff; n -= 0xffff {
					out = append(out, 0xff, 0xff)
				}
				out = append(out, byte(n), byte(n>>8))
			}
		}
		for len(l) > 0 {
			o := lz7Order[min(len(l), 32)]
			enc := make([]byte, len(o))
			for i, at := range o {
				enc[at] = l[i]
			}
			out = append(out, enc...)
			l = l[len(o):]
		}
	}
	if l := toks[0].lit; len(l) < 8 {
		out = append(out, 0x20, 0, 0, byte(len(l)))
		literal(l, false)
	} else {
		literal(l, true)
	}
	for k, t := range toks[:len(toks)-1] {
		next := toks[k+1].lit
		low := byte(0)
		if len(next) < 8 {
			low = byte(len(next))
		}
		off, n := t.off, t.n
		switch o := off - 1; {
		case n <= 14 && off <= 0x200:
			out = append(out, byte(n<<4)|byte(o&15), byte(o>>4<<3)|low)
		case n <= 18 && off <= 0x2000:
			out = append(out, 0x10|byte(n-3), byte(o), byte(o>>8<<3)|low)
		case n >= 19 && n <= 50 && off <= 0x1000:
			l, op := n-19, byte(0)
			if len(t.lit) == 0 { // after a copy, not after bytes
				op = 0xF0
			}
			out = append(out, op|byte(l&15), byte(o), byte(l&0x10)<<3|byte(o>>8<<3)|low)
		case n <= 0xff:
			out = append(out, 0x20|byte(n&7), byte(off), byte(off>>8), byte(n&0xf8)|low)
		default:
			l := n - 0x100
			out = append(out, 0x28|byte(l&7), byte(o), byte(o>>8), byte(l>>3), byte(l>>11<<3)|low)
		}
		literal(next, len(next) >= 8)
	}
	return out
}

// lz7Inputs are inputs that reach every instruction of the compression.
func lz7Inputs() [][]byte {
	r := rand.New(rand.NewSource(7))
	noise := func(n int) []byte {
		p := make([]byte, n)
		r.Read(p)
		return p
	}
	in := [][]byte{nil, bytes.Repeat([]byte{0}, 0x110), make([]byte, 100000), noise(70000), noise(300),
		bytes.Repeat([]byte("abcdefg"), 4000), append(noise(0x1800), noise(0x1800)[:40]...)}
	for n := 1; n <= 70; n++ {
		in = append(in, noise(n))
	}
	// Repeats of every length and distance class, between runs of bytes
	// of every short length.
	var mix []byte
	block := noise(0x3000)
	mix = append(mix, block...)
	for i := 0; i < 600; i++ {
		back := []int{5, 0x150, 0x900, 0x1800, 0x2800}[i%5]
		n := 3 + (i*7)%330
		at := len(mix) - back
		mix = append(mix, mix[at:at+min(n, back)]...)
		mix = append(mix, noise(i%12)...)
	}
	return append(in, mix)
}

func TestLZ7RoundTrip(t *testing.T) {
	t.Parallel()
	for i, in := range lz7Inputs() {
		c := lz7Compress(in)
		out, err := lz7Decompress([]byte("x"), c, len(in))
		if err != nil || !bytes.Equal(out[1:], in) {
			t.Fatalf("input %d of %d bytes (%d compressed): %v, %d bytes back", i, len(in), len(c), err, len(out)-1)
		}
		if len(in) > 0 {
			if _, err := lz7Decompress(nil, c, len(in)-1); !errors.Is(err, ErrFormat) {
				t.Errorf("input %d with too little room: %v", i, err)
			}
		}
		for cut := 0; cut < len(c); cut += 1 + len(c)/50 { // cut short: no panic, never more than max
			if out, _ := lz7Decompress(nil, c[:cut], len(in)); len(out) > len(in) {
				t.Fatalf("input %d cut at %d: %d bytes", i, cut, len(out))
			}
		}
	}
}

// TestLZ7Order checks the copy table of §5.10.1: each line places every
// byte once.
func TestLZ7Order(t *testing.T) {
	for n := 1; n <= 32; n++ {
		seen := make([]bool, n)
		if len(lz7Order[n]) != n {
			t.Fatalf("%d: %d places", n, len(lz7Order[n]))
		}
		for _, i := range lz7Order[n] {
			if int(i) >= n || seen[i] {
				t.Fatalf("%d: place %d", n, i)
			}
			seen[i] = true
		}
	}
	if got := lz7Order[7]; !bytes.Equal(got, []byte{6, 5, 1, 2, 3, 4, 0}) {
		t.Errorf("7 bytes: %v", got)
	}
}

// TestCRC64Tables compares entries of the tables with the print of §5.12.
func TestCRC64Tables(t *testing.T) {
	for _, c := range []struct {
		got, want uint64
	}{
		{crc64Normal[1], 0x42f0e1eba9ea3693}, {crc64Normal[2], 0x85e1c3d753d46d26}, {crc64Normal[0x40], 0xda050215ea6c212f},
		{crc64Normal[255], 0x9afce626ce85b507}, {crc64Mirrored[1], 0x7ad870c830358979}, {crc64Mirrored[0x10], 0x7d08ff3b88be6f81},
		{crc64Mirrored[0x80], 0x95ac9329ac4bc9b5}, {crc64Mirrored[255], 0x29b7d047efec8728},
	} {
		if c.got != c.want {
			t.Errorf("%#x, want %#x", c.got, c.want)
		}
	}
	if got := crcDecode(0x0800000000000020); got != 0x201 {
		t.Errorf("crcDecode: %#x", got)
	}
}

// sec2007 is a section of a test file.
type sec2007 struct {
	name     string
	data     []byte
	pageSize int // of its data, per page
	encoding uint64
	crypt    uint64
}

// interleave is the reverse of deinterleave, with parity bytes of zero:
// the reader does not use them.
func interleave(data []byte, blocks, k int) []byte {
	data = append(bytes.Clone(data), make([]byte, blocks*k-len(data))...)
	out := make([]byte, blocks*rsCodeword)
	for j := range blocks {
		for i := range k {
			out[i*blocks+j] = data[j*k+i]
		}
	}
	return out
}

// sysPageSize is the size of a system page (§5.3.1 p. 49).
func sysPageSize(n int) int {
	aligned := (n + 7) &^ 7
	if size := (aligned*2 + rsSystemK - 1) / rsSystemK * rsCodeword; size >= 0x400 {
		return (size + pageAlign - 1) &^ (pageAlign - 1)
	}
	return 0x400
}

func pack7(data []byte) []byte {
	if c := lz7Compress(data); len(c) < len(data) {
		return c
	}
	return data
}

func le64s(p []byte, vs ...uint64) []byte {
	for _, v := range vs {
		p = binary.LittleEndian.AppendUint64(p, v)
	}
	return p
}

// sysPage2007 makes a system page of size bytes (§5.3) and returns the
// compressed size, the factor and the two CRCs with it.
func sysPage2007(data []byte, size int) (p []byte, comp, factor, crcComp, crcData uint64) {
	c := pack7(data)
	padded := append(bytes.Clone(c), make([]byte, -len(c)&7)...)
	factor = uint64(size / rsCodeword * rsSystemK / len(padded))
	all := bytes.Repeat(padded, int(factor))
	p = interleave(all, (len(all)+rsSystemK-1)/rsSystemK, rsSystemK)
	return append(p, make([]byte, size-len(p))...), uint64(len(c)),
		factor, crc64(crcSeed1(0, len(c)), c, true), crc64(crcSeed1(0, len(data)), data, true)
}

// build2007 makes an R2007 file of the sections (§5.2-§5.4): the page map
// first, as number 1, then the pages of the sections, then the section map.
func build2007(secs []sec2007) []byte {
	type page struct{ data []byte } // as stored, a multiple of pageAlign
	var pages []page
	var sm []byte
	for _, s := range secs {
		var list []byte
		for at := 0; at < len(s.data); at += s.pageSize {
			d := s.data[at:min(at+s.pageSize, len(s.data))]
			if len(bytes.Trim(d, "\x00")) == 0 && at+s.pageSize < len(s.data) {
				continue // a page of zeros is not stored
			}
			c := pack7(d)
			stored := append(bytes.Clone(c), make([]byte, -len(c)&7)...)
			if s.encoding == 4 {
				stored = interleave(stored, (len(stored)+rsDataK-1)/rsDataK, rsDataK)
			}
			stored = append(stored, make([]byte, -len(stored)&(pageAlign-1))...)
			pages = append(pages, page{stored})
			list = le64s(list, uint64(at), uint64(len(d)), uint64(len(pages)+1), uint64(len(d)), uint64(len(c)),
				uint64(checksum2007(0, d)), crc64(crcSeed1(0, len(c)), c, true))
		}
		name := utf16.Encode([]rune(s.name))
		n := 0
		if len(name) > 0 {
			n = 2*len(name) + 2
		}
		sm = le64s(sm, uint64(len(s.data)), uint64(s.pageSize), s.crypt, 0, uint64(n), 0, s.encoding, uint64(len(list)/56))
		for _, u := range name {
			sm = append(sm, byte(u), byte(u>>8))
		}
		sm = append(append(sm, make([]byte, min(n, 2))...), list...)
	}

	smID := len(pages) + 2
	smSize := sysPageSize(len(sm))
	pmSize := sysPageSize(16 * (len(pages) + 2))
	pm := le64s(nil, uint64(pmSize), 1)
	for i, p := range pages {
		pm = le64s(pm, uint64(len(p.data)), uint64(i+2))
	}
	pm = le64s(pm, uint64(smSize), uint64(smID))

	h := make([]byte, header2007Size)
	put := func(at int, v uint64) { binary.LittleEndian.PutUint64(h[at:], v) }
	pmPage, comp, factor, crcComp, crcData := sysPage2007(pm, pmSize)
	put(0x00, 0x70)
	put(0x10, crcComp)
	put(0x18, factor)
	put(0x40, 1)
	put(0x50, comp)
	put(0x58, uint64(len(pm)))
	put(0x60, uint64(len(pages)+2))
	put(0x68, uint64(smID))
	put(0x80, crcData)
	smPage, comp, factor, crcComp, crcData := sysPage2007(sm, smSize)
	put(0xA0, uint64(len(secs)))
	put(0xA8, crcData)
	put(0xB0, comp)
	put(0xC0, uint64(smID))
	put(0xC8, uint64(len(sm)))
	put(0xD0, crcComp)
	put(0xD8, factor)
	put(0xE8, 0x60100)

	out := append([]byte("AC1021"), make([]byte, header2007At-6+header2007Page)...)
	out = append(out, pmPage...)
	for _, p := range pages {
		out = append(out, p.data...)
	}
	out = append(out, smPage...)
	put(0x08, uint64(len(out)))
	put(0x108, crc64(crcSeed2(0, len(h)), h, false))
	return putHeader2007(out, h)
}

// putHeader2007 stores the file header data h in the file header page of
// out (§5.2.1.5 p. 47), without the two CRCs and the check data that the
// reader does not use.
func putHeader2007(out, h []byte) []byte {
	c := lz7Compress(h)
	block := make([]byte, 0x20, 0x20+len(c)+8)
	binary.LittleEndian.PutUint32(block[0x18:], uint32(len(c)))
	if len(c) >= len(h) {
		c = h
		binary.LittleEndian.PutUint32(block[0x18:], uint32(int32(-len(h))))
	}
	block = append(block, c...)
	block = append(block, make([]byte, -len(block)&7)...)
	copy(out[header2007At:], interleave(bytes.Repeat(block, 3*rsSystemK/len(block)), 3, rsSystemK))
	return out
}

// header2007 returns the file header data of a file that build2007 made.
func header2007(t *testing.T, b []byte) []byte {
	t.Helper()
	h, err := (&reader2007{b: b}).fileHeader()
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Clone(h)
}

// sections2007 are the sections of the test file: compressed in several
// pages with one of zeros, stored, of noise, encrypted, and empty.
func sections2007() []sec2007 {
	r := rand.New(rand.NewSource(21))
	noise := make([]byte, 3000)
	r.Read(noise)
	objects := bytes.Repeat([]byte("object data, "), 3000)
	copy(objects[0x800:0x1000], make([]byte, 0x800)) // the second page
	return []sec2007{
		{name: secSummaryInfo, data: []byte("summary information"), pageSize: 0x80, encoding: 1},
		{name: secPreview, data: noise, pageSize: 0x400, encoding: 1},
		{name: secObjects, data: objects, pageSize: 0x800, encoding: 4},
		{name: secHandles, data: noise[:700], pageSize: 0xf800, encoding: 4},
		{name: secHeader, data: bytes.Repeat([]byte{1, 2, 3, 4, 5}, 400), pageSize: 0x800, encoding: 4},
		{name: "AcDb:Security", data: []byte("secret"), pageSize: 0xf800, encoding: 1, crypt: 1},
		{name: secTemplate, data: make([]byte, 0x900), pageSize: 0x400, encoding: 4},
		{name: "", pageSize: 0xf800, encoding: 4},
	}
}

func TestContainer2007RoundTrip(t *testing.T) {
	secs := sections2007()
	b := build2007(secs)
	c, err := open2007(b, DefaultMaxFileSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.order) != len(secs) {
		t.Fatalf("%d sections: %q", len(c.order), c.order)
	}
	for i, s := range secs {
		if c.order[i] != s.name {
			t.Errorf("section %d is %q, want %q", i, c.order[i], s.name)
		}
		got, err := c.section(s.name)
		if s.crypt == 1 {
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("encrypted section: %v", err)
			}
			continue
		}
		if err != nil || !bytes.Equal(got, s.data) {
			t.Errorf("section %q: %v, %d bytes, want %d", s.name, err, len(got), len(s.data))
		}
	}
	if _, err := c.section(secObjects); !errors.Is(err, ErrFormat) { // its pages are used up
		t.Errorf("a section read twice: %v", err)
	}
	if _, err := c.section("AcDb:Nothing"); !errors.Is(err, ErrFormat) {
		t.Errorf("a section that is not there: %v", err)
	}
}

// TestContainer2007Limit checks the limit on the decompressed size.
func TestContainer2007Limit(t *testing.T) {
	b := build2007([]sec2007{{name: secObjects, data: make([]byte, 3<<20), pageSize: 0xf800, encoding: 4}})
	if len(b) > 1<<16 {
		t.Fatalf("the file has %d bytes", len(b))
	}
	c, err := open2007(b, DefaultMaxFileSize)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.section(secObjects); err != nil || len(got) != 3<<20 {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	c, err = open2007(b, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.section(secObjects); !errors.Is(err, ErrTooLarge) {
		t.Errorf("with a limit of 1 MiB: %v", err)
	}
}

// TestContainer2007Corrupt changes bytes of a file: every change of the
// data is found, and nothing panics.
func TestContainer2007Corrupt(t *testing.T) {
	t.Parallel()
	secs := sections2007()
	good := build2007(secs)
	readAll := func(b []byte) error {
		c, err := open2007(b, DefaultMaxFileSize)
		if err != nil {
			return err
		}
		for _, name := range c.order {
			if _, err := c.section(name); err != nil && !errors.Is(err, ErrUnsupported) {
				return err
			}
		}
		return nil
	}
	if err := readAll(good); err != nil {
		t.Fatal(err)
	}
	// The first bytes of the page map, of the first data page and of the
	// section map hold data, not parity or filling.
	c, _ := open2007(good, DefaultMaxFileSize)
	h := header2007(t, good)
	sm := c.pages[int64(le64(h[0xC0:]))][0]
	for _, at := range []int{pages2007At, c.pages[2][0], c.pages[2][0] + 5, c.pages[4][0] + 1, sm} {
		b := bytes.Clone(good)
		b[at] ^= 0x10
		if err := readAll(b); !errors.Is(err, ErrFormat) {
			t.Errorf("byte %#x changed: %v", at, err)
		}
	}
	step, cuts := 7, 300
	if testing.Short() {
		step, cuts = 67, 30
	}
	for at := 0; at < len(good); at += step {
		b := bytes.Clone(good)
		b[at] ^= 0xFF
		_ = readAll(b)
	}
	for n := 0; n <= sm; n += 1 + len(good)/cuts { // what follows the data of the last page is filling
		if err := readAll(good[:n]); err == nil {
			t.Errorf("cut to %d bytes: no error", n)
		}
	}
	b := bytes.Clone(good)
	b[0x18] = 1
	if err := readAll(b); !errors.Is(err, ErrUnsupported) {
		t.Errorf("security flags: %v", err)
	}

	// Fields of the file header, with its CRC made right again.
	for _, c := range []struct {
		at int
		v  uint64
	}{
		{0x18, 0}, {0x18, 1 << 62}, {0x18, 1 << 31}, {0x38, 1 << 63}, {0x38, 0x21}, {0x38, uint64(len(good))},
		{0x50, 0}, {0x50, 1 << 40}, {0x58, 1 << 62}, {0x58, 1}, {0xC0, 0}, {0xC0, 1 << 63}, {0xC0, 2},
		{0xB0, 1 << 33}, {0xC8, 1 << 63}, {0xD8, 1 << 63}, {0xD8, 0}, {0xF0, 1},
	} {
		h := header2007(t, good)
		binary.LittleEndian.PutUint64(h[c.at:], c.v)
		binary.LittleEndian.PutUint64(h[0x108:], 0)
		binary.LittleEndian.PutUint64(h[0x108:], crc64(crcSeed2(0, len(h)), h, false))
		if err := readAll(putHeader2007(bytes.Clone(good), h)); err == nil {
			t.Errorf("file header %#x = %#x: no error", c.at, c.v)
		}
	}
	h = header2007(t, good)
	h[0x70] ^= 1 // without the CRC
	if err := readAll(putHeader2007(bytes.Clone(good), h)); !errors.Is(err, ErrFormat) {
		t.Errorf("file header CRC: %v", err)
	}
}

// FuzzOpen2007 makes a file of the page map pm, the section map sm and data
// for the pages, with the header, the sizes and all CRCs right, so that what
// it changes reaches the code behind them. A last change goes to a field
// of the file header data. The inputs are small: with a whole file of 15 KB
// Go's fuzzer spent its time on making that smaller.
func FuzzOpen2007(f *testing.F) {

	noise := bytes.Repeat([]byte("noise"), 13)
	text := lz7Compress(bytes.Repeat([]byte("text"), 30))
	entry := func(p []byte, at, id, full, comp int) []byte {
		return le64s(p, uint64(at), 0, uint64(id), uint64(full), uint64(comp), 0, 0)
	}
	head := func(p []byte, size int, enc uint64, name string, count int) []byte {
		p = le64s(p, uint64(size), 0x400, 0, 0, uint64(2*len(name)), 0, enc, uint64(count))
		for _, c := range name {
			p = append(p, byte(c), 0)
		}
		return p
	}
	pm := le64s(nil, 0x400, 1, 0x400, 2, 0x100, 3, 0x20, ^uint64(3), 0x100, 5)
	sm := entry(head(nil, 65, 1, "A", 1), 0, 3, 65, 65)
	sm = entry(head(sm, 0x90, 4, "B", 1), 8, 5, 120, len(text))
	data := make([]byte, 0x220)
	copy(data, noise)
	copy(data[0x120:], interleave(text, 1, rsDataK))
	f.Add(pm, sm, data, uint8(0), uint64(0))
	f.Add(pm, sm[:len(sm)-56], data[:65], uint8(0x18/8), uint64(1)<<40)
	f.Fuzz(func(t *testing.T, pm, sm, data []byte, field uint8, change uint64) {
		if len(pm) == 0 || len(sm) == 0 || sysPageSize(len(pm)) > 0x400 || sysPageSize(len(sm)) > 0x400 {
			return
		}
		h := make([]byte, header2007Size)
		put := func(at int, v uint64) { binary.LittleEndian.PutUint64(h[at:], v) }
		b := append([]byte("AC1021"), make([]byte, pages2007At-6)...)
		p, comp, factor, crcComp, crcData := sysPage2007(pm, 0x400)
		b = append(b, p...)
		put(0x10, crcComp)
		put(0x18, factor)
		put(0x50, comp)
		put(0x58, uint64(len(pm)))
		put(0x80, crcData)
		p, comp, factor, crcComp, crcData = sysPage2007(sm, 0x400)
		b = append(append(b, p...), data...)
		put(0xA8, crcData)
		put(0xB0, comp)
		put(0xC0, 2)
		put(0xC8, uint64(len(sm)))
		put(0xD0, crcComp)
		put(0xD8, factor)
		at := int(field) % (0x108 / 8) * 8
		put(at, le64(h[at:])^change)
		put(0x108, crc64(crcSeed2(0, len(h)), h, false))
		b = putHeader2007(b, h)

		const max = 1 << 20
		check := func(err error) {
			if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
		}
		c, err := open2007(b, max)
		if check(err); err != nil {
			return
		}
		total := 0
		for _, name := range c.order {
			c.fixCRCs(c.secs[name])
			d, err := c.section(name)
			check(err)
			if total += len(d); err == nil && uint64(len(d)) != c.secs[name].size {
				t.Fatalf("section %q has %d bytes, not %d", name, len(d), c.secs[name].size)
			}
		}
		if total > max {
			t.Fatalf("%d bytes from a limit of %d", total, max)
		}
	})
}

// fixCRCs sets the CRC and the checksum of each page of s that has the data
// its entry says.
func (c *reader2007) fixCRCs(s *section2007) {
	s.list = bytes.Clone(s.list)
	for l := s.list; len(l) > 0; l = l[56:] {
		p := c.pages[int64(le64(l[0x10:]))]
		full, comp, data := le64(l[0x18:]), le64(l[0x20:]), c.b[p[0]:p[0]+p[1]]
		if comp > uint64(len(data)) || full > 1<<16 {
			continue
		}
		if s.encoding == 4 {
			data = deinterleave(data, len(data)/rsCodeword, rsDataK)
			if comp > uint64(len(data)) {
				continue
			}
		}
		data = data[:comp]
		binary.LittleEndian.PutUint64(l[0x30:], crc64(crcSeed1(c.seed, len(data)), data, true))
		if comp < full {
			data, _ = lz7Decompress(nil, data, int(full))
		}
		binary.LittleEndian.PutUint64(l[0x28:], uint64(checksum2007(c.seed, data)))
	}
}

func FuzzLZ7(f *testing.F) {
	for _, in := range lz7Inputs()[:12] {
		f.Add(lz7Compress(in))
	}
	f.Fuzz(func(t *testing.T, c []byte) {
		if out, _ := lz7Decompress(nil, c, 1<<16); len(out) > 1<<16 {
			t.Fatalf("%d bytes", len(out))
		}
	})
}

func FuzzLZ7RoundTrip(f *testing.F) {
	for _, in := range lz7Inputs()[:12] {
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > 1<<16 {
			return
		}
		out, err := lz7Decompress(nil, lz7Compress(in), len(in))
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("round trip: %v", err)
		}
	})
}
