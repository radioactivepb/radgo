package dwg

import (
	"bytes"
	"cmp"
	"errors"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Each test here shows one fault of the readers that files of AutoCAD
// brought out, in a file made by the package's own writer. All but
// TestFindingControl and TestFindingOLEFrames FAIL until the fault is fixed;
// the comment says what AutoCAD writes.

// commonFields are the values of an entity's common data (§20.4.1 pp.
// 104-107) that lineWith changes.
type commonFields struct {
	typ       int    // typeLine if 0
	image     []byte // a graphic image
	nolinks   bool   // R2000
	color     func(w *bitWriter)
	book      bool // a null colour handle
	plotStyle uint64
	lweight   int // by layer if 0
	layerCode int // the code of the layer's handle, hardPointer if 0
}

// lineWith gives the one line of a file of lineFileAs other common data. The
// line goes from 0,0 to 5,6.
func lineWith(t *testing.T, ver Version, c commonFields) []byte {
	t.Helper()
	b, line, layer := lineFileAs(t, ver)
	w := &bitWriter{ver: ver}
	w.bs(int16(cmp.Or(c.typ, typeLine)))
	at := w.pos()
	w.rl(0)
	w.handle(0, line)
	w.bs(0) // extended data
	w.bit(c.image != nil)
	if c.image != nil {
		w.rl(uint32(len(c.image)))
		w.rawBytes(c.image)
	}
	w.bb(entMspace)
	w.bl(0) // reactors
	if ver >= R2004 {
		w.bit(true) // no dictionary
	} else {
		w.bit(c.nolinks)
	}
	if c.color != nil {
		c.color(w)
	} else {
		w.bs(256)
	}
	w.bd(1)
	w.bb(0)
	if c.plotStyle != 0 {
		w.bb(3)
	} else {
		w.bb(0)
	}
	w.bs(0)
	w.rc(byte(cmp.Or(c.lweight, lwCodeByLayer)))
	w.bit(true) // no Z
	w.rd(0)
	w.dd(5, 0)
	w.rd(0)
	w.dd(6, 0)
	w.bt(0)
	w.beDefault()
	end := w.pos()
	if ver < R2004 {
		w.handle(hardOwner, 0) // dictionary
		if !c.nolinks {
			w.handle(softPointer, 0)
			w.handle(softPointer, 0)
		}
	}
	if c.book {
		w.handle(hardPointer, 0)
	}
	switch c.layerCode {
	case 0:
		w.handle(hardPointer, layer)
	case 0xA:
		w.handle(0xA, layer-line)
	case 0xC:
		w.handle(0xC, line-layer)
	}
	if c.plotStyle != 0 {
		w.handle(hardPointer, c.plotStyle)
	}
	for w.pos()%8 != 0 {
		w.bit(false)
	}
	w.patch32(at, uint32(end))
	if ver < R2004 {
		return relocate(t, b, line, w.bytes())
	}
	return replace(t, b, line, w.bytes())
}

// readLine reads a file of lineWith and checks the line and its layer.
func readLine(t *testing.T, b []byte) *drawing.Line {
	t.Helper()
	d, err := Read(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entities) != 1 {
		t.Fatalf("%d entities, want 1", len(d.Entities))
	}
	l, ok := d.Entities[0].(*drawing.Line)
	if !ok || l.P2 != (drawing.Point{X: 5, Y: 6}) || l.Layer != "L" {
		t.Fatalf("got %+v, want a line to 5,6 on layer L", d.Entities[0])
	}
	return l
}

// The file that lineWith changes reads, so that the tests below show their
// fault and nothing else.
func TestFindingControl(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		readLine(t, lineWith(t, v, commonFields{}))
	}
}

// Classes of R2004 files have the DWG version and the maintenance version as
// BL, as later files do, not BS (§10.2 p. 85). The two are the same for
// values to 255, so files of AutoCAD 2004 read; later programs write larger
// ones, and the classes after that are lost.
func TestFindingR2004ClassVersions(t *testing.T) {
	b := mustWriteAs(t, &drawing.Drawing{}, R2004)
	secs := r2004Sections(t, b)
	for _, s := range secs {
		if s.name != secClasses {
			continue
		}
		w := &bitWriter{ver: R2004}
		w.bs(500 + numClasses - 1)
		w.rc(0)
		w.rc(0)
		w.bit(true)
		for i, c := range classDefs {
			w.bs(int16(500 + i))
			w.bs(0)
			w.text([]byte("ObjectDBX Classes"))
			w.text([]byte(c.cpp))
			w.text([]byte(c.dxf))
			w.bit(false)
			w.bs(0x1F3)
			w.bl(1)
			w.bl(33)
			w.bl(286) // over 255
			w.bl(0)
			w.bl(0)
		}
		s.data = sizedSection(sentClassesStart, sentClassesEnd, w.bytes(), false)
	}
	if _, err := Read(bytes.NewReader(mustContainerAs(t, secs, R2004)), nil); err != nil {
		t.Errorf("maintenance version 286: %v", err)
	}
}

