package dwg

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// newerVersions are those with Unicode strings.
var newerVersions = []Version{r2007, r2010, r2013, r2018}

func mustBuild(t testing.TB, d *drawing.Drawing, v Version) []byte {
	t.Helper()
	b, err := build(d, v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sectionsOf reads the named sections.
func sectionsOf(c sectionReader, names []string) (secs []*section, err error) {
	for _, name := range names {
		data, err := c.section(name)
		if err != nil {
			return nil, err
		}
		secs = append(secs, &section{name: name, data: data})
	}
	return secs, nil
}

func TestReadNewerRoundTrip(t *testing.T) {
	t.Parallel()
	for _, v := range newerVersions {
		t.Run(string(v), func(t *testing.T) {
			testReadRoundTrip(t, v, func(d *drawing.Drawing) []byte { return mustBuild(t, d, v) })
		})
		t.Run(string(v)+" vertices", func(t *testing.T) {
			testReadRoundTrip(t, v, func(d *drawing.Drawing) []byte {
				b, err := buildWith(d, v, true)
				if err != nil {
					t.Fatal(err)
				}
				return b
			})
		})
	}
}

// Every object the writer builds, decoded by its type, ends where its data,
// strings and handles do.
func TestNewerObjects(t *testing.T) {
	t.Parallel()
	for _, v := range newerVersions {
		for name, d := range writerDrawings() {
			if !sampled(8, string(v), name) {
				continue
			}
			f, err := readDWG(mustBuild(t, d, v))
			if err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
			if _, err := f.toDrawing(); err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
			if err := f.verifyAll(); err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
		}
	}
}

// Files of R2010 and R2013 with a maintenance version up to 3 have one long
// for the size of the header and classes sections, not two. Write makes the
// other form only.
func TestReadShortSizes(t *testing.T) {
	for _, v := range []Version{R2010, R2013} {
		secs := r2004Sections(t, mustWriteAs(t, sample(), v))
		for _, s := range secs {
			if s.name != secHeader && s.name != secClasses {
				continue
			}
			size := int(le32(s.data[16:]))
			if le32(s.data[20:]) != 0 {
				t.Fatalf("%s: high half of the size %#x", v, le32(s.data[20:]))
			}
			body := append(bytes.Clone(s.data[16:20]), s.data[24:24+size]...)
			crc := crc8(crcSeedSection, body)
			s.data = append(append(append(bytes.Clone(s.data[:16]), body...), byte(crc), byte(crc>>8)), s.data[24+size+2:]...)
		}
		b := mustContainerAs(t, secs, v)
		b[0x0B] = 3
		got, err := Read(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if len(got.Entities) != len(sample().Entities) {
			t.Errorf("%s: %d entities", v, len(got.Entities))
		}
	}
}

func TestReadCorruptNewer(t *testing.T) {
	t.Parallel()
	for _, v := range newerVersions {
		t.Run(string(v), func(t *testing.T) {
			t.Parallel()
			testReadCorrupt(t, v)
		})
	}
}

// FuzzReadNewer is FuzzReadR2004 for the versions after it; the high bits of
// the first number pick the version.
func FuzzReadNewer(f *testing.F) { fuzzReadSections(f, newerVersions...) }

// What a file of a later version costs Read. Without its 256 bytes for texts
// a linetype costs a little more for its bytes than in R2004.
func TestReadCostNewer(t *testing.T) {
	for _, v := range newerVersions {
		if testing.Short() && v != r2007 && v != r2018 {
			continue
		}
		t.Run(string(v), func(t *testing.T) { testReadCost(t, v, 33) })
	}
}

// Strings of R2007 and later are UTF-16. Escapes in them count too.
func TestNewerStrings(t *testing.T) {
	t.Parallel()
	const s = "Ø 12 é Ω 漢字 \U0001F600"
	d := &drawing.Drawing{
		Layers:     []drawing.Layer{{Name: "Wände \U0001F600", ACI: 3}},
		TextStyles: []drawing.TextStyle{{Name: "Überschrift", FontFile: "schrift-ß.ttf", Family: "Ελληνικά", Bold: true, Italic: true}},
		Linetypes:  []drawing.Linetype{{Name: "Strichpunkt·", Description: "— · —", Pattern: []float64{1, -1}}},
		Entities: []drawing.Entity{&drawing.Text{Style: drawing.Style{Layer: "Wände \U0001F600"}, TextStyle: "Überschrift", Height: 1, Value: s},
			&drawing.Text{Height: 1, Value: strings.Repeat("ü", 4000)}}, // its size takes two shorts
	}
	for _, v := range newerVersions {
		b := mustBuild(t, d, v)
		got, err := Read(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.TextStyles, d.TextStyles) || !reflect.DeepEqual(got.Linetypes, d.Linetypes) || got.Layers[1].Name != d.Layers[0].Name {
			t.Errorf("%s: %+v %+v %+v", v, got.TextStyles, got.Linetypes, got.Layers)
		}
		for i, e := range d.Entities {
			want, text := e.(*drawing.Text), got.Entities[i].(*drawing.Text)
			if text.Value != want.Value || text.Layer != want.Layer || text.TextStyle != want.TextStyle {
				t.Errorf("%s: text %d: %.40q on %q in %q", v, i, text.Value, text.Layer, text.TextStyle)
			}
		}
	}
}

// TestWideTextEnd: the size field after the strings is not read as more of them.
func TestWideTextEnd(t *testing.T) {
	var w bitWriter
	for range 85 {
		w.bs(0)
	}
	end := w.pos()
	w.rs(0x00AA) // two bits 10 at a time: empty strings, if it were text
	w.rl(0xAAAAAAAA)
	for name, read := range map[string]func(*bitReader){
		"read": func(r *bitReader) { r.wideText() },
		"skip": (*bitReader).skipWideText,
	} {
		r := &bitReader{}
		r.setStrings(&bitReader{b: w.bytes(), end: end})
		n := 0
		for ; r.err == nil && n < 200; n++ {
			read(r)
		}
		if n != 86 {
			t.Errorf("%s: stopped at text %d, want 86", name, n)
		}
	}
}

func TestUTF16(t *testing.T) {
	for want, us := range map[string][]uint16{
		"aé漢":          {'a', 0xE9, 0x6F22},
		"\U0001F600x":  {0xD83D, 0xDE00, 'x'},
		"\uFFFDa":      {0xD83D, 'a'},
		"a\uFFFD":      {'a', 0xDE00},
		"b\uFFFD":      {'b', 0xD83D},
		"\uFFFD\u00e9": {0xD83D, 0xE9},
		"":             {},
	} {
		w := &bitWriter{}
		w.bit(true)
		for _, u := range us {
			w.rs(u)
		}
		r := &bitReader{b: w.bytes(), p: 1}
		if got := r.utf16(len(us)); got != want || r.err != nil {
			t.Errorf("%x: %q, %v, want %q", us, got, r.err, want)
		}
	}
}

func TestObjectType(t *testing.T) {
	for _, typ := range []int{0, 1, typeLine, 0xFF, 0x1F0, 500, 0x2EF, 0x2F0, 0x7FFF, 0x100} {
		w := &bitWriter{}
		w.ot(typ)
		if r := (&bitReader{b: w.bytes()}); r.ot() != typ || r.err != nil || r.p != w.pos() {
			t.Errorf("type %#x: %d bits read of %d, %v", typ, r.p, w.pos(), r.err)
		}
	}
}

// A BLL has three bits for its count of bytes, always.
func TestBitLongLong(t *testing.T) {
	for _, c := range []struct {
		bits string
		want uint64
	}{{"000", 0}, {"001" + "00000101", 5}, {"010" + "00000001" + "00000010", 0x201}} {
		r := &bitReader{b: bitsFrom(c.bits)}
		if got := r.bll(); got != c.want || r.err != nil || r.p != len(c.bits) {
			t.Errorf("%s: %#x, %d bits, %v", c.bits, got, r.p, r.err)
		}
	}
}

func TestSplitStrings(t *testing.T) {
	file := func(data, str int, tail func(w *bitWriter)) *bitWriter {
		w := &bitWriter{}
		for i := 0; i < data+str; i++ {
			w.bit(false)
		}
		tail(w)
		return w
	}
	const big = 0x12345
	for name, c := range map[string]struct {
		w    *bitWriter
		data int // -1 for an error
		str  int // -1 for none
	}{
		"none":         {file(9, 0, func(w *bitWriter) { w.bit(false) }), 9, -1},
		"nothing else": {file(0, 0, func(w *bitWriter) { w.bit(false) }), 0, -1},
		"some":         {file(9, 20, func(w *bitWriter) { w.rs(20); w.bit(true) }), 9, 20},
		"empty":        {file(9, 0, func(w *bitWriter) { w.rs(0); w.bit(true) }), 9, 0},
		"many": {file(9, big, func(w *bitWriter) {
			w.rs(big >> 15)
			w.rs(big&0x7FFF | 0x8000)
			w.bit(true)
		}), 9, big},
		"all":              {file(0, 20, func(w *bitWriter) { w.rs(20); w.bit(true) }), 0, 20},
		"one too many":     {file(0, 20, func(w *bitWriter) { w.rs(21); w.bit(true) }), -1, 0},
		"far too many":     {file(9, 20, func(w *bitWriter) { w.rs(0xFFFF); w.rs(0xFFFF); w.bit(true) }), -1, 0},
		"no size":          {file(3, 0, func(w *bitWriter) { w.bit(true) }), -1, 0},
		"half a size":      {file(0, 0, func(w *bitWriter) { w.rs(0x8001); w.bit(true) }), -1, 0},
		"nothing, not a B": {file(0, 0, func(w *bitWriter) {}), -1, 0},
	} {
		data, str, err := splitStrings(c.w.bytes(), c.w.pos())
		switch {
		case c.data < 0:
			if err == nil {
				t.Errorf("%s: no error", name)
			}
		case err != nil || data != c.data || (str == nil) != (c.str < 0) || str != nil && (str.p != data || str.end-str.p != c.str):
			t.Errorf("%s: %d, %+v, %v", name, data, str, err)
		}
	}
	if _, _, err := splitStrings([]byte{0}, 9); err == nil {
		t.Error("an end past the data: no error")
	}
}

// LWPOLYLINE of R2010 and later may give each vertex a number.
func TestReadVertexIDs(t *testing.T) {
	t.Parallel()
	ps := []drawing.Point{{X: 1, Y: 2}, {X: 11, Y: 2}, {X: 11, Y: 7.25}}
	for _, v := range newerVersions {
		if v < r2010 {
			continue // TestReadLwpolyline has them
		}
		b, line, layer := lineFileAs(t, v)
		for ids, want := range map[int32]error{3: nil, 2: ErrFormat, 4: ErrFormat, -1: ErrFormat, math.MaxInt32: ErrFormat} {
			p := replace(t, b, line, lwObject(v, typeLwpolyline, line, layer, func(w *bitWriter) {
				w.bs(lwIDs | lwBulges)
				w.bl(3)
				w.bl(3)
				w.bl(ids)
				lwPoints(w, ps...)
				for i := 0; i < 3; i++ {
					w.bd(0.5)
				}
				for i := int32(0); i < min(ids, 4); i++ {
					w.bl(i * 1000)
				}
			}))
			d, err := Read(bytes.NewReader(p), nil)
			if !errors.Is(err, want) || want == nil && err != nil {
				t.Errorf("%s, %d numbers: %v, want %v", v, ids, err, want)
				continue
			}
			if err == nil {
				if vs := d.Entities[0].(*drawing.Polyline).Vertices; len(vs) != 3 || vs[2] != (drawing.Vertex{P: ps[2], Bulge: 0.5}) {
					t.Errorf("%s: %+v", v, vs)
				}
			}
		}
	}
}

// An entity of a colour book refers to a colour object, and keeps the index
// beside it if that object is no use.
func TestReadBookColor(t *testing.T) {
	t.Parallel()
	const teal = 0x018081
	for _, v := range newerVersions {
		b, line, layer := lineFileAs(t, v)
		color := uint64(1 << 30)
		file := func(book uint64, fields func(w *bitWriter)) []byte {
			bu := &builder{ver: v}
			o := bu.newObject(typeLine, line, nil)
			m := &o.main
			m.bit(false)
			m.bb(entMspace)
			m.bl(0)
			o.noXdict()
			o.noData()
			m.bs(-0x8000 | encReference | 30) // no RGB value follows
			m.bd(1)
			m.bb(0)
			m.bb(0)
			m.bb(0)
			m.rc(0)
			if v >= r2010 {
				m.bits(0, 3)
			}
			m.bs(0)
			m.rc(lwCodeByLayer)
			m.bit(true)
			m.rd(0)
			m.dd(5, 0)
			m.rd(0)
			m.dd(6, 0)
			m.bt(0)
			m.beDefault()
			o.hs.handle(hardPointer, book)
			o.hs.handle(hardPointer, layer)
			c := bu.newPlainObject(502, color, nil) // renamed below
			fields(&c.main)
			c.ownerAndXdict(0)
			cut := func(p []byte) []byte { _, k, _ := readMS(p); return p[k : len(p)-2] }
			return craft(t, b, map[uint64][]byte{line: cut(o.finish()), color: cut(c.finish())}, 0, 0)
		}
		good := func(w *bitWriter) {
			w.bs(0)
			w.bl(int32(teal))
			w.rc(3)
			w.text([]byte("TEAL"))
			w.text([]byte("A BOOK"))
		}
		index := drawing.Style{Layer: "L", Lineweight: drawing.LineweightByLayer, ACI: 30, Color: drawing.ACIColor(30)}
		want := index
		want.Color, want.TrueColor = drawing.Color{R: 1, G: 0x80, B: 0x81}, true
		for name, c := range map[string]struct {
			p    []byte
			want drawing.Style
		}{
			"book":           {file(color, good), want},
			"cut off":        {file(color, func(w *bitWriter) { w.bs(0) }), index},
			"missing object": {file(color+1, good), index},
			"no handle":      {file(0, good), index},
			"another object": {file(layer, good), index},
		} {
			f, err := parseFile(c.p, readLimits(nil), false)
			if err != nil {
				t.Fatal(err)
			}
			f.classes[502] = rdClass{dxf: "DBCOLOR"}
			d, err := f.toDrawing()
			if err != nil {
				t.Errorf("%s, %s: %v", v, name, err)
				continue
			}
			if st := *d.Entities[0].EntityStyle(); st != c.want {
				t.Errorf("%s, %s: %+v, want %+v", v, name, st, c.want)
			}
		}
	}
}

// Objects whose streams do not fit in them are refused.
func TestReadHostileStreams(t *testing.T) {
	for _, v := range newerVersions {
		b, line, layer := lineFileAs(t, v)
		f, err := parseFile(b, readLimits(nil), false)
		if err != nil {
			t.Fatal(err)
		}
		style := f.hv("TEXTSTYLE")
		text := func(edit func(o *object)) []byte {
			bu := &builder{ver: v}
			o := bu.newEntity(typeText, line, &entityCommon{mode: entMspace, color: 256, layer: layer, lweight: lwCodeByLayer})
			o.main.rc(0xFF)
			o.main.rd2(1, 2)
			o.main.beDefault()
			o.main.bt(0)
			o.main.rd(2.5)
			edit(o)
			o.hs.handle(hardPointer, style)
			p := o.finish()
			_, k, _ := readMS(p)
			return p[k : len(p)-2]
		}
		str := func(n int, rest ...uint16) func(o *object) {
			return func(o *object) {
				w := &bitWriter{}
				w.bs(int16(n))
				for _, u := range rest {
					w.rs(u)
				}
				o.main.str = w
			}
		}
		handles := func(bits uint64) []byte { // the size of the handles, changed
			p := text(str(1, 'a'))
			_, k, _ := readUMC(p)
			return append(appendUMC(nil, bits), p[k:]...)
		}
		for name, c := range map[string]struct {
			data []byte
			ok   bool
		}{
			"right":             {text(str(1, 'a')), true},
			"no strings":        {text(func(*object) {}), true},
			"a length too long": {text(str(2, 'a')), false},
			"a negative length": {text(str(-1, 'a')), false},
			"no handles":        {handles(0), false},
			"handles only":      {handles(1 << 40), false},
			"handles of 2^62":   {handles(1 << 61), false},
		} {
			_, err := Read(bytes.NewReader(replace(t, b, line, c.data)), nil)
			if c.ok && err != nil || !c.ok && !errors.Is(err, ErrFormat) {
				t.Errorf("%s, %s: %v", v, name, err)
			}
		}
	}
}
