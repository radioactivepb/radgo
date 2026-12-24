package dwg

// The strict test reader's checks of an R2004 file. They hold every value
// that the ODA spec gives as literals with the page, and those that AutoCAD
// 2004 writes where the spec has none or another ("observed", see
// PROVENANCE.md): none of the writer's constants, so that a change of one
// shows here.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"slices"
)

// numberSequence is the sequence of §4.1 p. 23, 0x100 bytes of it.
func numberSequence() []byte {
	p := make([]byte, 0x100)
	seed := int32(1)
	for i := range p {
		seed *= 0x343FD
		seed += 0x269EC3
		p[i] = byte(seed >> 0x10)
	}
	return p
}

// value is a 32-bit field at an offset.
type value struct {
	at   int
	want uint32
	what string
}

func checkValues(where string, p []byte, vs ...value) error {
	for _, v := range vs {
		if got := binary.LittleEndian.Uint32(p[v.at:]); got != v.want {
			return fmt.Errorf("%s: %s at %#x is %#x, want %#x", where, v.what, v.at, got, v.want)
		}
	}
	return nil
}

func zeros(p []byte) bool { return len(bytes.Trim(p, "\x00")) == 0 }

// fileSections is the order of the sections in the section map and what it
// says of each (§4.5 p. 29, and the chapter of each for "Encrypted").
var fileSections = []struct {
	name                            string
	pageSize, compressed, encrypted uint32
	stream                          int // its place in the file (§4.5 p. 30)
}{
	{"", 0x7400, 2, 0, 0},
	{"AcDb:FileDepList", 0x80, 1, 2, 3}, // §17 p. 95
	{"AcDb:Preview", 0x400, 1, 0, 2},
	{"AcDb:SummaryInfo", 0x80, 1, 0, 1},  // observed; §13 p. 88 has 0x100
	{"AcDb:RevHistory", 0x7400, 2, 0, 4}, // §18 p. 97
	{"AcDb:AcDbObjects", 0x7400, 2, 0, 5},
	{"AcDb:ObjFreeSpace", 0x7400, 2, 0, 6},
	{"AcDb:Template", 0x7400, 2, 0, 7},
	{"AcDb:Handles", 0x7400, 2, 0, 8},
	{"AcDb:Classes", 0x7400, 2, 0, 9},
	{"AcDb:AuxHeader", 0x7400, 2, 0, 10},
	{"AcDb:Header", 0x7400, 2, 0, 11},
}

// versionBytes are what a version has in the file header (observed): the
// maintenance version of the file, and the version and maintenance version of
// AutoCAD, in two places before R2018.
var versionBytes = map[Version]struct {
	file          byte
	first, second [2]byte
}{
	R2004: {0, [2]byte{25, 0}, [2]byte{}}, // AC1018 in §27 p. 259
	r2007: {1, [2]byte{27, 1}, [2]byte{27, 1}},
	r2010: {6, [2]byte{29, 6}, [2]byte{29, 6}},
	r2013: {8, [2]byte{31, 8}, [2]byte{31, 8}},
	r2018: {0, [2]byte{33, 0}, [2]byte{}},
}

