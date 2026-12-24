package dwg

// Crafted hostile files for Read: valid CRCs and object maps, contents
// chosen to make the reader allocate far more than the file's size.
// Based on the reviewer's harness for issue #72 (review comment 2075).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"sort"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// relocate appends new data for the object with handle h and a new
// object map to the file, and points section locator 2 at the new map.
func relocate(t testing.TB, b []byte, h uint64, data []byte) []byte {
	t.Helper()
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	out := append([]byte{}, b...)
	at := len(out)
	out = appendMS(out, uint32(len(data)))
	out = append(out, data...)
	crc := crc8(crcSeedSection, out[at:])
	out = append(out, byte(crc), byte(crc>>8))
	f.omap[h] = at
	return writeMap(out, f.omap, 0, 0)
}

// writeMap appends an object map of omap, then n more entries with
// handles one apart after the last, each at file offset at, to out,
// and points section locator 2 at it. Each extra entry takes 2 bytes.
func writeMap(out []byte, omap map[uint64]int, n, at int) []byte {
	var hs []uint64
	for k := range omap {
		hs = append(hs, k)
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i] < hs[j] })
	omAt := len(out)
	var lastH uint64
	var lastLoc int64
	sec := []byte{0, 0}
	flush := func() {
		binary.BigEndian.PutUint16(sec, uint16(len(sec)))
		c := crc8(crcSeedSection, sec)
		out = append(out, sec...)
		out = append(out, byte(c>>8), byte(c))
		sec = []byte{0, 0}
		lastH, lastLoc = 0, 0
	}
	add := func(h uint64, loc int64) {
		if len(sec) > 2000 {
			flush()
		}
		sec = appendMC(sec, int64(h-lastH))
		sec = appendMC(sec, loc-lastLoc)
		lastH, lastLoc = h, loc
	}
	for _, k := range hs {
		add(k, int64(omap[k]))
	}
	for i := 0; i < n; i++ {
		add(lastH+1, int64(at))
	}
	if len(sec) > 2 {
		flush()
	}
	flush()
	n = int(le32(out[0x15:]))
	p := 0x19
	for i := 0; i < n; i++ {
		if out[p] == 2 {
			putLE32(out[p+1:], uint32(omAt))
			putLE32(out[p+5:], uint32(len(out)-omAt))
		}
		p += 9
	}
	c := crc8(0, out[:p]) ^ crcXor5
	binary.LittleEndian.PutUint16(out[p:], c)
	return out
}

func copyBits(w *bitWriter, data []byte, from, to int) {
	r := &bitReader{b: data, p: from}
	for r.p < to {
		w.bit(r.bit())
	}
}

// rebuild returns new data for object h: its type, size and handle,
// then eed(w) (if not nil) before the old extended data, then its
// common data, then main(w) (or the old object specific data when nil),
// then handles(w) (or the old handle stream when nil).
func rebuild(t testing.TB, b []byte, h uint64, eed func(w *bitWriter), main, handles func(w *bitWriter, o *rdObj)) []byte {
	t.Helper()
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	o, err := f.obj(h, -1)
	if err != nil {
		t.Fatal(err)
	}
	data := o.main.b
	pr := &bitReader{b: data}
	pr.bs()
	rlPos := pr.p
	pr.rl()
	pr.handle()
	eedPos := pr.p
	w := &bitWriter{}
	copyBits(w, data, 0, eedPos)
	if eed != nil {
		eed(w)
	}
	copyBits(w, data, eedPos, o.main.p)
	if main != nil {
		main(w, o)
	} else {
		copyBits(w, data, o.main.p, o.end)
	}
	end := w.pos()
	if handles != nil {
		handles(w, o)
	} else {
		copyBits(w, data, o.end, len(data)*8)
	}
	for w.pos()%8 != 0 {
		w.bit(false)
	}
	w.patch32(rlPos, uint32(end))
	return w.bytes()
}

