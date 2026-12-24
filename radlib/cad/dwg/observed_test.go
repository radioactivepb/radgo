package dwg

import (
	"bytes"
	"encoding/hex"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The values here were read from drawings AutoCAD 2004 saved in the
// AutoCAD 2000 format on 2026-12-23 (PROVENANCE.md, "Observed").

// secondHeader gives the bytes AutoCAD wrote for one of them, but for
// the eight bytes after the CRC.
func TestSecondHeaderObserved(t *testing.T) {
	want, _ := hex.DecodeString("D47B21CE28939FBF53244009123CAA01" +
		"6F00000009D540001050CC4C0C4D4000" +
		"00000003C05191E00418003B46000008" +
		"0080000045B480000014040000089654" +
		"00006440E812815615ED0E0100BD0101" +
		"3901022F010331" + "01042B010533010634" +
		"010729010835010937010AAC010B2301" + "0C40010D3F138E" + "0000000000000000" +
		"2B84DE31D76C6040ACDBBFF6EDC355FE")
	start := append([]byte("AC1015"), 0, 0, 0, 0, 0, 0x0F, 1, 0xDC, 0, 0, 0, 25, 0, 30, 0)
	got := secondHeader(0x5527, start,
		[][2]int{{0x463B, 0x220}, {0x485B, 0x105}, {0x5496, 0x91}, {}, {}, {0x61, 0x7B}},
		[14]uint64{0xBD, 0x39, 0x2F, 0x31, 0x2B, 0x33, 0x34, 0x29, 0x35, 0x37, 0xAC, 0x23, 0x40, 0x3F})
	if !bytes.Equal(got, want) {
		t.Fatalf("got\n% X\nwant\n% X", got, want)
	}
}

// The extended data of a TrueType text style, whose code page is
// big-endian. With the bytes the other way round it reads as page 7680.
func TestStyleEEDObserved(t *testing.T) {
	want, _ := hex.DecodeString("0005001E417269616C4722000002")
	if got := eedLong(eedString(nil, []byte("Arial"), 30), 0x2000022); !bytes.Equal(got, want) {
		t.Fatalf("got % X, want % X", got, want)
	}
}

// Values in whole files where the spec is silent or differs from what
// AutoCAD writes.
func TestObjectsObserved(t *testing.T) {
	d := &drawing.Drawing{Units: drawing.Millimeters, Max: drawing.Point{X: 100, Y: 50}}
	d.Entities = []drawing.Entity{&drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: drawing.Point{X: 1}}, {P: drawing.Point{X: 1, Y: 1}}}}}}
	b, err := build(d, R2000)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	// Between the classes and the first object, and in the empty preview.
	if c := f.recs[1]; le32(b[c[0]+c[1]:]) != 0x0DCA {
		t.Errorf("long after the classes % x", b[c[0]+c[1]:][:4])
	}
	if i := bytes.Index(b, sentImageStart[:]); i < 0 || le32(b[i+16:]) != 1 {
		t.Errorf("no preview area of size 1 (at %d)", i)
	}
	n := map[int]int{}
	for _, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			t.Fatal(err)
		}
		n[o.typ]++
		r := o.main
		switch o.typ {
		case typeDimstyleCtl: // count, then a byte 0
			if c, x := r.bl(), r.rc(); c != 1 || x != 0 || r.err != nil {
				t.Errorf("DIMSTYLE control: %d entries, then %d, %v", c, x, r.err)
			}
		case typeMlinestyle: // both elements BYLAYER
			r.text()
			r.text()
			r.bs()
			r.bs()
			r.bd()
			r.bd()
			if c := r.rc(); c != 2 {
				t.Fatalf("%d multiline elements", c)
			}
			for i := 0; i < 2; i++ {
				r.bd()
				r.bs()
				if v := r.bs(); v != 32767 || r.err != nil {
					t.Errorf("multiline linetype index %d, %v", v, r.err)
				}
			}
		case typeLayer: // on, plotted, default weight: AutoCAD writes 1008
			r.text()
			r.bit()
			r.bs()
			r.bit()
			if v := r.bs(); v != 1008 {
				t.Errorf("layer flags %d, want 1008", v)
			}
		}
	}
	if n[typeHatch] != 1 {
		t.Errorf("%d objects of type 0x4E (HATCH)", n[typeHatch])
	}
}

