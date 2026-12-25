package dwg

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/adler32"
	"hash/crc32"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The bytes that mask the file header data, as far as §4.1 p. 23 prints them.
func TestMagic(t *testing.T) {
	want, err := hex.DecodeString("2923BE84E16CD6AE529049F1F1BBE9EB" + "B3A6DB3C870C3E99245E0D1C06B747DE" +
		"B3124DC843BB8BA61F035A7D0938251F" + "5DD4CBFC96F5453B130D890A1CDBAE32" +
		"209A50EE407836FD124932F69E7D49DC" + "AD4F14F2444066D06BC430B7")
	if err != nil || !bytes.HasPrefix(magic[:], want) {
		t.Errorf("% x, %v", magic[:len(want)], err)
	}
}

// With seed 1 the checksum of §4.2 is Adler-32, whose sums are reduced at
// other places; from another seed it goes on where that one stopped.
func TestPageChecksum(t *testing.T) {
	for _, n := range []int{0, 1, 0x15AF, 0x15B0, 0x15B1, 100000} {
		p := bytes.Repeat([]byte{0xFF, 3, 0xFE}, n/3+1)[:n]
		if got, want := pageChecksum(1, p), adler32.Checksum(p); got != want {
			t.Errorf("%d bytes: %#x, want %#x", n, got, want)
		}
		if n > 0 && pageChecksum(pageChecksum(0, p[:n/2]), p[n/2:]) != pageChecksum(0, p) {
			t.Errorf("%d bytes: two parts differ from one", n)
		}
	}
}

// testSections are sections in the order Write gives them, with data of
// their own.
func testSections(objects []byte) []*section {
	var secs []*section
	for _, n := range []string{secFileDepList, secPreview, secSummaryInfo, secRevHistory, secObjects, secFreeSpace,
		secTemplate, secHandles, secClasses, secAuxHeader, secHeader} {
		s := &section{name: n, data: []byte("data of the section " + n), pageSize: 0x400}
		switch n {
		case secObjects:
			s.data, s.pageSize = objects, pageSize
		case secFreeSpace:
			s.data = make([]byte, 53)
		case secPreview:
			s.stored = true
		}
		secs = append(secs, s)
	}
	return secs
}