// readAlloc reads b with the default options and returns the bytes
// allocated meanwhile. The tests that call it must not run in parallel.
func readAlloc(t *testing.T, name string, b []byte) (uint64, error) {
	t.Helper()
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := Read(bytes.NewReader(b), nil)
	runtime.ReadMemStats(&m1)
	alloc := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("%s: file %d bytes, allocated %d bytes (%.1fx), err=%.120v", name, len(b), alloc, float64(alloc)/float64(len(b)), err)
	if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
		t.Errorf("%s: unexpected error %v", name, err)
	}
	// 8 x the file size, plus 1 MiB for the fixed costs of a small file.
	if lim := 8*uint64(len(b)) + 1<<20; alloc > lim {
		t.Errorf("%s: allocated %d bytes, more than 8 x the file size + 1 MiB (%d)", name, alloc, lim)
	}
	return alloc, err
}

// hostileN is the count of crafted items: large enough that an
// allocation per item shows above 8 x the file size.
func hostileN() int {
	if testing.Short() {
		return 1 << 16
	}
	return 1 << 20
}

// A table control object that lists more entries than the file has
// objects is malformed, and is refused before its entries are read.
func TestReadHostileControlEntries(t *testing.T) {
	b := mustWrite(t, sample())
	f, _ := parseFile(b, readLimits(nil), false)
	lc := f.hv("LAYER_CONTROL")
	n := hostileN()
	data := rebuild(t, b, lc, nil, func(w *bitWriter, o *rdObj) { w.bl(int32(n)) }, func(w *bitWriter, o *rdObj) {
		w.handle(4, 0)
		w.handle(3, 0)
		w.rawBytes(bytes.Repeat([]byte{0x20}, n)) // n handles of code 2, length 0
	})
	if _, err := readAlloc(t, "control entries", relocate(t, b, lc, data)); !errors.Is(err, ErrFormat) {
		t.Errorf("control entries: %v, want ErrFormat", err)
	}
}

// eedFlood writes n extended data items of one byte each.
func eedFlood(n int) func(w *bitWriter) {
	return func(w *bitWriter) {
		for i := 0; i < n; i++ {
			w.bs(1)
			w.rc(0x50) // application handle 0
			w.rc(7)
		}
	}
}