// checkContainer checks every byte of the container (§4) of a file of
// version ver. It returns the data of the sections.
func checkContainer(b []byte, ver Version) (map[string][]byte, error) {
	bad := func(format string, a ...any) (map[string][]byte, error) {
		return nil, fmt.Errorf("container: "+format, a...)
	}
	seq := numberSequence()
	fileSections := fileSections
	if ver >= r2007 { // no file dependency list (observed)
		fileSections = slices.Delete(slices.Clone(fileSections), 1, 2)
		for i := range fileSections {
			if s := &fileSections[i]; s.stream > 3 {
				s.stream--
			}
		}
	}
	vb := versionBytes[ver]
	if len(b) < 0x100+0x6C {
		return bad("%d bytes", len(b))
	}

	// The file header, §4.1 pp. 22-23.
	for _, f := range []struct {
		at   int
		want []byte
		what string
	}{
		{0x00, []byte(ver), "version"},
		{0x06, make([]byte, 5), "zeros"},
		{0x0B, []byte{vb.file}, "maintenance version"},
		{0x0C, []byte{3}, "byte 0x00, 0x01 or 0x03"}, // observed
		{0x11, vb.first[:], "application version"},
		{0x13, []byte{30, 0}, "code page"}, // the page of the R14 dump, §9 p. 80
		{0x15, []byte{0, vb.second[0], vb.second[1]}, "application version again"},
		{0x18, make([]byte, 4), "security flags"},
		{0x1C, make([]byte, 4), "unknown long"},
		{0x24, make([]byte, 4), "VBA project address"},
		{0x28, []byte{0x80, 0, 0, 0}, "0x80"},
		{0x2C, make([]byte, 0x54), "zeros"},
		{0xEC, seq[0x100-0x14:], "end of the number sequence"}, // p. 24
	} {
		if got := b[f.at : f.at+len(f.want)]; !bytes.Equal(got, f.want) {
			return bad("%s at %#x: % x, want % x", f.what, f.at, got, f.want)
		}
	}

	// The file header data, §4.1 pp. 23-24.
	d := bytes.Clone(b[0x80:0xEC])
	for i := range d {
		d[i] ^= seq[i]
	}
	if string(d[:12]) != "AcFssFcAJMB\x00" {
		return bad("file ID %q", d[:12])
	}
	sum := binary.LittleEndian.Uint32(d[0x68:])
	if got := crc32.ChecksumIEEE(append(bytes.Clone(d[:0x68]), 0, 0, 0, 0)); got != sum {
		return bad("CRC %#x, want %#x", sum, got)
	}
	if !bytes.Equal(b[len(b)-0x6C:], b[0x80:0xEC]) {
		return bad("the copy of the file header data differs")
	}
	pagesEnd := len(b) - 0x6C
	// decompress reads a page that ends with 0x11 and two zeros (observed).
	decompress := func(p []byte, size int) ([]byte, error) {
		if !bytes.HasSuffix(p, []byte{0x11, 0, 0}) {
			return nil, fmt.Errorf("container: compressed data ends with % x", p[max(0, len(p)-3):])
		}
		data, err := lzDecompress(nil, p[:len(p)-2], size)
		if err == nil {
			if _, err := lzDecompress(nil, p[:len(p)-3], size); err == nil {
				return nil, fmt.Errorf("container: compressed data goes on after its end")
			}
		}
		return data, err
	}

	// The two system pages, §4.3 pp. 25-26. They return the data and the
	// bytes they use.
	system := func(at int, typ uint32) ([]byte, int, error) {
		if at < 0x100 || at%0x20 != 0 || at+0x28 > pagesEnd {
			return nil, 0, fmt.Errorf("container: system page at %#x", at)
		}
		size, comp := int(binary.LittleEndian.Uint32(b[at+4:])), int(binary.LittleEndian.Uint32(b[at+8:]))
		end := at + 0x14 + comp
		if comp < 0 || end+0x14 > pagesEnd {
			return nil, 0, fmt.Errorf("container: system page at %#x of %d bytes", at, comp)
		}
		where := fmt.Sprintf("system page at %#x", at)
		sum := pageChecksum(pageChecksum(0, append(bytes.Clone(b[at:at+0x10]), 0, 0, 0, 0)), b[at+0x14:end])
		if err := checkValues(where, b[at:], value{0, typ, "type"}, value{0x0C, 2, "compression"}, value{0x10, sum, "checksum"}); err != nil {
			return nil, 0, err
		}
		if err := checkValues(where+", second header", b[end:], value{0, typ, "type"}, value{4, 0, "size"}, value{8, 0, "compressed size"},
			value{0x0C, 2, "compression"}, value{0x10, 0, "checksum"}); err != nil {
			return nil, 0, err
		}
		data, err := decompress(b[at+0x14:end], size)
		if err == nil && len(data) != size {
			err = fmt.Errorf("container: %s has %d bytes, not %d", where, len(data), size)
		}
		return data, 0x14 + comp + 0x14, err
	}

	// The section page map, §4.4 pp. 26-27: data pages from 1 on, one number
	// left out, then the section map and the page map itself, which has the
	// size of the section map whatever it takes (observed).
	mapAt := int(binary.LittleEndian.Uint64(d[0x54:])) + 0x100
	pm, mapUsed, err := system(mapAt, 0x41630E3B)
	if err != nil {
		return nil, err
	}
	type page struct{ num, at, size int }
	var pages []page
	at := 0x100
	for i := 0; i+8 <= len(pm); i += 8 {
		p := page{int(binary.LittleEndian.Uint32(pm[i:])), at, int(binary.LittleEndian.Uint32(pm[i+4:]))}
		if p.size <= 0 || p.size%0x20 != 0 || at >= pagesEnd {
			return bad("page %d of %d bytes at %#x", p.num, p.size, at)
		}
		pages = append(pages, p)
		at += p.size
	}
	n := len(pages)
	if len(pm)%8 != 0 || n < 3 || mapAt+mapUsed != pagesEnd || pages[n-1].size != pages[n-2].size || pages[n-1].size < mapUsed {
		return bad("%d pages, the last at %#x of %d bytes, up to %#x, not %#x", n, mapAt, mapUsed, at, pagesEnd)
	}
	for i, p := range pages {
		want := i + 1
		if i >= n-2 {
			want++
		}
		if p.num != want {
			return bad("page %d in the list has number %d, want %d", i, p.num, want)
		}
	}
	last := uint32(n + 1)
	if pages[n-1].at != mapAt {
		return bad("the page map is at %#x, its entry says %#x", mapAt, pages[n-1].at)
	}
	fill := func(p page, used int) error { // §4.3 p. 26, §4.6 p. 31
		if f := b[p.at+used : p.at+p.size]; len(f) >= 0x20 || !bytes.Equal(f, seq[:len(f)]) {
			return fmt.Errorf("container: page %d is followed by % x", p.num, f)
		}
		return nil
	}
	if err := checkValues("file header data", d,
		value{0x0C, 0, "zero"}, value{0x10, 0x6C, "0x6c"}, value{0x14, 0x04, "0x04"},
		value{0x18, 0, "root gap"}, value{0x1C, 0, "left gap"}, value{0x20, 0, "right gap"},
		value{0x24, 1, "unknown long"},
		value{0x28, last, "last section page id"}, // observed, as is what it ends with
		value{0x2C, uint32(at - 0x100), "last section page end"}, value{0x30, 0, "last section page end, high"},
		value{0x34, uint32(pagesEnd), "second header"}, value{0x38, 0, "second header, high"},
		value{0x3C, 0, "gap amount"}, value{0x40, uint32(n), "section page amount"},
		value{0x44, 0x20, "0x20"}, value{0x48, 0x80, "0x80"}, value{0x4C, 0x40, "0x40"},
		value{0x50, last, "page map id"}, value{0x58, 0, "page map address, high"},
		value{0x5C, last - 1, "section map id"}, value{0x60, last, "page array size"},
		value{0x64, 0, "gap array size"}); err != nil {
		return nil, err
	}

	// The section map, §4.5 pp. 27-28.
	sm, smUsed, err := system(pages[n-2].at, 0x4163003B)
	if err != nil {
		return nil, err
	}
	if err := fill(pages[n-2], smUsed); err != nil {
		return nil, err
	}
	count := uint32(len(fileSections))
	if len(sm) < 20 {
		return bad("section map of %d bytes", len(sm))
	}
	if err := checkValues("section map", sm, value{0, count, "descriptions"}, value{4, 2, "0x02"}, value{8, 0x7400, "0x7400"},
		value{0x0C, 0, "0x00"}, value{0x10, count, "descriptions again"}); err != nil {
		return nil, err
	}
	sm = sm[20:]
	data, firstAt := map[string][]byte{}, map[string]int{}
	firstPage := make([]int, len(fileSections)+1) // by the place in the file
	pageCount := make([]int, len(fileSections)+1)
	for i, s := range fileSections {
		if len(sm) < 96 {
			return bad("section map ends before %q", s.name)
		}
		size := int(binary.LittleEndian.Uint32(sm))
		ps := int(s.pageSize)
		np := int(binary.LittleEndian.Uint32(sm[8:])) // fewer than size takes, if some hold zeros only (p. 27)
		id := uint32(0)
		if i > 0 {
			id = count - uint32(i)
		}
		where := fmt.Sprintf("section %q", s.name)
		if err := checkValues(where, sm, value{4, 0, "size, high"}, value{0x0C, s.pageSize, "page size"},
			value{0x10, 1, "unknown long"}, // observed
			value{0x14, s.compressed, "compressed"}, value{0x18, id, "id"}, value{0x1C, s.encrypted, "encrypted"}); err != nil {
			return nil, err
		}
		if name := append([]byte(s.name), make([]byte, 64-len(s.name))...); !bytes.Equal(sm[0x20:0x60], name) {
			return bad("%s: name %q", where, sm[0x20:0x60])
		}
		sm = sm[96:]
		if np < 0 || np > (size+ps-1)/ps || len(sm) < 16*np {
			return bad("%s: %d pages", where, np)
		}
		all := []byte{}
		for k := 0; k < np; k++ {
			num := int(binary.LittleEndian.Uint32(sm))
			if num < 1 || num > n-2 {
				return bad("%s: page %d", where, num)
			}
			if k == 0 {
				firstPage[s.stream], pageCount[s.stream] = num, np
			} else if num != firstPage[s.stream]+k {
				return bad("%s: page %d after %d", where, num, firstPage[s.stream]+k-1)
			}
			p := pages[num-1]
			start := int(binary.LittleEndian.Uint32(sm[8:]))
			if start < len(all) || start%ps != 0 || start >= size {
				return bad("%s: page %d starts at %#x", where, num, start)
			}
			all = append(all, make([]byte, start-len(all))...)
			if k == 0 {
				firstAt[s.name] = p.at
			}
			// The page header, §4.6 pp. 30-31.
			h := bytes.Clone(b[p.at : p.at+0x20])
			for j := 0; j < 0x20; j += 4 {
				binary.LittleEndian.PutUint32(h[j:], binary.LittleEndian.Uint32(h[j:])^0x4164536B^uint32(p.at))
			}
			stored := int(binary.LittleEndian.Uint32(h[8:]))
			if stored < 0 || 0x20+stored > p.size {
				return bad("%s, page %d: %d bytes in %d", where, num, stored, p.size)
			}
			payload := b[p.at+0x20 : p.at+0x20+stored]
			dataSum := pageChecksum(0, payload)
			headSum := pageChecksum(dataSum, append(append(bytes.Clone(h[:0x18]), 0, 0, 0, 0), h[0x1C:]...))
			page := fmt.Sprintf("%s, page %d", where, num)
			if err := checkValues(page, h, value{0, 0x4163043B, "type"}, value{4, id, "section number"}, value{0x0C, uint32(p.size), "page size"},
				value{0x10, uint32(start), "start"}, value{0x14, 0, "start, high"}, value{0x18, headSum, "header checksum"}, value{0x1C, dataSum, "data checksum"}); err != nil {
				return nil, err
			}
			if err := checkValues(page+" in the section map", sm, value{4, uint32(stored), "data size"}, value{12, 0, "start, high"}); err != nil {
				return nil, err
			}
			sm = sm[16:]
			if err := fill(p, 0x20+stored); err != nil {
				return nil, err
			}
			if s.compressed == 2 {
				if payload, err = decompress(payload, ps); err != nil {
					return nil, err
				}
			}
			if len(payload) != ps { // whole pages, §4.5 p. 28
				return bad("%s: %d bytes, not %d", page, len(payload), ps)
			}
			if s.compressed == 2 && zeros(payload) {
				return bad("%s: zeros only", page)
			}
			all = append(all, payload...)
		}
		all = append(all, make([]byte, max(0, size-len(all)))...)
		if !zeros(all[size:]) {
			return bad("%s is filled up with % x", where, all[size:])
		}
		data[s.name] = all[:size]
	}
	if len(sm) != 0 {
		return bad("%d bytes after the section map", len(sm))
	}
	next := 1
	for i := 1; i < len(fileSections); i++ { // §4.5 p. 30
		if pageCount[i] > 0 && firstPage[i] != next {
			return bad("section %d in the file starts at page %d, want %d", i, firstPage[i], next)
		}
		next += pageCount[i]
	}
	if next != n-1 {
		return bad("%d data pages, %d of sections", n-2, next-1)
	}
	if err := checkValues("file header", b, value{0x0D, uint32(firstAt["AcDb:Preview"] + 0x20), "preview address"},
		value{0x20, uint32(firstAt["AcDb:SummaryInfo"] + 0x20), "summary address"}); err != nil {
		return nil, err
	}
	return data, nil
}