func mustContainer(t testing.TB, secs []*section) []byte {
	t.Helper()
	b, err := writeContainer(secs)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mustContainerAs is mustContainer for a version.
func mustContainerAs(t testing.TB, secs []*section, v Version) []byte {
	t.Helper()
	bl := &builder{ver: v}
	if v == r2007 {
		secs = slices.DeleteFunc(slices.Clone(secs), func(s *section) bool { return s.name == secEmpty })
		b, err := bl.writeContainer2007(secs)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := mustContainer(t, secs)
	if v > r2007 {
		bl.versionBytes(b)
	}
	return b
}

func TestContainerRoundTrip(t *testing.T) {
	noise := lzInputs()[0]
	for _, n := range []int{0, 1, pageSize - 1, pageSize, pageSize + 1, 5 * pageSize} {
		data := bytes.Repeat(noise, 5)[:n]
		secs := testSections(data)
		b := mustContainer(t, secs)
		c, err := openContainer(b, math.MaxInt64, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range secs {
			got, err := c.section(s.name)
			if err != nil || !bytes.Equal(got, s.data) {
				t.Errorf("%d bytes, %q: %d bytes, %v", n, s.name, len(got), err)
			}
		}
		if len(c.pages) != 2 {
			t.Errorf("%d pages left", len(c.pages))
		}
		if _, err := c.section("AcDb:Nothing"); !errors.Is(err, ErrFormat) {
			t.Errorf("missing section: %v", err)
		}
	}
}

// raw is an R2004 file taken apart, so that a test can change one thing and
// put it together with every checksum right.
type raw struct {
	t       testing.TB
	b       []byte
	data    []byte   // file header data
	pageMap []uint32 // number and size of each page
	secMap  []byte
	done    []byte // the file, if a test made it
}

func takeApart(t testing.TB, b []byte) *raw {
	t.Helper()
	r := &raw{t: t, b: bytes.Clone(b), data: bytes.Clone(b[fileDataAt : fileDataAt+fileDataSize])}
	maskFileData(r.data)
	c := &containerReader{b: b, left: math.MaxInt64}
	pm, err := c.systemPage(int64(le32(r.data[0x54:]))+containerStart, int64(len(b)), typePageMap)
	if err != nil {
		t.Fatal(err)
	}
	for ; len(pm) > 0; pm = pm[4:] {
		r.pageMap = append(r.pageMap, le32(pm))
	}
	r.secMap, err = c.systemPage(int64(r.page(le32(r.data[0x5C:]))), int64(len(b)), typeSectionMap)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// page is the file offset of the page with number num.
func (r *raw) page(num uint32) int {
	at := containerStart
	for i := 0; i < len(r.pageMap); i += 2 {
		if r.pageMap[i] == num {
			return at
		}
		at += int(r.pageMap[i+1])
	}
	r.t.Fatalf("no page %d", num)
	return 0
}

// section is the offset in the section map of the description of a section.
func (r *raw) section(name string) int {
	at := 20
	for {
		n, _, _ := bytes.Cut(r.secMap[at+0x20:at+0x60], []byte{0})
		if string(n) == name {
			return at
		}
		at += 96 + 16*int(le32(r.secMap[at+8:]))
	}
}

// editPage changes the header of the first page of a section, or its data,
// which starts at p[0x20], and fixes the checksums.
func (r *raw) editPage(name string, edit func(p []byte)) {
	at := r.page(le32(r.secMap[r.section(name)+96:]))
	p := r.b[at:]
	maskPageHeader(p, at)
	edit(p)
	size := int(min(int64(le32(p[8:])), int64(len(p)-dataHeaderSize)))
	putLE32(p[0x18:], 0)
	putLE32(p[0x1C:], 0)
	sum := pageChecksum(0, p[dataHeaderSize:dataHeaderSize+size])
	putLE32(p[0x1C:], sum)
	putLE32(p[0x18:], pageChecksum(sum, p[:dataHeaderSize]))
	maskPageHeader(p, at)
}

// file puts the parts together: the two system pages, which may have grown,
// go to the end of the file.
func (r *raw) file() []byte {
	b := r.b
	for len(b)%pageAlign != 0 {
		b = append(b, 0)
	}
	secAt := len(b)
	b = append(b, systemPage(typeSectionMap, r.secMap)...)
	for len(b)%pageAlign != 0 {
		b = append(b, 0)
	}
	mapAt := len(b)
	// One page takes what is between the last page and the section map. The
	// old page map is part of it: its listed size is not that of its data.
	at := containerStart
	pm := append([]uint32{}, r.pageMap...)
	for i := 0; i < len(pm); i += 2 {
		if pm[i] == le32(r.data[0x50:]) {
			pm = append(pm[:i:i], pm[i+2:]...)
			break
		}
	}
	for i := 0; i < len(pm); i += 2 {
		if pm[i] == le32(r.data[0x5C:]) {
			pm[i] = 1 << 30 // its old number
		}
		at += int(pm[i+1])
	}
	if at < secAt {
		pm = append(pm, 1<<30+1, uint32(secAt-at))
	}
	if at <= secAt {
		pm = append(pm, le32(r.data[0x5C:]), uint32(mapAt-secAt))
	}
	var p []byte
	for _, v := range pm {
		p = binaryLE32(p, v)
	}
	b = append(b, systemPage(typePageMap, p)...)
	data := bytes.Clone(r.data)
	putLE32(data[0x54:], uint32(mapAt-containerStart))
	return withHeader(b, data)
}

// withHeader sets the file header data and its CRC.
func withHeader(b, data []byte) []byte {
	putLE32(data[0x68:], 0)
	putLE32(data[0x68:], crc32.ChecksumIEEE(data))
	maskFileData(data)
	copy(b[fileDataAt:], data)
	return b
}

func TestTakeApart(t *testing.T) {
	b := mustWriteAs(t, sample(), R2004)
	r := takeApart(t, b)
	r.editPage(secHeader, func([]byte) {})
	got, err := Read(bytes.NewReader(r.file()), nil)
	if err != nil || len(got.Entities) != len(sample().Entities) {
		t.Fatal(got, err)
	}
}

// Files whose checksums are right but whose maps, sizes or pages lie are
// refused, with a small allocation.
func TestReadHostileContainer(t *testing.T) {
	b := mustWriteAs(t, sample(), R2004)
	sec := func(name string, at int, v uint32) func(r *raw) {
		return func(r *raw) { putLE32(r.secMap[r.section(name)+at:], v) }
	}
	direct := func(at int, v uint32) func(r *raw) { // no other change
		return func(r *raw) {
			putLE32(r.data[at:], v)
			r.done = withHeader(r.b, r.data)
		}
	}
	page := func(name string, at int, v uint32) func(r *raw) {
		return func(r *raw) { r.editPage(name, func(p []byte) { putLE32(p[at:], v) }) }
	}
	for name, c := range map[string]struct {
		edit func(r *raw)
		want error // nil: read all the same
	}{
		"section size over the file's limit":    {sec(secObjects, 0, 1<<31), ErrTooLarge},
		"section size of 2^40":                  {sec(secObjects, 4, 1<<8), ErrTooLarge},
		"section size negative":                 {sec(secObjects, 4, math.MaxUint32), ErrTooLarge},
		"section longer than its pages":         {sec(secObjects, 0, 1<<20), nil}, // the rest is zeros
		"section size 0":                        {sec(secObjects, 0, 0), ErrFormat},
		"section size 1":                        {sec(secObjects, 0, 1), ErrFormat},
		"page count negative":                   {sec(secObjects, 8, math.MaxUint32), ErrFormat},
		"page count large":                      {sec(secObjects, 8, 1<<27), ErrFormat},
		"page size 0":                           {sec(secObjects, 0x0C, 0), ErrFormat},
		"page size 1":                           {sec(secObjects, 0x0C, 1), ErrFormat},
		"page size large":                       {sec(secObjects, 0x0C, math.MaxUint32), ErrTooLarge},
		"compression 3":                         {sec(secObjects, 0x14, 3), ErrFormat},
		"compressed page said to be stored":     {sec(secObjects, 0x14, 1), ErrFormat},
		"encrypted section":                     {sec(secObjects, 0x1C, 1), ErrUnsupported},
		"page that does not exist":              {sec(secObjects, 96, 999), ErrFormat},
		"page 0":                                {sec(secObjects, 96, 0), ErrFormat},
		"page start past the end":               {sec(secObjects, 96+8, 1<<30), ErrFormat},
		"page start not at a page":              {sec(secObjects, 96+8, 1), ErrFormat},
		"sections of 2^32-1 pages":              {func(r *raw) { putLE32(r.secMap, math.MaxUint32) }, ErrFormat},
		"no sections":                           {func(r *raw) { putLE32(r.secMap, 0) }, ErrFormat},
		"page used by two sections":             {func(r *raw) { putLE32(r.secMap[r.section(secClasses)+96:], le32(r.secMap[r.section(secHeader)+96:])) }, ErrFormat},
		"section name twice":                    {func(r *raw) { copy(r.secMap[r.section(secTemplate)+0x20:], secHeader+"\x00") }, ErrFormat},
		"page of size 0":                        {func(r *raw) { r.pageMap[1] = 0 }, ErrFormat},
		"page larger than the file":             {func(r *raw) { r.pageMap[1] = math.MaxUint32 }, ErrFormat},
		"page number twice":                     {func(r *raw) { r.pageMap[2] = r.pageMap[0] }, ErrFormat},
		"pages that move the others":            {func(r *raw) { r.pageMap[1] += pageAlign }, ErrFormat},
		"gap without its longs":                 {func(r *raw) { r.pageMap = append(r.pageMap[:2:2], math.MaxUint32, 32) }, ErrFormat},
		"page map outside the file":             {direct(0x54, 1<<30), ErrFormat},
		"no section map":                        {direct(0x5C, 12345), ErrFormat},
		"file ID":                               {direct(0, 0), ErrFormat},
		"data size past the page":               {page(secObjects, 8, 1<<20), ErrFormat},
		"data size of 4 GiB":                    {page(secObjects, 8, math.MaxUint32), ErrFormat},
		"data size cut":                         {page(secObjects, 8, 100), ErrFormat},
		"data size 0":                           {page(secObjects, 8, 0), ErrFormat},
		"page type":                             {page(secObjects, 0, typeSectionMap), ErrFormat},
		"page start not the one of the map":     {page(secObjects, 0x10, 32), ErrFormat},
		"page of another section, not strict":   {page(secObjects, 4, 99), nil},
		"copy from before the page":             {page(secObjects, 0x20, 0x11116801), ErrFormat},
		"literals past the page":                {page(secObjects, 0x20, 0), ErrFormat},
		"compressed data without its end":       {page(secObjects, 8, 5), ErrFormat},
		"section that repeats its first page":   {repeatPages(false), ErrFormat},
		"section that repeats its first starts": {repeatPages(true), ErrFormat},
	} {
		r := takeApart(t, b)
		c.edit(r)
		p := r.done
		if p == nil {
			p = r.file()
		}
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_, err := Read(bytes.NewReader(p), nil)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if n := m1.TotalAlloc - m0.TotalAlloc; n > 8<<20 {
			t.Errorf("%s: %d bytes allocated", name, n)
		}
	}
}

// repeatPages lists the first page of the objects 10 times.
func repeatPages(moveStart bool) func(r *raw) {
	return func(r *raw) {
		at := r.section(secObjects)
		first := bytes.Clone(r.secMap[at+96 : at+112])
		var list []byte
		for i := 0; i < 10; i++ {
			if moveStart {
				binary.LittleEndian.PutUint64(first[8:], uint64(i*pageSize))
			}
			list = append(list, first...)
		}
		putLE32(r.secMap[at:], 10*pageSize)
		old := 16 * int(le32(r.secMap[at+8:]))
		putLE32(r.secMap[at+8:], 10)
		r.secMap = append(append(bytes.Clone(r.secMap[:at+96]), list...), r.secMap[at+96+old:]...)
	}
}

// Wrong checksums are found, wherever the change is.
func TestContainerChecksums(t *testing.T) {
	b := mustWriteAs(t, sample(), R2004)
	r := takeApart(t, b)
	for name, at := range map[string]int{
		"file header data": fileDataAt + 0x28,
		"file header CRC":  fileDataAt + 0x68,
		"page header":      r.page(le32(r.secMap[r.section(secObjects)+96:])) + 4,
		"page data":        r.page(le32(r.secMap[r.section(secObjects)+96:])) + 0x40,
		"header section":   r.page(le32(r.secMap[r.section(secHeader)+96:])) + 0x40,
		"section map":      r.page(le32(r.data[0x5C:])) + sysHeaderSize + 9,
		"section page map": int(le32(r.data[0x54:])) + containerStart + sysHeaderSize + 9,
		"map checksum":     int(le32(r.data[0x54:])) + containerStart + 0x10,
	} {
		p := bytes.Clone(b)
		p[at] ^= 1
		if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v, want ErrFormat", name, err)
		}
	}
	// The security flags of the file header, which no checksum covers.
	p := bytes.Clone(b)
	p[0x18] = 1
	if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("encrypted file: %v, want ErrUnsupported", err)
	}
}

// Pages of zeros that a file leaves out read as zeros, and a gap in the
// page map moves the pages after it.
func TestContainerGaps(t *testing.T) {
	data := append(make([]byte, 2*pageSize), lzInputs()[0]...)
	secs := testSections(data)
	r := takeApart(t, mustContainer(t, secs))
	at := r.section(secObjects)
	if n := le32(r.secMap[at+8:]); n != 1 {
		t.Fatalf("%d pages, want only the third", n)
	}
	r.pageMap[0] = math.MaxUint32 // the page of the summary information
	r.pageMap = append(r.pageMap[:2:2], append([]uint32{0, 0, 0, 0}, r.pageMap[2:]...)...)
	// file() reads pairs only, so number the gap's longs by hand: they
	// are two pairs of size 0, which the reader never sees as pages.
	c, err := openContainer(r.file(), math.MaxInt64, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.section(secObjects)
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	if _, err := c.section(secSummaryInfo); !errors.Is(err, ErrFormat) {
		t.Errorf("the page in the gap: %v", err)
	}
}

// A small file whose pages would decompress to far more than its size is
// refused, and MaxFileSize holds for the decompressed data too.
func TestReadExpansion(t *testing.T) {
	t.Parallel()
	c, err := openContainer(mustContainer(t, testSections(make([]byte, 64<<20))), math.MaxInt64, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.section(secObjects); !errors.Is(err, ErrTooLarge) {
		t.Errorf("64 MiB of zeros: %v, want ErrTooLarge", err)
	}
	b := mustWriteAs(t, writerDrawings()["many lines"], R2004)
	if _, err := Read(bytes.NewReader(b), &ReadOptions{MaxFileSize: int64(len(b))}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limit of the file's own size: %v, want ErrTooLarge", err)
	}
}

// What follows the end sentinel of the classes is not known (§10.1 p. 84
// says eight bytes), so a file with more, fewer or other bytes reads.
func TestReadClassesTail(t *testing.T) {
	t.Parallel()
	b := mustWriteAs(t, sample(), R2004)
	for _, tail := range [][]byte{nil, {1, 2, 3}, make([]byte, 8), bytes.Repeat([]byte{0xA5}, 8), make([]byte, 100)} {
		secs := r2004Sections(t, b)
		for _, s := range secs {
			if s.name == secClasses {
				s.data = append(s.data[:len(s.data)-8:len(s.data)-8], tail...)
			}
		}
		p := mustContainer(t, secs)
		if _, err := Read(bytes.NewReader(p), nil); err != nil {
			t.Errorf("%d bytes after the classes: %v", len(tail), err)
		}
		if _, err := readDWG(p); (err == nil) != bytes.Equal(tail, make([]byte, 8)) {
			t.Errorf("strict reader, % x after the classes: %v", tail, err)
		}
	}
}

// Read's memory for an honest R2004 file.
func TestReadR2004Alloc(t *testing.T) {
	d := &drawing.Drawing{}
	n := 20000
	if testing.Short() {
		n = 5000
	}
	for i := 0; i < n; i++ {
		d.Entities = append(d.Entities, &drawing.Circle{Center: drawing.Point{X: float64(i) / 7, Y: float64(i) / 3}, Radius: 1.5})
	}
	b := mustWriteAs(t, d, R2004)
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	if _, err := Read(bytes.NewReader(b), nil); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	times := float64(m1.TotalAlloc-m0.TotalAlloc) / float64(len(b))
	t.Logf("file %d bytes (R2000 %d), allocated %.1fx", len(b), len(mustWrite(t, d)), times)
	if times > 45 {
		t.Errorf("allocated %.1f times the file size", times)
	}
}

// Every prefix and single-byte change of an R2004 file reads without a
// panic, and fails only with this package's errors.
func TestReadCorruptR2004(t *testing.T) {
	t.Parallel()
	testReadCorrupt(t, R2004)
}

func testReadCorrupt(t *testing.T, ver Version) {
	b := mustWriteAs(t, sample(), ver)
	check := func(p []byte) {
		t.Helper()
		if _, err := Read(bytes.NewReader(p), nil); err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("unexpected error %v", err)
		}
	}
	step := 7
	if quick() {
		step = 41
	}
	for n := 0; n < len(b); n += step {
		check(b[:n])
	}
	p := make([]byte, len(b))
	for i := 0; i < len(b); i += step {
		copy(p, b)
		p[i] ^= 0x81
		check(p)
	}
	// The same behind the checksums: in the data of each section.
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{secHeader, secClasses, secHandles, secObjects} {
		secs := r2004Sections(t, b)
		var data []byte
		for _, s := range secs {
			if s.name == name {
				data = s.data
			}
		}
		for i := 0; i < len(data); i += step {
			data[i] ^= 0x41
			if name == secObjects { // and its CRC
				fixObjectCRCs(f, data)
			}
			check(mustContainerAs(t, secs, ver))
			data[i] ^= 0x41
		}
	}
}

// fixObjectCRCs sets the CRC of each object whose size still fits.
func fixObjectCRCs(f *rdFile, objects []byte) {
	for _, at := range f.omap {
		if size, k, err := readMS(objects[at:]); err == nil {
			if f.ver >= r2010 {
				if _, n, err := readUMC(objects[at+k:]); err == nil {
					k += n
				}
			}
			if end := at + k + int(size); end+2 <= len(objects) {
				binary.LittleEndian.PutUint16(objects[end:], crc8(crcSeedSection, objects[at:end]))
			}
		}
	}
}

// r2004Sections takes the sections of a file that Write or mustBuild made out
// of it, for mustContainerAs.
func r2004Sections(t testing.TB, b []byte) []*section {
	t.Helper()
	if string(b[:6]) == string(r2007) {
		c, err := open2007(b, math.MaxInt64)
		if err != nil {
			t.Fatal(err)
		}
		secs, err := sectionsOf(c, c.order)
		if err != nil {
			t.Fatal(err)
		}
		return secs
	}
	c, err := openContainer(b, math.MaxInt64, true)
	if err != nil {
		t.Fatal(err)
	}
	var secs []*section
	for _, name := range c.order[1:] {
		data, err := c.section(name)
		if err != nil {
			t.Fatal(err)
		}
		s := c.secs[name]
		secs = append(secs, &section{name: name, data: data, pageSize: int(s.pageSize), stored: s.compressed == 1, unknown: s.encrypted == 2})
	}
	return secs
}

// FuzzContainer opens any bytes as a container, behind a header whose CRC
// is right, and reads every section.
func FuzzContainer(f *testing.F) {
	small := mustContainer(f, testSections([]byte("objects")))
	f.Add(small)
	f.Add(small[:0x300])
	f.Add(mustWriteAs(f, &drawing.Drawing{}, R2004))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < containerStart {
			return
		}
		b = bytes.Clone(b)
		data := bytes.Clone(b[fileDataAt : fileDataAt+fileDataSize])
		maskFileData(data)
		copy(data, fileID)
		b = withHeader(b, data)
		for _, strict := range []bool{false, true} {
			c, err := openContainer(b, 1<<20, strict)
			total := 0
			if err == nil {
				for name := range c.secs {
					s, err2 := c.section(name)
					total += len(s)
					if err2 != nil {
						err = err2
					}
				}
			}
			if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			if total > 1<<20 {
				t.Fatalf("%d bytes of sections", total)
			}
		}
	})
}

// FuzzReadR2004 changes the sections of a file and puts them into a valid
// container, so that the change reaches the header, class, map and object
// readers.
func FuzzReadR2004(f *testing.F) { fuzzReadSections(f, R2004) }

func fuzzReadSections(f *testing.F, vers ...Version) {
	type file struct {
		ver    Version
		sheets bool
	}
	base := map[file][]byte{}
	for _, sheets := range []bool{false, true} {
		d := sample()
		if sheets {
			d = sheetDrawing(drawing.Inches)
		}
		for _, v := range vers {
			base[file{v, sheets}] = mustWriteAs(f, d, v)
		}
	}
	f.Add(uint8(6), uint32(100), []byte{1}, false)
	f.Add(uint8(4), uint32(300), []byte{0xFF, 0xFF}, true)
	f.Fuzz(func(t *testing.T, sec uint8, at uint32, change []byte, sheets bool) {
		ver := vers[int(sec>>4)%len(vers)]
		sec &= 15
		b := base[file{ver, sheets}]
		secs := r2004Sections(t, b)
		s := secs[int(sec)%len(secs)]
		if len(s.data) == 0 {
			return
		}
		for i, c := range change {
			s.data[(int64(at)+int64(i))%int64(len(s.data))] ^= c
		}
		if s.name == secObjects {
			rf, err := parseFile(b, readLimits(nil), false)
			if err != nil {
				t.Fatal(err)
			}
			fixObjectCRCs(rf, s.data)
		}
		b = mustContainerAs(t, secs, ver)
		d, err := Read(bytes.NewReader(b), nil)
		if d2, _, err2 := skipping(b); err == nil {
			if err2 != nil {
				t.Fatalf("with SkipUnsupported: %v", err2)
			}
			for _, e := range d.Entities {
				if st := e.EntityStyle(); st.LineWidth < 0 {
					st.LineWidth = 0
				}
			}
			if !reflect.DeepEqual(d, d2) {
				t.Fatal("SkipUnsupported changes what Read takes anyway")
			}
		}
		if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("unexpected error %v", err)
		}
		if err != nil && strings.Contains(err.Error(), "checksum") {
			t.Fatal(err)
		}
	})
}