// Extended data is skipped without allocating, on any object, and on
// a STYLE (where Read looks for the TrueType descriptor) too.
func TestReadHostileEED(t *testing.T) {
	b := mustWrite(t, sample())
	f, _ := parseFile(b, readLimits(nil), false)
	lc := f.hv("LAYER_CONTROL")
	if _, err := readAlloc(t, "EED on a control", relocate(t, b, lc, rebuild(t, b, lc, eedFlood(hostileN()), nil, nil))); err != nil {
		t.Errorf("EED on a control: %v", err)
	}
	styles, _, err := f.control(f.hv("STYLE_CONTROL"), typeStyleControl, 0)
	if err != nil || len(styles) == 0 {
		t.Fatal(styles, err)
	}
	for _, sh := range styles {
		p := relocate(t, b, sh, rebuild(t, b, sh, eedFlood(hostileN()), nil, nil))
		if _, err := readAlloc(t, "EED on a style", p); err != nil {
			t.Errorf("EED on a style: %v", err)
		}
	}
	// The flood does not hide the style's own descriptor.
	want, err := Read(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	sh := styles[len(styles)-1]
	got, err := Read(bytes.NewReader(relocate(t, b, sh, rebuild(t, b, sh, eedFlood(100), nil, nil))), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.TextStyles) != len(want.TextStyles) {
		t.Fatalf("text styles %v, want %v", got.TextStyles, want.TextStyles)
	}
	for i := range got.TextStyles {
		if got.TextStyles[i] != want.TextStyles[i] {
			t.Errorf("text style %v, want %v", got.TextStyles[i], want.TextStyles[i])
		}
	}
}

func hatchHandle(t *testing.T, b []byte) uint64 {
	t.Helper()
	f, _ := parseFile(b, readLimits(nil), false)
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	for h := ms.first; h != 0; {
		o, err := f.obj(h, -1)
		if err != nil {
			t.Fatal(err)
		}
		if o.typ == typeHatch {
			return h
		}
		h = o.next
	}
	t.Fatal("no hatch")
	return 0
}

// hatchMain writes the main data of a solid hatch with the given path
// count, then paths(w).
func hatchMain(np int32, paths func(w *bitWriter)) func(w *bitWriter, o *rdObj) {
	return func(w *bitWriter, o *rdObj) {
		w.bd(0)
		w.bd3(0, 0, 1)
		w.text([]byte("SOLID"))
		w.bit(true)
		w.bit(false)
		w.bl(np)
		if paths != nil {
			paths(w)
		}
	}
}

// Hatch paths with fewer than two vertices, which Write never stores,
// are refused, so the path count cannot make Read allocate per path.
func TestReadHostileHatchPaths(t *testing.T) {
	b := mustWrite(t, sample())
	h := hatchHandle(t, b)
	for _, ns := range []int32{0, 1} {
		n := hostileN()
		data := rebuild(t, b, h, nil, hatchMain(int32(n), func(w *bitWriter) {
			for i := 0; i < n; i++ {
				w.bl(2)
				w.bit(false)
				w.bit(true)
				w.bl(ns)
				for k := int32(0); k < ns; k++ {
					w.rd(0)
					w.rd(0)
				}
				w.bl(0)
			}
			w.bs(0)
			w.bs(1)
			w.bl(0)
		}), nil)
		if _, err := readAlloc(t, "hatch short paths", relocate(t, b, h, data)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%d-vertex hatch paths: %v, want ErrUnsupported", ns, err)
		}
	}
}

// Path and vertex counts that the data cannot hold fail before
// allocating.
func TestReadHostileHatchCounts(t *testing.T) {
	b := mustWrite(t, sample())
	h := hatchHandle(t, b)
	for _, n := range []int32{-1, 1 << 30, math.MaxInt32} {
		data := rebuild(t, b, h, nil, hatchMain(n, nil), nil)
		if _, err := readAlloc(t, "hatch np", relocate(t, b, h, data)); err == nil {
			t.Errorf("path count %d accepted", n)
		}
		data = rebuild(t, b, h, nil, hatchMain(1, func(w *bitWriter) {
			w.bl(2)
			w.bit(false)
			w.bit(true)
			w.bl(n)
		}), nil)
		if _, err := readAlloc(t, "hatch ns", relocate(t, b, h, data)); err == nil {
			t.Errorf("vertex count %d accepted", n)
		}
	}
}

// oneEntity writes a drawing of e and returns the file and e's handle.
func oneEntity(t *testing.T, e drawing.Entity) ([]byte, uint64) {
	t.Helper()
	b := mustWrite(t, &drawing.Drawing{Entities: []drawing.Entity{e}})
	return b, firstEntity(t, b)
}

// Non-finite numbers are malformed, as in cad/dxf's Read, including a
// finite angle in radians that overflows in degrees.
func TestReadNonFinite(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	b, h := oneEntity(t, &drawing.Line{P2: drawing.Point{X: 1}})
	for _, v := range []float64{nan, inf, -inf} {
		p := relocate(t, b, h, rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
			w.bit(true)
			w.rd(1)
			w.dd(v, 1)
			w.rd(0)
			w.dd(0, 0)
			w.bt(0)
			w.beDefault()
		}, nil))
		if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("LINE x2 %v: %v, want ErrFormat", v, err)
		}
	}
	b, h = oneEntity(t, &drawing.Arc{Radius: 1, EndAngle: 90})
	for _, a := range [][3]float64{{nan, 0, 1}, {1, 1e308, 1}, {1, 0, inf}} {
		p := relocate(t, b, h, rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
			w.bd3(0, 0, 0)
			w.bd(a[0])
			w.bt(0)
			w.beDefault()
			w.bd(a[1])
			w.bd(a[2])
		}, nil))
		if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("ARC radius, angles %v: %v, want ErrFormat", a, err)
		}
	}
}

// A LINE whose data ends early is malformed, not unsupported.
func TestReadTruncatedLine(t *testing.T) {
	b, h := oneEntity(t, &drawing.Line{P2: drawing.Point{X: 1}})
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	o, err := f.obj(h, typeLine)
	if err != nil {
		t.Fatal(err)
	}
	o.main = &bitReader{b: o.main.b, p: len(o.main.b) * 8} // nothing left
	tb := &tables{layers: map[uint64]string{o.layer: "0"}}
	if _, err := f.entity(o, tb); !errors.Is(err, ErrFormat) {
		t.Fatalf("truncated LINE: %v, want ErrFormat", err)
	}
}

