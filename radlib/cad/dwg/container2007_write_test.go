package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// gfPow returns, for the field of 256 elements with this polynomial, the
// first 255 powers of x, multiplied out bit by bit: no tables of the writer.
func gfPow(poly int) (p [255]int) {
	v := 1
	for i := range p {
		p[i] = v
		if v <<= 1; v > 255 {
			v ^= poly
		}
	}
	return p
}

// syndromes says whether every one of the interleaved code words in stored is
// a multiple of the generator with the roots x^1 to x^n: the polynomial with
// byte i as the coefficient of x^i is zero at each of them.
func syndromes(stored []byte, blocks, n, poly int) error {
	pow := gfPow(poly)
	var log [256]int
	for i, v := range pow {
		log[v] = i
	}
	for j := range blocks {
		for r := 1; r <= n; r++ {
			sum := 0
			for i := range 255 {
				if v := stored[i*blocks+j]; v != 0 {
					sum ^= pow[(log[v]+i*r)%255]
				}
			}
			if sum != 0 {
				return fmt.Errorf("code word %d is not zero at root %d", j, r)
			}
		}
	}
	return nil
}

// checkPages2007 checks what Read does not look at in an R2007 file: the
// Reed-Solomon code of every page, what fills up its last block and the rest
// of the page, the check data and the CRCs of the file header page, and the
// second file header. It holds for the files of AutoCAD too (samples test),
// but for the few bytes after the code words of a page map and of some other
// pages: there AutoCAD has other bytes, which nothing covers. own says that Write made the file.
func checkPages2007(b []byte, own bool) error {
	c, err := open2007(b, math.MaxInt64)
	if err != nil {
		return err
	}
	h, err := c.fileHeader()
	if err != nil {
		return err
	}
	random := newCRCRandom(le64(h[0x100:]))
	filled := func(p []byte) bool { return bytes.Equal(p, random.pad(nil, len(p))) }

	// The file header page (§5.2.1 pp. 44-48).
	page := b[0x80:0x480]
	if err := syndromes(page, 3, 16, 0x169); err != nil {
		return fmt.Errorf("file header page: %w", err)
	}
	data := deinterleave(page, 3, 239)
	seq := data[8:16]
	encoded := binary.LittleEndian.AppendUint64(bytes.Clone(seq), rotate(le64(seq), le64(seq)))
	if got := crc64(crcSeed1(0, 16), encoded, false); got != le64(data) {
		return fmt.Errorf("CRC of the check sequence %#x, want %#x", le64(data), got)
	}
	if n := int(int32(le32(data[0x18:]))); n > 0 {
		// Each copy of the block is filled up to a multiple of 8, the rest too.
		at := 0x20 + n
		end := (at + 7) / 8 * 8
		if own && (!filled(data[at:end]) || !filled(data[len(data)/end*end:])) {
			return errors.New("the file header page is not filled up with the random bytes")
		}
		if got := crc64(crcSeed2(0, n), data[0x20:0x20+n], false); got != le64(data[0x10:]) {
			return fmt.Errorf("CRC of the compressed file header %#x, want %#x", le64(data[0x10:]), got)
		}
	}
	check := page[0x3D8:]
	if want := checkData(le64(check[0x10:]), le64(check[0x18:]), le64(check[0x20:])); !bytes.Equal(check, want) {
		return fmt.Errorf("check data % x, want % x", check, want)
	}
	if at := len(b) - 0x400; int(le64(h[0x48:]))+0x480 != at || !bytes.Equal(b[at:], page) {
		return fmt.Errorf("second file header at %#x of %#x bytes", int(le64(h[0x48:]))+0x480, len(b))
	}

	// The random values (§5.11 p. 60) follow each other in the table, each the
	// high half first; the encoded ones have ten bits of their own.
	at := -1
	for i := 0; i+1 < len(random.table) && at < 0; i++ {
		if uint64(random.table[i])<<32|uint64(random.table[i+1]) == le64(check[0x10:]) {
			at = i
		}
	}
	if at < 0 && own { // in one large file of AutoCAD it is not: the table was used up
		return errors.New("the first random value is not in the table")
	}
	var hidden uint64
	for _, bit := range crcBits {
		hidden |= 1 << bit
	}
	for i, v := range []uint64{le64(h[0xE0:]), le64(h[0x20:]), le64(check[0x10:]), le64(check[0x18:]), le64(check[0x20:]), le64(h[0xF8:]), le64(seq)} {
		n := at + 2*(i-2)
		if at < 0 || n < 0 || n+1 >= len(random.table) {
			continue // it starts again
		}
		want := uint64(random.table[n])<<32 | uint64(random.table[n+1])
		mask := ^hidden
		if i == 2 || i == 3 || i == 6 {
			mask = ^uint64(0)
		}
		if v&mask != want&mask {
			return fmt.Errorf("random value %d is %#x, want %#x", i, v, want)
		}
	}

	// stored takes a page of n bytes in blocks of k apart.
	stored := func(id uint64, n, k, poly int) error {
		p, ok := c.pages[int64(id)]
		if !ok {
			return fmt.Errorf("no page %d", id)
		}
		s, blocks := b[p[0]:p[0]+p[1]], (n+k-1)/k
		if err := syndromes(s, blocks, 255-k, poly); err != nil {
			return fmt.Errorf("page %d: %w", id, err)
		}
		if d := deinterleave(s, blocks, k); !filled(d[n:]) || own && !filled(s[blocks*255:]) {
			return fmt.Errorf("page %d is not filled up with the random bytes", id)
		}
		return nil
	}
	for _, m := range [][3]int{{0x50, 0x18, 0x40}, {0x50, 0x18, 0x30}, {0xB0, 0xD8, 0xC0}, {0xB0, 0xD8, 0xB8}} {
		comp, times := int(le64(h[m[0]:])), int(le64(h[m[1]:]))
		if err := stored(le64(h[m[2]:]), (comp+7)/8*8*times, 239, 0x169); err != nil {
			return fmt.Errorf("system page: %w", err)
		}
	}
	for _, name := range c.order {
		s := c.secs[name]
		for l := s.list; len(l) > 0; l = l[56:] {
			id, n := le64(l[16:]), (int(le64(l[32:]))+7)/8*8
			if s.encoding == 4 {
				if err := stored(id, n, 251, 0x11D); err != nil {
					return fmt.Errorf("section %q: %w", name, err)
				}
				continue
			}
			// Encoding 1: the data, the parity bytes of each 251, random bytes.
			p, ok := c.pages[int64(id)]
			if !ok || p[1] < n+(n+250)/251*4 {
				return fmt.Errorf("section %q: page %d", name, id)
			}
			d, rest := b[p[0]:p[0]+n], b[p[0]+n:p[0]+p[1]]
			for ; len(d) > 0; rest = rest[4:] {
				m := min(len(d), 251)
				word := append(random.pad(bytes.Clone(d[:m]), 251), rest[:4]...)
				if err := syndromes(word, 1, 4, 0x11D); err != nil {
					return fmt.Errorf("section %q, page %d: %w", name, id, err)
				}
				d = d[m:]
			}
			if !filled(rest) {
				return fmt.Errorf("section %q: page %d is not filled up with the random bytes", name, id)
			}
		}
	}
	return nil
}