// 2000-01-01, the date of every file, as a Julian day and milliseconds.
const testDay = 2451545

// numbers encodes integers little-endian, each in the size of its type.
func numbers(vs ...any) (p []byte) {
	for _, v := range vs {
		p, _ = binary.Append(p, binary.LittleEndian, v)
	}
	return p
}

// checkSections checks the sections of a file of R2004 or later that Read
// does not need. The objects are decoded already.
func (f *rdFile) checkSections(secs map[string][]byte) error {
	seed := f.seed()
	type rs = uint16
	type rl = uint32
	want := map[string][]byte{
		// §17 p. 95: no features, no files.
		"AcDb:FileDepList": make([]byte, 8),
		// §18.1 p. 97.
		"AcDb:RevHistory": make([]byte, 12),
		// §14.2 pp. 90-91: no images.
		"AcDb:Preview": mustHex("1F256D07D43628289D57CA3F9D44102B" + "01000000" + "00" + "E0DA92F82BC9D7D762A835C062BBEFD4"),
		// §13 pp. 88-89: eight strings, each a length that counts the zero
		// (observed) and the zero; the editing time, two dates, no properties and
		// two unknown longs.
		"AcDb:SummaryInfo": append(bytes.Repeat([]byte{1, 0, 0}, 8), numbers(rl(0), rl(0), rl(testDay), rl(0), rl(testDay), rl(0), rs(0), rl(0), rl(0))...),
		// §21.1 p. 241; the offset of the objects is 0 (observed).
		"AcDb:ObjFreeSpace": numbers(rl(0), rl(len(f.omap)), rl(testDay), rl(0), rl(0), uint8(4),
			rl(0x32), rl(0), rl(0x64), rl(0), rl(0x200), rl(0), rl(0xFFFFFFFF), rl(0)),
		// §27 pp. 259-260, of a file saved once; 0x206 and 0x23F0 are observed.
		"AcDb:AuxHeader": numbers(uint8(0xFF), uint8(0x77), uint8(1), rs(25), rs(0), rl(1), rl(0xFFFFFFFF), rs(1), rs(0), rl(0),
			rs(25), rs(0), rs(25), rs(0), rs(0x206), rs(0x23F0), rs(0x206), rs(0x23F0), rs(0), rs(1), rl(0), rl(0), rl(0), rl(0), rl(0),
			rl(testDay), rl(0), rl(testDay), rl(0), rl(seed), rl(0), rs(0), rs(1), rl(0), rl(0), rl(0), rl(1), rl(0), rl(0), rl(0), rl(0)),
	}
	if f.ver >= r2007 { // all observed
		delete(want, "AcDb:FileDepList")
		want["AcDb:RevHistory"] = numbers(rl(0), rl(0), rl(1), rl(0))
		// The strings are UTF-16.
		want["AcDb:SummaryInfo"] = append(bytes.Repeat([]byte{1, 0, 0, 0}, 8), numbers(rl(0), rl(0), rl(testDay), rl(0), rl(testDay), rl(0), rs(0), rl(0), rl(0))...)
		if f.ver >= r2010 { // wider numbers, no offset
			type rll = uint64
			want["AcDb:ObjFreeSpace"] = numbers(rll(0), rll(len(f.omap)), rl(testDay), rl(0), uint8(4),
				rll(0x32), rll(0), rll(0x64), rll(0), rll(0x200), rll(0), rll(0xFFFFFFFF), rll(0))
		}
		app := numbers(rs(versionBytes[f.ver].first[0]), rs(versionBytes[f.ver].first[1]))
		if f.ver == r2018 {
			app = append(app, 0, 0) // the maintenance version is a long
		}
		win := numbers(rs(0x206), rs(0x23F0), rs(0x206), rs(0x23F0))
		if f.ver == r2018 {
			win = make([]byte, 8)
		}
		want["AcDb:AuxHeader"] = slices.Concat(numbers(uint8(0xFF), uint8(0x77), uint8(1)), app, numbers(rl(1), rl(0xFFFFFFFF), rs(1), rs(0), rl(0)),
			app, app, win, numbers(rs(0), rs(1), rl(0), rl(0), rl(0), rl(0), rl(0),
				rl(testDay), rl(0), rl(testDay), rl(0), rl(seed), rl(0), rs(0), rs(1), rl(0), rl(0), rl(0), rl(1), rl(0), rl(0), rl(0), rl(0)))
	}
	for name, want := range want {
		if got := secs[name]; !bytes.Equal(got, want) {
			return fmt.Errorf("%s:\n got % x\nwant % x", name, got, want)
		}
	}
	// §20 p. 100: one long, then the objects.
	if o := secs["AcDb:AcDbObjects"]; !bytes.Equal(o, f.b) || !bytes.Equal(o[:4], []byte{0xCA, 0x0D, 0, 0}) {
		return fmt.Errorf("objects start with % x", o[:4])
	}
	if c := secs["AcDb:Classes"]; !zeros(c[len(c)-8:]) { // §10.1 p. 84
		return fmt.Errorf("after the classes: % x", c[len(c)-8:])
	}
	if want := len(want) + 6; len(secs) != want {
		return fmt.Errorf("%d sections, want %d", len(secs), want)
	}
	return nil
}