// Entity and vertex lists that loop, or whose next handle points at a
// missing object, a control object or a vertex, are malformed.
func TestReadHostileLinks(t *testing.T) {
	d := &drawing.Drawing{}
	for i := 0; i < 100; i++ {
		d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: float64(i + 1)}})
	}
	pl := &drawing.Polyline{}
	for i := 0; i < 100; i++ {
		pl.Vertices = append(pl.Vertices, drawing.Vertex{P: drawing.Point{X: float64(i)}})
	}
	d.Entities = append(d.Entities, pl)
	b := mustWrite(t, d)
	f, _ := parseFile(b, readLimits(nil), false)
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	first, last := ms.first, ms.last
	o, err := f.obj(first, -1)
	if err != nil {
		t.Fatal(err)
	}
	second := o.next
	po, err := f.obj(last, typePolyline2D)
	if err != nil {
		t.Fatal(err)
	}
	firstV := po.ref(4).h
	v1, err := f.obj(firstV, typeVertex2D)
	if err != nil {
		t.Fatal(err)
	}
	v2 := v1.next
	for name, target := range map[string]uint64{"self": second, "back": first, "dangling": math.MaxUint64, "control": f.hv("LAYER_CONTROL"), "vertex": firstV} {
		data := rebuild(t, b, second, nil, nil, func(w *bitWriter, o *rdObj) {
			w.handle(3, 0)
			w.handle(4, first)
			w.handle(4, target)
			w.handle(5, o.layer)
		})
		if _, err := readAlloc(t, "entity next "+name, relocate(t, b, second, data)); !errors.Is(err, ErrFormat) {
			t.Errorf("entity next %s: %v, want ErrFormat", name, err)
		}
	}
	for name, target := range map[string]uint64{"self": v2, "back": firstV} {
		data := rebuild(t, b, v2, nil, nil, func(w *bitWriter, o *rdObj) {
			w.handle(4, o.owner)
			w.handle(3, 0)
			w.handle(4, firstV)
			w.handle(4, target)
			w.handle(5, o.layer)
		})
		if _, err := readAlloc(t, "vertex next "+name, relocate(t, b, v2, data)); !errors.Is(err, ErrFormat) {
			t.Errorf("vertex next %s: %v, want ErrFormat", name, err)
		}
	}
}

// Section locators outside the file, empty or overflowing 32 bits fail
// with this package's errors.
func TestReadHostileSections(t *testing.T) {
	b := mustWrite(t, sample())
	n := int(le32(b[0x15:]))
	for rec := 0; rec < n; rec++ {
		for _, v := range [][2]uint32{{0xFFFFFFFF, 0xFFFFFFFF}, {uint32(len(b)), 0}, {uint32(len(b) - 1), 1}, {0, 0}, {0, uint32(len(b))}, {0x80000000, 0x80000000}, {0xFFFFFFFF, 1}} {
			p := append([]byte{}, b...)
			q := 0x19 + 9*rec
			putLE32(p[q+1:], v[0])
			putLE32(p[q+5:], v[1])
			e := 0x19 + 9*n
			binary.LittleEndian.PutUint16(p[e:], crc8(0, p[:e])^crcXor5)
			if _, err := Read(bytes.NewReader(p), nil); err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Errorf("locator %d %v: %v", rec, v, err)
			} else if err == nil && rec < 3 {
				t.Errorf("locator %d %v accepted", rec, v)
			}
		}
	}
}