// A table's control object may list null handles, where an entry was
// deleted, in files of every version. Read skips them from R2007 on only.
func TestFindingNullControlEntries(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		for _, name := range []string{"LAYER_CONTROL", "STYLE_CONTROL", "LTYPE_CONTROL"} {
			b, _, _ := lineFileAs(t, v)
			f, err := readDWG(b)
			if err != nil {
				t.Fatal(err)
			}
			h := f.hv(name)
			o, err := f.obj(h, -1)
			if err != nil {
				t.Fatal(err)
			}
			extra := 0
			if name == "LTYPE_CONTROL" {
				extra = 2
			}
			hs, hard, err := f.control(h, o.typ, extra)
			if err != nil {
				t.Fatal(err)
			}
			data := rebuild(t, b, h, nil, func(w *bitWriter, _ *rdObj) { w.bl(int32(len(hs) + 1)) }, func(w *bitWriter, _ *rdObj) {
				w.handle(softPointer, 0) // owner
				if v < R2004 {
					w.handle(hardOwner, 0) // dictionary
				}
				w.handle(softOwner, 0) // the deleted entry
				for _, h := range hs {
					w.handle(softOwner, h)
				}
				for _, h := range hard {
					w.handle(hardOwner, h)
				}
			})
			if v < R2004 {
				b = relocate(t, b, h, data)
			} else {
				b = replace(t, b, h, data)
			}
			if _, err := Read(bytes.NewReader(b), nil); err != nil {
				t.Errorf("%s %s: %v", v, name, err)
			}
		}
	}
}

// A table's control object may name an object the file does not have, seen in
// a R2018 file that AutoCAD opens: a style, a block and 87 linetypes. Read
// refuses the whole file, although no entity uses them.
func TestFindingMissingControlEntries(t *testing.T) {
	for _, v := range append([]Version{R2004}, newerVersions...) {
		b := mustBuild(t, &drawing.Drawing{
			Linetypes: []drawing.Linetype{{Name: "Unused", Pattern: []float64{1, -1}}},
			Entities:  []drawing.Entity{&drawing.Line{P2: drawing.Point{X: 1}}},
		}, v)
		f, err := readDWG(b)
		if err != nil {
			t.Fatal(err)
		}
		hs, _, err := f.control(f.hv("LTYPE_CONTROL"), typeLtypeControl, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hs {
			if o, err := f.obj(h, typeLtype); err != nil {
				t.Fatal(err)
			} else if o.tableEntry(0) == "Unused" {
				delete(f.omap, h)
			}
		}
		var locs []objectLoc
		for h, at := range f.omap {
			locs = append(locs, objectLoc{h, at})
		}
		slices.SortFunc(locs, func(a, b objectLoc) int { return cmp.Compare(a.handle, b.handle) })
		secs := r2004Sections(t, b)
		for _, s := range secs {
			if s.name == secHandles {
				s.data = encodeObjectMap(locs)
			}
		}
		if d, err := Read(bytes.NewReader(mustContainerAs(t, secs, v)), nil); err != nil {
			t.Errorf("%s: %v", v, err)
		} else if len(d.Entities) != 1 {
			t.Errorf("%s: %d entities, want 1", v, len(d.Entities))
		}
	}
}

// AutoCAD 2016 and later end the strings of R2000 and R2004 files with a zero
// byte, which their length counts. Read makes it part of the name.
func TestFindingStringsEndWithZero(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		b, _, layer := lineFileAs(t, v)
		data := rebuild(t, b, layer, nil, func(w *bitWriter, o *rdObj) {
			r := *o.main
			w.text([]byte(r.text() + "\x00"))
			copyBits(w, r.b, r.p, o.end)
		}, nil)
		if v < R2004 {
			b = relocate(t, b, layer, data)
		} else {
			b = replace(t, b, layer, data)
		}
		d, err := Read(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatal(err)
		}
		if l := d.Entities[0].EntityStyle().Layer; l != "L" {
			t.Errorf("%s: layer %q, want %q", v, l, "L")
		}
	}
}