// seed is HANDSEED: one more than the highest handle.
func (f *rdFile) seed() (seed uint32) {
	for h := range f.objs {
		seed = max(seed, uint32(h)+1)
	}
	return seed
}

// checkVars checks what Write fixes in the header and the classes.
func (f *rdFile) checkVars(secs map[string][]byte) error {
	count := map[string]int32{}
	for _, o := range f.objs {
		count[map[int]string{500: "ACDBDICTIONARYWDFLT", 0x50: "ACDBPLACEHOLDER", 0x52: "LAYOUT", 503: "MATERIAL", 504: "VISUALSTYLE"}[o.typ]]++
	}
	// data takes the sentinels, size and CRC off.
	data := func(name string, after int) []byte {
		s, start := secs[name], 20
		if f.ver >= r2010 { // the size is two longs
			start = 24
		}
		return s[start : len(s)-18-after]
	}

	// §10.2 pp. 84-85. The names, versions and flags are AutoCAD's
	// (PROVENANCE.md).
	classes := []struct {
		app, name, dxf string
		flags          int16
		version, maint int32
	}{
		{"ObjectDBX Classes", "AcDbDictionaryWithDefault", "ACDBDICTIONARYWDFLT", 0, 22, 42},
		{"ObjectDBX Classes", "AcDbPlaceHolder", "ACDBPLACEHOLDER", 0, 22, 42},
		{"ObjectDBX Classes", "AcDbLayout", "LAYOUT", 0, 22, 42},
		{"ObjectDBX Classes", "AcDbMaterial", "MATERIAL", 0x481, 23, 14},
		{"ObjectDBX Classes", "AcDbVisualStyle", "VISUALSTYLE", 0xFFF, 26, 0},
	}
	if f.ver < r2007 {
		classes = classes[:3]
	}
	fields := []field{fBS(int16(499 + len(classes))), fRC(0), fRC(0), fB(true)}
	for i, c := range classes {
		fields = append(fields, fBS(int16(500+i)), fBS(c.flags), fTV(c.app), fTV(c.name), fTV(c.dxf), fB(false), fBS(0x1F3), fBL(count[c.dxf]))
		if f.ver >= r2007 {
			fields = append(fields, fBL(c.version), fBL(c.maint))
		} else {
			fields = append(fields, fBS(int16(c.version)), fBS(int16(c.maint)))
		}
		fields = append(fields, fBL(0), fBL(0))
	}
	c, h := data("AcDb:Classes", 8), data("AcDb:Header", 0)
	if f.ver < r2007 {
		if err := f.checkFields("classes", c, fields); err != nil {
			return err
		}
		return f.checkFields("header", h, headerFields(uint64(f.seed()), f.ver))
	}
	r, hs, err := f.wideSection(c)
	if err != nil {
		return err
	}
	if err := f.checkStreams("classes", r, hs, fields); err != nil {
		return err
	}
	if r, hs, err = f.wideSection(h); err != nil {
		return err
	}
	return f.checkStreams("header", r, hs, headerFields(uint64(f.seed()), f.ver))
}