// An object map of 2-byte entries, all at one object, is refused
// before it costs memory per entry: a well-formed file holds each
// object once, and an object takes at least 13 bytes (12 is the cap).
func TestReadHostileObjectMap(t *testing.T) {
	b := mustWrite(t, sample())
	f, _ := parseFile(b, readLimits(nil), false)
	at := f.omap[firstEntity(t, b)]
	n := hostileN()
	if _, err := readAlloc(t, "object map flood", writeMap(append([]byte{}, b...), f.omap, n, at)); !errors.Is(err, ErrFormat) {
		t.Errorf("object map flood: %v, want ErrFormat", err)
	}
	// The same with the second entity linked to itself, so the entity
	// walk runs as long as the map allows.
	d := &drawing.Drawing{}
	for i := 0; i < 100; i++ {
		d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: float64(i + 1)}})
	}
	b = mustWrite(t, d)
	first := firstEntity(t, b)
	f, _ = parseFile(b, readLimits(nil), false)
	o, err := f.obj(first, -1)
	if err != nil {
		t.Fatal(err)
	}
	second := o.next
	b = relocate(t, b, second, rebuild(t, b, second, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(3, 0)
		w.handle(4, first)
		w.handle(4, second)
		w.handle(5, o.layer)
	}))
	f, _ = parseFile(b, readLimits(nil), false)
	p := writeMap(append([]byte{}, b...), f.omap, n, f.omap[first])
	if _, err := readAlloc(t, "object map flood, self-linked entity", p); !errors.Is(err, ErrFormat) {
		t.Errorf("object map flood, self-linked entity: %v, want ErrFormat", err)
	}
	// Just under the bound, in a file padded to make room for the
	// map, the map is read and the entity list loop is found.
	b = append(b, make([]byte, n)...)
	m := len(b)/minObjectBytes - len(f.omap)
	p = writeMap(append([]byte{}, b...), f.omap, m, f.omap[first])
	if _, err := readAlloc(t, "object map at the bound, self-linked entity", p); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "loops") {
		t.Errorf("object map at the bound, self-linked entity: %v, want ErrFormat for the loop", err)
	}

	// The same for a polyline vertex linked to itself.
	pl := &drawing.Polyline{}
	for i := 0; i < 100; i++ {
		pl.Vertices = append(pl.Vertices, drawing.Vertex{P: drawing.Point{X: float64(i)}})
	}
	b = mustWrite(t, &drawing.Drawing{Entities: []drawing.Entity{pl}})
	f, _ = parseFile(b, readLimits(nil), false)
	po, err := f.obj(firstEntity(t, b), typePolyline2D)
	if err != nil {
		t.Fatal(err)
	}
	firstV := po.ref(4).h
	v1, err := f.obj(firstV, typeVertex2D)
	if err != nil {
		t.Fatal(err)
	}
	v2 := v1.next
	b = relocate(t, b, v2, rebuild(t, b, v2, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(4, o.owner)
		w.handle(3, 0)
		w.handle(4, firstV)
		w.handle(4, v2)
		w.handle(5, o.layer)
	}))
	f, _ = parseFile(b, readLimits(nil), false)
	b = append(b, make([]byte, n)...)
	m = len(b)/minObjectBytes - len(f.omap)
	p = writeMap(append([]byte{}, b...), f.omap, m, f.omap[firstV])
	if _, err := readAlloc(t, "object map at the bound, self-linked vertex", p); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "loops") {
		t.Errorf("object map at the bound, self-linked vertex: %v, want ErrFormat for the loop", err)
	}
}

// A file that reads OK with its object map at the len(b)/12 cap (the
// extra entries unused) costs at most about 9 times the file size.
func TestReadObjectMapAtCapAlloc(t *testing.T) {
	b := mustWrite(t, sample())
	f, _ := parseFile(b, readLimits(nil), false)
	at := f.omap[firstEntity(t, b)]
	b = append(b, make([]byte, hostileN())...)
	// Each added entry takes 2 bytes, and the map is written after
	// the padding, so len(b) grows: find the count that fits the cap.
	m := len(b) / minObjectBytes * 6 / 5
	var p []byte
	for ; m > 0; m -= m/200 + 1 {
		p = writeMap(append([]byte{}, b...), f.omap, m, at)
		if len(f.omap)+m <= len(p)/minObjectBytes {
			break
		}
	}
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := Read(bytes.NewReader(p), nil)
	runtime.ReadMemStats(&m1)
	if err != nil {
		t.Fatalf("Read with the map at the cap: %v", err)
	}
	alloc := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("file %d bytes, %d map entries, allocated %d bytes (%.1fx)", len(p), len(f.omap)+m, alloc, float64(alloc)/float64(len(p)))
	if lim := 10*uint64(len(p)) + 1<<20; alloc > lim {
		t.Errorf("allocated %d bytes, more than 10 x the file size + 1 MiB (%d)", alloc, lim)
	}
}