// The lineweight codes of a drawing with every weight.
func TestLineweightCodesObserved(t *testing.T) {
	for i, w := range drawing.Lineweights() {
		if got := lineweightCode(&drawing.Style{Lineweight: w, Hairline: w == 0}); int(got) != i {
			t.Errorf("weight %d: code %d, want %d", w, got, i)
		}
	}
	for w, want := range map[int]byte{drawing.LineweightByLayer: 29, drawing.LineweightByBlock: 30, 0: 31} {
		if got := lineweightCode(&drawing.Style{Lineweight: w}); got != want {
			t.Errorf("weight %d: code %d, want %d", w, got, want)
		}
	}
}

// Handle offsets of the object map have no sign: AutoCAD writes 107 as 6B.
func TestReadUMC(t *testing.T) {
	for want, in := range map[uint64][]byte{107: {0x6B}, 1: {1}, 128: {0x80, 1}, 0x3FFF: {0xFF, 0x7F}} {
		if v, n, err := readUMC(in); v != want || n != len(in) || err != nil {
			t.Errorf("% x: %d, %d, %v, want %d", in, v, n, err, want)
		}
	}
	m := map[uint64]int{}
	f := &rdFile{b: make([]byte, 100), backed: 100, lim: readLimits(nil)}
	if _, err := f.objectMap([]byte{0, 4, 0x6B, 1, 0, 0, 0, 2, 0, 0}, m); err != nil || m[107] != 1 {
		t.Errorf("object map with handle 6B: %v, %v", m, err)
	}
	if _, _, err := readUMC([]byte{0x80}); err == nil {
		t.Error("cut short: no error")
	}
}

// The second header's 14 handles name the objects AutoCAD names there, in
// its order.
func TestSecondHeaderHandles(t *testing.T) {
	b, err := build(sample(), R2000)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	r := &bitReader{b: b[bytes.Index(b, sentSecondStart[:])+20:]}
	r.bl()
	for i := 0; i < 13; i++ {
		r.rc()
	}
	r.bs()
	r.rc()
	r.rc()
	for n := r.bl(); n > 0; n-- {
		r.rc()
		r.bl()
		r.bl()
	}
	// The first is the next free handle, the last three dictionaries: the
	// named objects, the multiline styles and the groups.
	want := []int{0, typeBlockControl, typeLayerControl, typeStyleControl, typeLtypeControl, typeViewControl, typeUCSControl,
		typeVportControl, typeAppidControl, typeDimstyleCtl, typeVpEntCtl, typeDictionary, typeDictionary, typeDictionary}
	if n := int(r.bs()); n != len(want) {
		t.Fatalf("%d handles", n)
	}
	var hs []uint64
	for i, typ := range want {
		n := r.rc()
		if x := int(r.rc()); x != i {
			t.Fatalf("handle %d has index %d", i, x)
		}
		var h uint64
		for ; n > 0; n-- {
			h = h<<8 | uint64(r.rc())
		}
		hs = append(hs, h)
		if got := f.objs[h].typ; got != typ {
			t.Errorf("handle %d is %X, of type %#x, want %#x", i, h, got, typ)
		}
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, o := range f.objs {
		if o.typ == typeMlinestyle && o.owner != hs[12] {
			t.Errorf("handle 12 is %X, the multiline styles are in %X", hs[12], o.owner)
		}
	}
}

// Each object map section starts from handle 0 and offset 0. AutoCAD 2004
// does not open a file whose offsets go on from the section before.
func TestObjectMapSections(t *testing.T) {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	for i := 0; i < 3000; i++ {
		d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: 1, Y: float64(i)}})
	}
	b, err := build(d, R2000)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	om := b[f.recs[2][0]:]
	sections, last := 0, uint64(0)
	for {
		size := int(om[0])<<8 | int(om[1])
		if size == 2 {
			break
		}
		h, k, err := readUMC(om[2:])
		if err != nil {
			t.Fatal(err)
		}
		loc, _, err := readMC(om[2+k:])
		if err != nil {
			t.Fatal(err)
		}
		if h <= last || f.omap[h] != int(loc) {
			t.Errorf("section %d starts at handle %X, offset %#x; that object is at %#x", sections, h, loc, f.omap[h])
		}
		last = h
		sections++
		om = om[size+2:]
	}
	if sections < 3 {
		t.Errorf("%d sections, want 3 or more", sections)
	}
}