// field reads a field from r, or a handle from hs, and checks it.
type field func(f *rdFile, r, hs *bitReader) error

func fieldOf[T comparable](code string, read func(r *bitReader) T) func(want T) field {
	return func(want T) field {
		return func(_ *rdFile, r, _ *bitReader) error {
			if got := read(r); got != want && r.err == nil {
				return fmt.Errorf("%s %v, want %v", code, got, want)
			}
			return nil
		}
	}
}

var (
	fB  = fieldOf("B", (*bitReader).bit)
	fRC = fieldOf("RC", (*bitReader).rc)
	fBS = fieldOf("BS", (*bitReader).bs)
	fBL = fieldOf("BL", (*bitReader).bl)
	fBD = fieldOf("BD", (*bitReader).bd)
	fTV = fieldOf("TV", (*bitReader).text)
	f3D = fieldOf("3BD", (*bitReader).bd3r)
	// fCMC wants a CMC with this value and no names (§2.11 p. 13).
	fCMC = fieldOf("CMC", func(r *bitReader) [3]int64 { return [3]int64{int64(r.bs()), int64(uint32(r.bl())), int64(r.rc())} })
	// fAny reads one that depends on the drawing.
	fAny = func(read func(r *bitReader)) field {
		return func(_ *rdFile, r, _ *bitReader) error { read(r); return nil }
	}
)

// colorField wants a CMC that is BS 0, BL v and RC 0.
func colorField(v uint32) field { return fCMC([3]int64{0, int64(v), 0}) }