// Read allocates the buffer for a reader that knows its size once, at
// about the file size, not by growing it.
func TestReadAllocatesOnceForSizedReader(t *testing.T) {
	b := make([]byte, 8<<20)
	copy(b, "AC1015")
	measure := func(r io.Reader) uint64 {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_, err := Read(r, nil)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, ErrFormat) {
			t.Fatalf("err = %v, want ErrFormat", err)
		}
		return m1.TotalAlloc - m0.TotalAlloc
	}
	unsized := measure(io.MultiReader(bytes.NewReader(b)))
	for _, c := range []struct {
		name string
		r    func() io.Reader
	}{
		{"bytes.Reader", func() io.Reader { return bytes.NewReader(b) }},
		{"strings.Reader", func() io.Reader { return strings.NewReader(string(b)) }},
		{"bytes.Buffer", func() io.Reader { return bytes.NewBuffer(b) }},
	} {
		r := c.r() // built outside the measurement (strings.NewReader copies b)
		sized := measure(r)
		t.Logf("file %d bytes: %s allocated %d, unsized %d", len(b), c.name, sized, unsized)
		if lim := uint64(len(b)) + uint64(len(b))/8 + 1<<16; sized > lim {
			t.Errorf("%s allocated %d bytes, want about 1 x the file size (at most %d)", c.name, sized, lim)
		}
		if unsized <= sized {
			t.Errorf("unsized reader allocated %d, not more than %s's %d", unsized, c.name, sized)
		}
	}
}

// lyingLen is a reader whose Len and Size report far more than it
// holds (1<<40, or math.MaxInt where int is 32 bits). Its size must not
// be trusted: only the standard in-memory readers and regular files
// give initialCap a size.
type lyingLen struct{ io.Reader }

func (lyingLen) Len() int    { return int(min(1<<40, math.MaxInt)) }
func (lyingLen) Size() int64 { return 1 << 40 }

// A reader with a lying Len or Size allocates about as much as a reader
// with no size (issue #95 review comment 2207: it allocated 256 MiB for
// a 5 KB file, and with MaxFileSize at its largest ran out of memory).
func TestReadLyingLen(t *testing.T) {
	b := mustWrite(t, sample())
	measure := func(r io.Reader, opt *ReadOptions) uint64 {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_, err := Read(r, opt)
		runtime.ReadMemStats(&m1)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		return m1.TotalAlloc - m0.TotalAlloc
	}
	plain := measure(io.MultiReader(bytes.NewReader(b)), nil)
	for _, opt := range []*ReadOptions{nil, {MaxFileSize: math.MaxInt64}} {
		for name, r := range map[string]io.Reader{
			"lying Len":           lyingLen{bytes.NewReader(b)},
			"section 1<<40 bound": io.NewSectionReader(bytes.NewReader(b), 0, 1<<40),
		} {
			got := measure(r, opt)
			t.Logf("file %d bytes: plain reader allocated %d, %s %d (opt %+v)", len(b), plain, name, got, opt)
			if lim := plain + plain/4 + 1<<16; got > lim {
				t.Errorf("%s allocated %d bytes, want about the %d of a plain reader (at most %d)", name, got, plain, lim)
			}
		}
	}
}

// An object map whose second section goes on from the first, as Write made
// it until radgo 0.3.2, lists handles twice when read from 0 again.
func TestReadObjectMapTwice(t *testing.T) {
	b := mustWrite(t, sample())
	r := []byte{0, 6, 1, 0, 1, 0} // handle 1 at offset 0, then handle 2
	r = append(r, 0, 0, 0, 6, 1, 0, 1, 0, 0, 0, 0, 2, 0, 0)
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.objectMap(r, nil); n != 4 || err != nil {
		t.Fatalf("counting pass: %d, %v", n, err)
	}
	if _, err := f.objectMap(r, map[uint64]int{}); !errors.Is(err, ErrFormat) {
		t.Fatalf("handle listed twice: %v, want ErrFormat", err)
	}
}