// Values of the drawings AutoCAD 2004 saved in its own format on 2026-12-24
// (PROVENANCE.md, "R2004 drawings").
func TestR2004Observed(t *testing.T) {
	// The colours of layers, and of an entity with a true colour, whose
	// index AutoCAD chose.
	purple := drawing.Color{R: 128, G: 64, B: 160}
	for _, c := range []struct {
		name  string
		write func(w *bitWriter)
		want  uint32
	}{
		{"ByLayer", func(w *bitWriter) { w.bl(int32(aciValue(256))) }, 0xC0000000},
		{"ByBlock", func(w *bitWriter) { w.bl(int32(aciValue(0))) }, 0xC1000000},
		{"RGB", func(w *bitWriter) { w.bl(int32(rgbValue(purple))) }, 0xC28040A0},
		{"index", func(w *bitWriter) { w.bl(int32(aciValue(7))) }, 0xC3000007},
	} {
		w := &bitWriter{ver: R2004}
		c.write(w)
		r := &bitReader{b: append(w.bytes(), make([]byte, 8)...)}
		if v := uint32(r.bl()); v != c.want || r.err != nil {
			t.Errorf("%s: %X, %v, want %X", c.name, v, r.err, c.want)
		}
	}
	w := &bitWriter{ver: R2004}
	w.enc(205, &purple)
	r := &bitReader{b: append(w.bytes(), make([]byte, 8)...)}
	if i, v := uint16(r.bs()), uint32(r.bl()); i != 0x80CD || v != 0xC28040A0 {
		t.Errorf("entity colour %X %X, want 80CD C28040A0", i, v)
	}

	// Whole files: the types that classes have in R2000, and the flags of an
	// open and a closed polyline with bulges, whose bits no nolinks precedes.
	d := &drawing.Drawing{Units: drawing.Millimeters}
	for _, closed := range []bool{false, true} {
		d.Entities = append(d.Entities, &drawing.Polyline{Closed: closed, Vertices: []drawing.Vertex{{Bulge: 1}, {P: drawing.Point{X: 5}}}})
	}
	f, err := readDWG(mustWriteAs(t, d, R2004))
	if err != nil {
		t.Fatal(err)
	}
	n, flags := map[int]int{}, map[int16]int{}
	for _, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil {
			t.Fatal(err)
		}
		n[o.typ]++
		if o.typ == 0x4D {
			flags[o.main.bs()]++
		}
	}
	if n[0x50] != 1 || n[0x52] != 2 || n[500] != 1 || flags[0x110] != 1 || flags[0x310] != 1 {
		t.Errorf("types %v, polyline flags %v", n, flags)
	}

	// The header names the dictionaries of materials and of colours, in this
	// order.
	o, err := f.obj(f.hv("DICT_NAMED"), typeDictionary)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, o.main.bl())
	o.main.bs()
	o.main.rc()
	for i := range names {
		names[i] = string(o.main.text())
	}
	for _, name := range names {
		h := o.ref(2).h
		if want, ok := map[string]uint64{"ACAD_MATERIAL": f.hv("DICT_MATERIALS"), "ACAD_COLOR": f.hv("DICT_COLORS")}[name]; ok && h != want {
			t.Errorf("%s is %X, the header has %X", name, h, want)
		}
	}

	// An object map section of 2033 bytes, one more than the spec allows.
	om := []byte{0x07, 0xF1, 0x81, 0, 0x01}
	for len(om) < 2033 {
		om = append(om, 1, 1)
	}
	om = append(om, 0, 0, 0, 2, 0, 0)
	m := map[uint64]int{}
	rd := &rdFile{b: make([]byte, 1<<16), backed: 1 << 16, lim: readLimits(nil)}
	if _, err := rd.objectMap(om, m); err != nil || len(m) != 1015 {
		t.Errorf("object map section of 2033 bytes: %d objects, %v", len(m), err)
	}
}