// AutoCAD counts handles from the object's own in R2000 files as in later
// ones (§2.13 pp. 14-15). Read refuses the file.
func TestFindingR2000RelativeHandles(t *testing.T) {
	_, line, layer := lineFileAs(t, R2000)
	code := 0xA
	if layer < line {
		code = 0xC
	}
	readLine(t, lineWith(t, R2000, commonFields{layerCode: code}))
}

// An entity of a R2000 file with "nolinks" set has no handles of the
// entities before and after it: they are those one less and one more than its
// own (§20.4.1 p. 106). AutoCAD writes this in model space.
func TestFindingR2000ImpliedLinks(t *testing.T) {
	d := &drawing.Drawing{}
	for i := 1; i <= 3; i++ {
		d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: float64(i)}})
	}
	b := mustWriteAs(t, d, R2000)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	mid := ms.first + 1
	if ms.last != ms.first+2 {
		t.Fatalf("entities %X to %X, want three in a row", ms.first, ms.last)
	}
	o, err := f.obj(mid, typeLine)
	if err != nil {
		t.Fatal(err)
	}
	w := &bitWriter{ver: R2000}
	w.bs(typeLine)
	at := w.pos()
	w.rl(0)
	w.handle(0, mid)
	w.bs(0)
	w.bit(false)
	w.bb(entMspace)
	w.bl(0)
	w.bit(true) // nolinks
	w.bs(256)
	w.bd(1)
	w.bb(0)
	w.bb(0)
	w.bs(0)
	w.rc(lwCodeByLayer)
	copyBits(w, o.main.b, o.main.p, o.end)
	end := w.pos()
	w.handle(hardOwner, 0)
	w.handle(hardPointer, o.layer)
	for w.pos()%8 != 0 {
		w.bit(false)
	}
	w.patch32(at, uint32(end))
	got, err := Read(bytes.NewReader(relocate(t, b, mid, w.bytes())), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entities) != 3 {
		t.Errorf("%d entities, want 3", len(got.Entities))
	}
}

// An entity with a plot style of its own: its handle comes last (§20.4.1 p.
// 107). Read refuses the file before R2007.
func TestFindingPlotStyleHandle(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		t.Run(string(v), func(t *testing.T) { readLine(t, lineWith(t, v, commonFields{plotStyle: 0xF})) })
	}
}

// An entity with a graphic image, whose size is an RL to R2007 (§20.4.1 p.
// 105): Read refuses the file. R2007 needs the same RL once Read takes it.
func TestFindingGraphicImage(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		t.Run(string(v), func(t *testing.T) { readLine(t, lineWith(t, v, commonFields{image: make([]byte, 300)})) })
	}
}

// The first of a STYLE's two bits says that it is a shape file and the second
// that its text is vertical, in every version. Before R2007 Read takes them the
// other way round: it leaves out a vertical style, and gives one for a shape
// file that has a name (those of AutoCAD have none).
func TestFindingStyleBits(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		for _, c := range []struct {
			name            string
			shape, vertical bool
			want            int
		}{{"shape file", true, false, 0}, {"vertical", false, true, 1}} {
			b := mustWriteAs(t, &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "a.shx"}}}, v)
			f, err := readDWG(b)
			if err != nil {
				t.Fatal(err)
			}
			hs, _, err := f.control(f.hv("STYLE_CONTROL"), typeStyleControl, 0)
			if err != nil {
				t.Fatal(err)
			}
			h := hs[len(hs)-1]
			data := rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
				r := *o.main
				o.tableEntry(0)
				copyBits(w, r.b, r.p, o.main.p)
				w.bit(c.shape)
				w.bit(c.vertical)
				copyBits(w, r.b, o.main.p+2, o.end)
			}, nil)
			if v < R2004 {
				b = relocate(t, b, h, data)
			} else {
				b = replace(t, b, h, data)
			}
			d, err := Read(bytes.NewReader(b), nil)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, s := range d.TextStyles {
				if s.Name == "S" {
					n++
				}
			}
			if n != c.want {
				t.Errorf("%s, %s: %d styles, want %d", v, c.name, n, c.want)
			}
		}
	}
}