// checkContainer2007 is checkContainer for R2007 (chapter 5): the container of
// a file that Write made.
func checkContainer2007(b []byte, _ Version) (map[string][]byte, error) {
	if err := checkPages2007(b, true); err != nil {
		return nil, fmt.Errorf("container: %w", err)
	}
	c, err := open2007(b, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	// The section map (§5.2 pp. 39-44): the hash, the page size and the
	// encoding of each section.
	want := []struct {
		name           string
		hash, pageSize uint64
		encoding       uint64
	}{
		{"AcDb:Preview", 0x40aa0473, 0x400, 1},
		{"AcDb:SummaryInfo", 0x717a060f, 0x80, 1},
		{"AcDb:RevHistory", 0x60a205b3, 0x1000, 4},
		{"AcDb:AcDbObjects", 0x674c05a9, 0xf800, 4},
		{"AcDb:ObjFreeSpace", 0x77e2061f, 0xf800, 4},
		{"AcDb:Template", 0x4a1404ce, 0x400, 4},
		{"AcDb:Handles", 0x3f6e0450, 0xf800, 4},
		{"AcDb:Classes", 0x3f54045f, 0xf800, 4},
		{"AcDb:AuxHeader", 0x54f0050a, 0x800, 4},
		{"AcDb:Header", 0x32b803d9, 0x800, 4},
		{"", 0, 0xf800, 4},
	}
	if len(c.order) != len(want) {
		return nil, fmt.Errorf("container: sections %q", c.order)
	}
	pages := len(c.pages)
	at := func(name string) uint32 { return uint32(c.pages[int64(le64(c.secs[name].list[16:]))][0]) }
	previewAt, summaryAt := at("AcDb:Preview"), at("AcDb:SummaryInfo")
	secs, used := map[string][]byte{}, 4 // the maps, twice
	for i, w := range want {
		s := c.secs[c.order[i]]
		if c.order[i] != w.name || s.hash != w.hash || s.pageSize != w.pageSize || s.encoding != w.encoding || s.encryption != 0 {
			return nil, fmt.Errorf("container: section %d, %q: %+v", i, c.order[i], *s)
		}
		used += len(s.list) / 56
		for l := s.list; len(l) > 0; l = l[56:] {
			if size := le64(l[8:]); size != w.pageSize {
				return nil, fmt.Errorf("container: section %q: page size %#x", w.name, size)
			}
		}
		if secs[w.name], err = c.section(w.name); err != nil {
			return nil, err
		}
	}
	if used != pages {
		return nil, fmt.Errorf("container: %d pages, %d used", pages, used)
	}
	// The meta data (§5.2 pp. 36-37).
	vb := versionBytes[r2007]
	meta := append([]byte("AC1021"), 0, 0, 0, 0, 0, vb.file, 3)
	meta = append(meta, numbers(previewAt, vb.first, uint16(30), uint8(0), vb.second, uint32(0), uint32(0),
		summaryAt, uint32(0), uint32(0x80))...)
	if meta = append(meta, make([]byte, 0x80-len(meta))...); !bytes.Equal(b[:0x80], meta) {
		return nil, fmt.Errorf("container: meta data\n got % x\nwant % x", b[:0x80], meta)
	}

	// The numbers of the file header data (§5.2 pp. 37-39) that no other check
	// uses.
	h, err := c.fileHeader()
	if err != nil {
		return nil, err
	}
	for _, v := range [][2]int{{0x00, 0x70}, {0x08, len(b)}, {0x38, 0}, {0x30, pages}, {0x40, pages - 1}, {0x28, c.pages[int64(pages)][0] - 0x480},
		{0x60, pages}, {0x68, pages}, {0x70, 0x20}, {0x78, 0x40}, {0x88, 0xf800}, {0x90, 4}, {0x98, 1}, {0xA0, len(want)}, {0xE8, 0x60100}, {0xF0, 0}} {
		if got := le64(h[v[0]:]); got != uint64(v[1]) {
			return nil, fmt.Errorf("container: file header data at %#x: %#x, want %#x", v[0], got, v[1])
		}
	}
	// §5.3.1 p. 49: a system page holds its data as often as it can, twice at
	// least; the page map has room for one entry more.
	for _, m := range [][4]int{{0x50, 0x18, 0x40, 16 * (pages + 1)}, {0xB0, 0xD8, 0xC0, int(le64(h[0xC8:]))}} {
		size := c.pages[int64(le64(h[m[2]:]))][1]
		want := max(0x400, (((m[3]+7)/8*8*2+238)/239*255+0x1F)/0x20*0x20)
		once := (int(le64(h[m[0]:])) + 7) / 8 * 8
		if times := int(le64(h[m[1]:])); size != want || times != size/255*239/once {
			return nil, fmt.Errorf("container: system page of %#x bytes, want %#x, %d times %d", size, want, times, once)
		}
	}
	for _, at := range []int{0x20, 0xE0, 0xF8} {
		if got := crcDecode(le64(h[at:])); got != 0 {
			return nil, fmt.Errorf("container: CRC seed at %#x: %#x", at, got)
		}
	}
	return secs, nil
}

// TestReedSolomon checks the parity bytes against the roots of the generator,
// for blocks of every shape.
func TestReedSolomon(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	for _, c := range []struct {
		code    *rsCode
		k, poly int
	}{{rsSystem, 239, 0x169}, {rsData, 251, 0x11D}} {
		for _, n := range []int{1, 8, c.k - 1, c.k, c.k + 1, 7*c.k + 13} {
			data, fill := make([]byte, n), make([]byte, 256)
			r.Read(data)
			r.Read(fill)
			blocks := (n + c.k - 1) / c.k
			p := c.code.interleaved(data, fill)
			if err := syndromes(p, blocks, 255-c.k, c.poly); err != nil {
				t.Errorf("%d bytes in blocks of %d: %v", n, c.k, err)
			}
			if d := deinterleave(p, blocks, c.k); !bytes.Equal(d[:n], data) || !bytes.Equal(d[n:], fill[:len(d)-n]) {
				t.Errorf("%d bytes in blocks of %d come back otherwise", n, c.k)
			}
			p[len(p)/2] ^= 4
			if syndromes(p, blocks, 255-c.k, c.poly) == nil {
				t.Errorf("%d bytes in blocks of %d: a changed byte is not noticed", n, c.k)
			}
		}
	}
}

// TestCRCRandom hides every value of ten bits and takes it out again.
func TestCRCRandom(t *testing.T) {
	r := newCRCRandom(1)
	for v := uint32(0); v < 0x400; v++ {
		if got := crcDecode(r.encode(v)); got != v {
			t.Fatalf("%#x comes back as %#x", v, got)
		}
	}
	// §5.11 p. 58, by hand: the first number is the low half of the seed
	// times 0x343FD plus 0x269EC3, the second the same of the high half, 0.
	if want := numbers(uint32(0x343fd+0x269ec3), uint32(0x269ec3)); !bytes.Equal(r.fill[:8], want) {
		t.Errorf("the padding starts with % x", r.fill[:8])
	}
}

// A section of many pages, one of them of zeros, comes back; so does an empty one.
func TestWriteContainer2007(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	big := make([]byte, 5*0xf800+77)
	r.Read(big)
	copy(big[0xf800:], make([]byte, 0xf800))
	secs := []*section{{name: secPreview, data: big[:0x900]}, {name: secSummaryInfo, data: big[:0x7f]}, {name: secObjects, data: big},
		{name: secHandles, data: nil}, {name: secHeader, data: big[:0x800]}}
	b, err := (&builder{ver: r2007}).writeContainer2007(secs)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPages2007(b, true); err != nil {
		t.Fatal(err)
	}
	c, err := open2007(b, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.secs[secObjects].list) / 56; n != 5 {
		t.Errorf("%d pages of objects, want 5", n)
	}
	for _, s := range secs {
		if got, err := c.section(s.name); err != nil || !bytes.Equal(got, s.data) {
			t.Errorf("%s: %d bytes, %v", s.name, len(got), err)
		}
	}
}

// Files of up to thousands of pages: the page map outgrows its smallest size.
func TestWrite2007Large(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a file of 20 MB")
	}
	r := rand.New(rand.NewSource(5))
	big := make([]byte, 300*0xf800)
	r.Read(big)
	b, err := (&builder{ver: r2007}).writeContainer2007([]*section{{name: secPreview, data: []byte{1}}, {name: secSummaryInfo, data: []byte{1}}, {name: secObjects, data: big}})
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPages2007(b, true); err != nil {
		t.Fatal(err)
	}
}

// The same drawing gives the same bytes.
func TestWriteSameBytes(t *testing.T) {
	for _, v := range newerVersions {
		a, b := mustWriteAs(t, sheetDrawing(drawing.Inches), v), mustWriteAs(t, sheetDrawing(drawing.Inches), v)
		if !bytes.Equal(a, b) {
			t.Errorf("%s: two writes differ", v)
		}
	}
}
