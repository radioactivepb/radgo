package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// change2007 says what a changed R2007 file differs in from the one that
// build2007 makes.
type change2007 struct {
	header, pageMap, sectionMap func([]byte)
	page                        func(n int, stored []byte) // the data of a page before its CRC is taken
}

// rebuild2007 takes the container b, made by build2007, apart, applies ch,
// and puts it together with every CRC made right again, so that the change
// reaches the code behind the CRCs.
func rebuild2007(t testing.TB, b []byte, ch change2007) []byte {
	t.Helper()
	b = bytes.Clone(b)
	c, err := open2007(b, DefaultMaxFileSize)
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.fileHeader()
	if err != nil {
		t.Fatal(err)
	}
	h = bytes.Clone(h)
	get := func(at int) uint64 { return le64(h[at:]) }
	put := func(at int, v uint64) { binary.LittleEndian.PutUint64(h[at:], v) }
	end := int64(len(b))
	pmAt := int64(get(0x38)) + pages2007At
	pm, err := c.systemPage("page map", pmAt, end, h[0x50:], get(0x58), get(0x18), get(0x20), get(0x10), get(0x80))
	if err != nil {
		t.Fatal(err)
	}
	p := c.pages[int64(get(0xC0))]
	sm, err := c.systemPage("section map", int64(p[0]), int64(p[0]+p[1]), h[0xB0:], get(0xC8), get(0xD8), get(0xE0), get(0xD0), get(0xA8))
	if err != nil {
		t.Fatal(err)
	}
	pm, sm = bytes.Clone(pm), bytes.Clone(sm)
	if ch.page != nil { // in place: a page keeps its size
		for m := sm; len(m) > 0; {
			enc, name, n := le64(m[0x30:]), le64(m[0x20:]), le64(m[0x38:])
			m = m[0x40+name:]
			for i := range n {
				e := m[56*i:]
				pg := c.pages[int64(le64(e[0x10:]))]
				comp := int(le64(e[0x20:]))
				if enc != 4 {
					d := b[pg[0] : pg[0]+comp]
					ch.page(int(i), d)
					fixPage2007(e, d)
					continue
				}
				blocks := ((comp+7)&^7 + rsDataK - 1) / rsDataK
				all := deinterleave(b[pg[0]:pg[0]+pg[1]], blocks, rsDataK)
				ch.page(int(i), all[:comp])
				fixPage2007(e, all[:comp])
				copy(b[pg[0]:], interleave(all, blocks, rsDataK))
			}
			m = m[56*n:]
		}
	}
	if ch.pageMap != nil {
		ch.pageMap(pm)
	}
	if ch.sectionMap != nil {
		ch.sectionMap(sm)
	}
	// The maps are stored as they are, at the end, on pages of their own.
	store := func(d []byte) (at int, blocks int) {
		b = append(b, make([]byte, -(len(b)-pages2007At)&(pageAlign-1))...)
		at = len(b)
		padded := append(bytes.Clone(d), make([]byte, -len(d)&7)...)
		blocks = (len(padded) + rsSystemK - 1) / rsSystemK
		b = append(b, interleave(padded, blocks, rsSystemK)...)
		return
	}
	// The section map goes where the page map says, so it is found by a
	// new entry of the page map: a gap to the end, then the page.
	total := int64(0)
	for q := pm; len(q) >= 16; q = q[16:] {
		total += int64(le64(q))
	}
	smAt, smBlocks := store(sm)
	gap := int64(smAt) - pages2007At - total
	pm = le64s(pm, uint64(gap), ^uint64(0), uint64(smBlocks*rsCodeword), 1<<20)
	pmNew, _ := store(pm)
	crc := func(d []byte) uint64 { return crc64(crcSeed1(uint64(crcDecode(0)), len(d)), d, true) }
	put(0x38, uint64(pmNew-pages2007At))
	put(0x50, uint64(len(pm)))
	put(0x58, uint64(len(pm)))
	put(0x18, 1)
	put(0x20, 0)
	put(0x10, crc(pm))
	put(0x80, crc(pm))
	put(0xC0, 1<<20)
	put(0xB0, uint64(len(sm)))
	put(0xC8, uint64(len(sm)))
	put(0xD8, 1)
	put(0xE0, 0)
	put(0xD0, crc(sm))
	put(0xA8, crc(sm))
	if ch.header != nil {
		ch.header(h[:0x108])
	}
	put(0x108, 0)
	put(0x108, crc64(crcSeed2(0, len(h)), h, false))
	return putHeader2007(b, h)
}

// fixPage2007 makes the CRC and the checksum of the page entry e right for
// the stored data d, if it decompresses.
func fixPage2007(e, d []byte) {
	binary.LittleEndian.PutUint64(e[0x30:], crc64(crcSeed1(0, len(d)), d, true))
	full := le64(e[0x18:])
	if uint64(len(d)) < full && full < 1<<24 {
		out, err := lz7Decompress(nil, d, int(full))
		if err != nil {
			return
		}
		d = out
	}
	binary.LittleEndian.PutUint64(e[0x28:], uint64(checksum2007(0, d)))
}

// FuzzRead2007Container changes the inside of an R2007 container, behind right
// CRCs. FuzzOpen2007 changes whole files, of which almost none get past the
// CRC of the file header.
func FuzzRead2007Container(f *testing.F) {
	good := build2007(sections2007()[:5])
	if _, err := open2007(rebuild2007(f, good, change2007{}), 1<<22); err != nil {
		f.Fatal(err)
	}
	for part := range uint8(4) {
		f.Add(part, uint32(0), []byte{1})
		f.Add(part, uint32(0x40), []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x7F})
	}
	f.Fuzz(func(t *testing.T, part uint8, at uint32, x []byte) {
		poke := func(b []byte) {
			for i, c := range x {
				if len(b) > 0 {
					b[(int64(at)+int64(i))%int64(len(b))] ^= c
				}
			}
		}
		var ch change2007
		switch part % 4 {
		case 0:
			ch.header = poke
		case 1:
			ch.pageMap = poke
		case 2:
			ch.sectionMap = poke
		case 3:
			ch.page = func(n int, d []byte) {
				if n == int(part/4) {
					poke(d)
				}
			}
		}
		b := rebuild2007(t, good, ch)
		const max = 4 << 20
		c, err := open2007(b, max)
		total := 0
		if err == nil {
			for _, name := range c.order {
				d, err2 := c.section(name)
				total += len(d)
				if err2 != nil {
					err = err2
				}
			}
		}
		if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("unexpected error %v", err)
		}
		if total > max {
			t.Fatalf("%d bytes from a limit of %d", total, max)
		}
	})
}