// OLEFRAME (0x2B) and OLE2FRAME (0x4A) are entities in every version. Read
// took them for other objects in R2000 and R2004 files and called the file
// damaged; 638214856 fixed it. Only 0x4A was seen in a file.
func TestFindingOLEFrames(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		for _, typ := range []int{0x2B, 0x4A} {
			_, err := Read(bytes.NewReader(lineWith(t, v, commonFields{typ: typ})), nil)
			if errors.Is(err, ErrFormat) || err != nil && !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s, type %#x: %v, want ErrUnsupported or none", v, typ, err)
			}
		}
	}
}

// A colour of a colour book has no RGB value in the entity in R2004 files
// either: the colour object has it. Read takes the bits after it for one.
// TestReadEntityColor has a book colour with the value, which AutoCAD does
// not write.
func TestFindingR2004BookColor(t *testing.T) {
	l := readLine(t, lineWith(t, R2004, commonFields{
		color: func(w *bitWriter) { w.bs(-0x8000 | encReference | 30) },
		book:  true,
	}))
	if l.ACI != 30 {
		t.Errorf("ACI %d, want 30", l.ACI)
	}
}

// AutoCAD gives an entity with the lineweight code 28 no group 370 in DXF, so
// its weight is that of the layer. Read makes it the default weight.
func TestFindingLineweightCode28(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		if l := readLine(t, lineWith(t, v, commonFields{lweight: 28})); l.Lineweight != drawing.LineweightByLayer {
			t.Errorf("%s: lineweight %d, want by layer", v, l.Lineweight)
		}
	}
}

// AutoCAD writes normals such as 0,0,1.0000000000000002, and 0,0,1 for the
// same entity in DXF. Read wants exactly 0,0,1 and refuses the file.
func TestFindingNearlyUprightNormal(t *testing.T) {
	for _, v := range []Version{R2000, R2004} {
		b, h := oneEntityAs(t, &drawing.Ellipse{MajorAxis: drawing.Point{X: 2}, Ratio: 0.5, EndParam: 1}, v)
		data := rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) {
			r := *o.main
			r.bd3r()
			r.bd3r()
			copyBits(w, r.b, o.main.p, r.p)
			r.bd3r()
			w.bd3(0, 0, 1.0000000000000002)
			copyBits(w, r.b, r.p, o.end)
		}, nil)
		if v < R2004 {
			b = relocate(t, b, h, data)
		} else {
			b = replace(t, b, h, data)
		}
		if _, err := Read(bytes.NewReader(b), nil); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
}

// oneEntityAs is a file with the entity e, and its handle.
func oneEntityAs(t *testing.T, e drawing.Entity, v Version) ([]byte, uint64) {
	t.Helper()
	b := mustWriteAs(t, &drawing.Drawing{Entities: []drawing.Entity{e}}, v)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	if v >= R2004 {
		return b, ms.owned[0]
	}
	return b, ms.first
}

// The BLOCK HEADER of an external reference has no count of the objects it
// owns, and none of their handles, in R2004 files and later (§20.4.52 pp.
// 158-160 has the condition). Read does not meet it yet, as it reads only the
// headers of model space and the sheets; blocks need it.
func TestFindingXrefBlockHeader(t *testing.T) {
	b := mustWriteAs(t, &drawing.Drawing{}, R2004)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	_, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil {
		t.Fatal(err)
	}
	want, err := f.blockRecord(hard[0])
	if err != nil {
		t.Fatal(err)
	}
	b = replace(t, b, hard[0], rebuild(t, b, hard[0], nil, func(w *bitWriter, o *rdObj) {
		r := *o.main
		o.tableEntry(0)
		copyBits(w, r.b, r.p, o.main.p)
		w.bit(false) // anonymous
		w.bit(false) // has attributes
		w.bit(true)  // an external reference
		w.bit(false) // overlaid
		w.bit(true)  // loaded
		w.bd3(0, 0, 0)
		w.text([]byte("a.dwg"))
		w.rc(0) // inserts
		w.text(nil)
		w.bl(0) // preview
	}, nil))
	if f, err = parseFile(b, readLimits(nil), false); err != nil {
		t.Fatal(err)
	}
	got, err := f.blockRecord(hard[0])
	if err != nil || got.blk != want.blk || got.endblk != want.endblk || got.layout != want.layout {
		t.Errorf("%+v, %v, want %+v", got, err, want)
	}
}