// fH wants a handle with this code of an object of this type, or null for
// type 0.
func fH(code, typ int) field {
	return func(f *rdFile, _, hs *bitReader) error {
		h := hs.handle()
		if o, ok := f.objs[h.h]; hs.err == nil && (h.code != code || o.typ != typ || ok != (typ != 0)) {
			return fmt.Errorf("handle %d.%X of type %#x, want code %d and type %#x", h.code, h.h, o.typ, code, typ)
		}
		return nil
	}
}

// checkFields reads the bit stream p, which holds the fields and at most
// seven zero bits.
func (f *rdFile) checkFields(what string, p []byte, fields []field) error {
	r := &bitReader{b: p}
	return f.checkStreams(what, r, r, fields)
}

// checkStreams is checkFields for data and handles in two streams, which may
// be the same.
func (f *rdFile) checkStreams(what string, r, hs *bitReader, fields []field) error {
	for i, fn := range fields {
		at := r.p
		if err := fn(f, r, hs); err != nil {
			return fmt.Errorf("%s, field %d at bit %d: %w", what, i, at, err)
		}
	}
	if left := hs.left(); r.err != nil || hs.err != nil || left > 7 || hs.bits(left) != 0 {
		return fmt.Errorf("%s: %d bits left, %v %v", what, left, r.err, hs.err)
	}
	if r != hs && (r.p != r.end || r.str.p != r.str.end) {
		return fmt.Errorf("%s: the data end at bit %d, not %d, the strings at %d, not %d", what, r.p, r.end, r.str.p, r.str.end)
	}
	return nil
}