// The test's own fault: FuzzWrite fails on a TEXT between two points (HAlign
// 3), for which Write works the height out, because normalizeAs keeps the
// height that was asked for. Its input stops the fuzzing of Write within
// seconds.
func TestFindingFuzzWriteAlignedText(t *testing.T) {
	d := func() *drawing.Drawing {
		return &drawing.Drawing{Entities: []drawing.Entity{
			&drawing.Text{Height: 1, HAlign: 3, Align: drawing.Point{X: 10}, Value: "abc"},
		}}
	}
	got, _ := roundTripAs(t, d(), R2004)
	want := d()
	normalizeAs(want, R2004)
	g, w := got.Entities[0].(*drawing.Text), want.Entities[0].(*drawing.Text)
	if g.Height != w.Height || g.WidthScale != w.WidthScale {
		t.Errorf("read height %v and width %v, normalizeAs wants %v and %v", g.Height, g.WidthScale, w.Height, w.WidthScale)
	}
}

// hatchHead writes the fields of a HATCH of R2004 up to the count of its
// paths (§20.4.75 p. 188), with one gradient colour that has the names given.
func hatchHead(w *bitWriter, names ...string) {
	w.bl(0) // gradient
	w.bl(0)
	w.bd(0)
	w.bd(0)
	w.bl(0)
	w.bd(0)
	if len(names) == 0 {
		w.bl(0)
	} else {
		w.bl(1)
		w.bd(0)
		w.bs(0)
		w.bl(-0x3DFFFF01)
		w.rc(byte(1<<len(names) - 1)) // 1: a colour name, 2: a book name
		for _, s := range names {
			w.text([]byte(s))
		}
	}
	w.text(nil)
	w.bd(0)
	w.bd3(0, 0, 1)
	w.text([]byte("SOLID"))
	w.bit(true)
	w.bit(false)
}

// hatchFile is an R2004 file with one hatch, whose data main writes.
func hatchFile(t *testing.T, main func(w *bitWriter)) []byte {
	t.Helper()
	b, h := oneEntityAs(t, &drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: drawing.Point{X: 1}}, {P: drawing.Point{Y: 1}}}}}, R2004)
	return replace(t, b, h, rebuild(t, b, h, nil, func(w *bitWriter, _ *rdObj) { main(w) }, nil))
}

// The boundary of a HATCH may be made of edges, which Read does not know. It
// reads two bits and a count that such a path does not have before it looks
// at the flag, and with 192 to 255 edges it calls the file damaged, also with
// SkipUnsupported. Seen in an R2018 site plan, a path of 214 edges.
func TestFindingHatchEdges(t *testing.T) {
	for _, n := range []int{4, 191, 192, 214, 255, 256} {
		b := hatchFile(t, func(w *bitWriter) {
			hatchHead(w)
			w.bl(1)
			w.bl(1) // an outer path, not a polyline
			w.bl(int32(n))
			for i := range n {
				w.rc(1) // a line
				w.rd2(float64(i), 0)
				w.rd2(float64(i+1), 0)
			}
			w.bl(0) // boundary objects
			w.bs(0)
			w.bs(1)
			w.bl(0) // seeds
		})
		if _, err := Read(bytes.NewReader(b), nil); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%d edges: %v, want ErrUnsupported", n, err)
		}
		if _, err := Read(bytes.NewReader(b), &ReadOptions{SkipUnsupported: true}); err != nil {
			t.Errorf("%d edges, SkipUnsupported: %v", n, err)
		}
	}
}

// The byte after a gradient colour's RGB value says that the names of the
// colour and its book follow, as in a CMC (§2.11); the spec has it as
// "ignored". Read does not skip them, so that in R2004 files, whose texts are
// between the other fields, the rest of the hatch is lost. Seen in the R2010
// and R2018 formats.
func TestFindingGradientColorNames(t *testing.T) {
	for _, names := range [][]string{nil, {"DIC 1"}, {"DIC 1", "DIC COLOR GUIDE(R)"}} {
		b := hatchFile(t, func(w *bitWriter) {
			hatchHead(w, names...)
			w.bl(1)
			w.bl(2) // a polyline
			w.bit(false)
			w.bit(true)
			w.bl(3)
			w.rd2(0, 0)
			w.rd2(5, 0)
			w.rd2(5, 6)
			w.bl(0)
			w.bs(0)
			w.bs(1)
			w.bl(0)
		})
		d, err := Read(bytes.NewReader(b), &ReadOptions{SkipUnsupported: true})
		if err != nil {
			t.Errorf("%q: %v", names, err)
			continue
		}
		if len(d.Entities) != 1 || len(d.Entities[0].(*drawing.Hatch).Loops) != 1 {
			t.Errorf("%q: %+v, want one hatch of one loop", names, d.Entities)
		}
	}
}