// headerFields are the header variables of a file of R2004 or later (§9
// pp. 70-80).
// The values are those of the R14 dump on pp. 80-83, the spec's defaults, or
// the ones PROVENANCE.md gives a source for.
func headerFields(seed uint64, ver Version) (fs []field) {
	wide := ver >= r2007
	add := func(v ...field) { fs = append(fs, v...) }
	bits := func(v string) {
		for _, c := range v {
			add(fB(c == '1'))
		}
	}
	shorts := func(vs ...int16) {
		for _, v := range vs {
			add(fBS(v))
		}
	}
	doubles := func(vs ...float64) {
		for _, v := range vs {
			add(fBD(v))
		}
	}
	longs := func(vs ...int32) {
		for _, v := range vs {
			add(fBL(v))
		}
	}
	o, x, y := [3]float64{}, [3]float64{1, 0, 0}, [3]float64{0, 1, 0}

	if ver >= r2013 {
		bits("000") // REQUIREDVERSIONS, a BLL of no bytes
	}
	doubles(412148564080, 1, 1, 1) // p. 70
	first, maxActive, clip, history := "", int16(48), byte(0), byte(1)
	if wide { // observed
		first, maxActive, clip = "m", 64, 0
	}
	if ver >= r2013 { // what AutoCAD has from then on
		clip, history = 2, 0
	}
	add(fTV(first), fTV(""), fTV(""), fTV(""))
	longs(0, 0)
	bits("110011000")                                                                     // DIMASO to LIMCHECK, p. 71
	bits("0")                                                                             // R2004+: "Undocumented"
	bits("11001110100")                                                                   // USRTIMER to PELLIPSE
	shorts(1, 3020, 2, 4, 0, 0, 1, 0)                                                     // PROXYGRAPHICS to PDMODE
	longs(0, 0, 0)                                                                        // R2004+: unknown, p. 72
	shorts(0, 0, 0, 0, 0, 8, 6, 6, 6, 6, 6, 6, 3, 70, 0, maxActive, 4, 0, 50)             // USERI1 to TEXTQLTY
	doubles(1, 0.2, 0.05, 0.1, 0.5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0.5, 0.5, 1, 0, 0.5, 1, 1) // LTSCALE to CELTSCALE
	add(fTV("."))                                                                         // MENUNAME, p. 73
	longs(testDay, 0, testDay, 0)
	longs(0, 0, 0) // R2004+: unknown
	longs(0, 0, 0, 0)
	add(colorField(0xC0000000)) // CECOLOR, ByLayer: observed
	add(func(_ *rdFile, r, _ *bitReader) error {
		if h := r.handle(); h != (href{0, seed}) {
			return fmt.Errorf("HANDSEED %d.%X, want 0.%X", h.code, h.h, seed)
		}
		return nil
	})
	add(fH(5, 0x33), fH(5, 0x35), fH(5, 0x39)) // CLAYER to CELTYPE, p. 74
	if wide {
		add(fH(5, 503)) // CMATERIAL
	}
	add(fH(5, 0x45), fH(5, 0x49)) // DIMSTYLE, CMLSTYLE
	doubles(0)                    // PSVPSCALE
	for space := 0; space < 2; space++ {
		add(f3D(o)) // INSBASE
		add(func(_ *rdFile, r, _ *bitReader) error {
			lo, hi := r.bd3r(), r.bd3r()
			limits := [4]float64{r.rd(), r.rd(), r.rd(), r.rd()}
			switch want := [4]float64{lo[0], lo[1], hi[0], hi[1]}; {
			case space == 0 && limits == [4]float64{0, 0, 12, 9}: // no sheet, as the R14 dump
				if lo != [3]float64{1e20, 1e20, 1e20} || hi != [3]float64{-1e20, -1e20, -1e20} {
					return fmt.Errorf("paper extents %v %v", lo, hi)
				}
			case limits != want || lo[2] != 0 || hi[2] != 0:
				return fmt.Errorf("extents %v %v, limits %v", lo, hi, limits)
			}
			return nil
		})
		add(fBD(0), f3D(o), f3D(x), f3D(y), fH(5, 0))       // ELEVATION to UCSNAME
		add(fH(5, 0), fBS(0), fH(5, 0))                     // UCSORTHOREF, UCSORTHOVIEW, UCSBASE
		add(f3D(o), f3D(o), f3D(o), f3D(o), f3D(o), f3D(o)) // UCSORGTOP to UCSORGBACK
	}
	add(fTV(""), fTV("")) // DIMPOST, DIMAPOST, p. 75
	doubles(1, 0.18, 0.0625, 0.38, 0.18, 0, 0, 0, 0)
	if wide {
		doubles(1, math.Pi/4) // DIMFXL, DIMJOGANG
		shorts(0)
		add(colorField(0xC1000000)) // DIMTFILLCLR
	}
	bits("001100")
	shorts(0, 0, 0)
	if wide {
		shorts(0) // DIMARCSYM
	}
	doubles(0.18, 0.09, 0, 25.4, 1, 0, 1, 0.09)
	doubles(0) // DIMALTRND, p. 77
	bits("0")
	shorts(2)
	bits("0000")
	add(colorField(0xC1000000), colorField(0xC1000000), colorField(0xC1000000)) // DIMCLRD, DIMCLRE, DIMCLRT, ByBlock: observed
	shorts(0, 4, 4, 2, 2, 0, 0, 2, 46, 0, 0)
	bits("00")
	shorts(1, 0, 0, 0)
	bits("0")
	shorts(3)
	if wide {
		bits("0") // DIMFXLON
	}
	if ver >= r2010 {
		bits("0")                                 // DIMTXTDIRECTION
		add(fBD(100), fTV(""), fBD(100), fTV("")) // DIMALTMZF to DIMMZS
	}
	add(fH(5, 0x35), fH(5, 0), fH(5, 0), fH(5, 0), fH(5, 0)) // DIMTXSTY to DIMBLK2
	if wide {
		add(fH(5, 0), fH(5, 0), fH(5, 0)) // DIMLTYPE to DIMLTEX2
	}
	shorts(-2, -2) // p. 78
	for _, typ := range []int{0x30, 0x32, 0x34, 0x38, 0x3C, 0x3E, 0x40, 0x42, 0x44} {
		add(fH(3, typ)) // the control objects
	}
	add(fH(5, 0x2A), fH(5, 0x2A), fH(3, 0x2A)) // dictionaries of groups and multiline styles, and the root
	shorts(1, 70)
	add(fTV(""), fTV(""))
	add(fH(5, 0x2A), fH(5, 0x2A), fH(5, 500)) // layouts, plot settings, plot styles
	add(fH(5, 0x2A), fH(5, 0x2A))             // R2004+: materials and colours
	if wide {
		add(fH(5, 0x2A)) // visual styles
	}
	if ver >= r2013 {
		add(fH(5, 0)) // unknown
	}
	longs(29 | 0x800 | 0x2000) // CELWEIGHT ByLayer, EXTNAMES, PSTYLEMODE, p. 79
	add(func(f *rdFile, r, _ *bitReader) error {
		if v := r.bs(); v != 0 && v != 1 && v != 4 {
			return fmt.Errorf("INSUNITS %d", v)
		}
		return nil
	})
	shorts(0) // CEPSNTYPE
	guid := fAny(func(r *bitReader) {
		if s := r.text(); len(s) != 38 || s[0] != '{' || s[37] != '}' {
			r.fail(fmt.Errorf("GUID %q", s))
		}
	})
	add(guid, guid)
	add(fRC(127), fRC(0), fRC(1), fRC(clip), fRC(2), fRC(0)) // R2004+: SORTENTS, INDEXCTL, HIDETEXT, XCLIPFRAME, DIMASSOC, HALOGAP
	shorts(257, 257)                                         // OBSCUREDCOLOR, INTERSECTIONCOLOR
	add(fRC(0), fRC(0), fTV(""))                             // OBSCUREDLTYPE, INTERSECTIONDISPLAY, PROJECTNAME
	add(fH(5, 0x31), fH(5, 0x31), fH(5, 0x39), fH(5, 0x39), fH(5, 0x39))
	if !wide {
		shorts(0, 0, 0, 0) // p. 80
		return fs
	}
	// Pp. 79-80, with observed values.
	bits("0")
	longs(0, 10)
	doubles(1, 2, 6, 2, 50, 0)
	add(fRC(history), fRC(1))
	doubles(0.25, 4, math.Pi/2, math.Pi/2, 0, 0)
	shorts(7)
	add(fRC(1), f3D([3]float64{37.795, -122.394, 0}))
	longs(-8000)
	add(fRC(1), fRC(1), fRC(2), fRC(0))
	bits("1")
	add(colorField(0xC3000001))
	add(fH(5, 0), fH(5, 0), fH(5, 0))
	add(fRC(0))
	doubles(0)
	for range 4 { // the unknown shorts of p. 80, after the handles
		add(func(_ *rdFile, _, hs *bitReader) error {
			if v := hs.bs(); v != 0 {
				return fmt.Errorf("unknown short %d", v)
			}
			return nil
		})
	}
	return fs
}

// checkR2004 checks the values that only R2004 has in the object o: its
// colours (§2.11 p. 13) and the fields of §20.4 marked "R2004+". The others
// are checked with every version.
func (o *rdObj) checkR2004() error {
	m := &bitReader{b: o.main.b}
	m.bs()
	m.rl()
	m.handle()
	for m.err == nil { // extended data
		n := int(m.bs())
		if n == 0 {
			break
		}
		m.handle()
		m.skip(n)
	}
	if o.entity {
		m.bit()
		m.bb()
		m.bl()
	} else {
		m.bl()
	}
	if !m.bit() { // §20.1 p. 101, §20.4.1 p. 106; no bit nolinks (observed)
		return fmt.Errorf("an extension dictionary")
	}
	r := &checkedReader{bitReader: m}
	entry := func() { m.text(); m.bit(); m.bs(); m.bit() }
	if o.entity {
		flags := uint16(m.bs())
		if flags&0x7E00 != 0 || flags&0x8000 == 0 && flags > 256 {
			return fmt.Errorf("ENC %#x", flags)
		}
		if flags&0x8000 != 0 {
			if v := uint32(m.bl()); v>>24 != 0xC2 { // observed
				return fmt.Errorf("ENC %#x with the value %#x", flags, v)
			}
		}
		m.bd()
		m.bb()
		m.bb()
		m.bs()
		m.rc()
	}
	switch o.typ {
	case 0x33: // LAYER, §20.4.54 p. 161
		entry()
		m.bs()
		if v := r.cmc(); v>>24 != 0xC2 && (v>>24 != 0xC3 || v&0xFFFF00 != 0 || v&0xFF == 0) { // observed: RGB and an index
			return fmt.Errorf("layer colour %#x", v)
		}
	case 0x49: // MLINESTYLE, §20.4.73 p. 185
		m.text()
		m.text()
		m.bs()
		r.want("fill colour", r.cmc(), 0xC0000000) // ByLayer
		m.bd()
		m.bd()
		for n := m.rc(); n > 0; n-- {
			m.bd()
			r.want("element colour", r.cmc(), 0xC0000000)
			m.bs()
		}
	case 0x4E: // HATCH, §20.4.75 p. 188: no gradient
		r.want("gradient", uint32(m.bl()), 0)
		r.want("reserved", uint32(m.bl()), 0)
		r.wantF("gradient angle", m.bd(), 0)
		r.wantF("gradient shift", m.bd(), 0)
		r.want("single colour", uint32(m.bl()), 0)
		r.wantF("tint", m.bd(), 0)
		r.want("colours", uint32(m.bl()), 0)
		if s := m.text(); s != "" {
			return fmt.Errorf("gradient name %q", s)
		}
	case 0x22: // VIEWPORT, §20.4.38 pp. 133-134; its last field
		m.bd3r() // centre
		m.bd()
		m.bd()
		m.bd3r()
		m.bd3r()
		for i := 0; i < 6; i++ {
			m.bd() // twist to snap angle
		}
		for i := 0; i < 8; i++ {
			m.rd()
		}
		m.bs()
		r.want("frozen layers", uint32(m.bl()), 0)
		m.bl()
		m.text()
		m.rc()
		m.bit()
		m.bit()
		m.bd3r()
		m.bd3r()
		m.bd3r()
		m.bd()
		m.bs()
		r.want("shade plot mode", uint32(m.bs()), 0)
	case 0x52: // LAYOUT, §20.4.84 p. 203
		m.text()
		m.text()
		m.bs()
		for i := 0; i < 6; i++ {
			m.bd()
		}
		m.text()
		m.bd()
		m.bd()
		m.bs()
		m.bs()
		m.bs()
		for i := 0; i < 6; i++ {
			m.bd() // window, real world and drawing units
		}
		m.text()
		m.bs()
		m.bd()
		m.bd()
		m.bd()
		r.want("shade plot mode", uint32(m.bs()), 0)
		r.want("shade plot resolution", uint32(m.bs()), 2)
		r.want("shade plot DPI", uint32(m.bs()), 300)
	case 0x45: // DIMSTYLE, §20.4.68 pp. 178-181; CMC for its colours, not BS, is observed
		entry()
		m.text()
		m.text()
		for i := 0; i < 9; i++ {
			m.bd()
		}
		m.bits(6)
		m.bs()
		m.bs()
		m.bs()
		for i := 0; i < 9; i++ {
			m.bd()
		}
		m.bit()
		m.bs()
		m.bits(4)
		for i := 0; i < 3; i++ {
			r.want("DIMCLRD, DIMCLRE or DIMCLRT", r.cmc(), 0xC1000000) // ByBlock
		}
	}
	return m.err
}

// checkedReader checks single values.
type checkedReader struct{ *bitReader }

// cmc reads a CMC: a BS that is always 0, the value, no names (§2.11 p. 13).
func (r *checkedReader) cmc() uint32 {
	r.want("index of a CMC", uint32(r.bs()), 0)
	v := uint32(r.bl())
	r.want("colour byte of a CMC", uint32(r.rc()), 0)
	return v
}

func (r *checkedReader) want(what string, got, want uint32) {
	if got != want {
		r.fail(fmt.Errorf("%s %#x, want %#x", what, got, want))
	}
}

func (r *checkedReader) wantF(what string, got, want float64) {
	if got != want || math.Signbit(got) {
		r.fail(fmt.Errorf("%s %v, want %v", what, got, want))
	}
}
