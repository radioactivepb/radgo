package dwg

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
)

func sheetDrawing(u drawing.Units) *drawing.Drawing {
	return &drawing.Drawing{
		Units:    u,
		Max:      drawing.Point{X: 100, Y: 50},
		Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: 5, Y: 5}}},
		Layouts: []drawing.Layout{
			{Name: "Page 3", Width: 17, Height: 11, Max: drawing.Point{X: 17, Y: 11}},
			{Name: "Page 10", Width: 8.5, Height: 11, Min: drawing.Point{X: 20, Y: -11}, Max: drawing.Point{X: 28.5}},
			{Name: "Page 2 Ω/😀", Width: 11, Height: 17, Min: drawing.Point{X: 40}, Max: drawing.Point{X: 62, Y: 34}},
		},
	}
}

// Sheets read back as they were written, and as cad/dxf reads them.
func TestLayoutsRoundTrip(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	for _, u := range []drawing.Units{drawing.Millimeters, drawing.Inches, drawing.Points} {
		d := sheetDrawing(u)
		b := mustWrite(t, d)
		f, err := readDWG(b)
		if err != nil {
			t.Fatal(err)
		}
		g, err := f.toDrawing()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.verifyAll(); err != nil {
			t.Fatal(err)
		}
		if got, err := Read(bytes.NewReader(b), nil); err != nil || !reflect.DeepEqual(got, g) {
			t.Errorf("Read differs from the strict reader: %v", err)
		}
		var x bytes.Buffer
		if err := dxf.Write(&x, d, nil); err != nil {
			t.Fatal(err)
		}
		fromDXF, err := dxf.Read(&x, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g.Layouts, fromDXF.Layouts) {
			t.Errorf("layouts:\n dwg %+v\n dxf %+v", g.Layouts, fromDXF.Layouts)
		}
		if len(g.Layouts) != len(d.Layouts) || len(g.Entities) != 1 {
			t.Fatalf("%d layouts, %d entities", len(g.Layouts), len(g.Entities))
		}
		d.Layouts[2].Name = "Page 2 Ω_😀" // no slash in a name
		for i, l := range g.Layouts {
			w := d.Layouts[i]
			if l.Name != w.Name || !near(l.Width, w.Width) || !near(l.Height, w.Height) ||
				!near(l.Min.X, w.Min.X) || !near(l.Min.Y, w.Min.Y) || !near(l.Max.X, w.Max.X) || !near(l.Max.Y, w.Max.Y) {
				t.Errorf("units %d: %+v, want %+v", u, l, w)
			}
		}
	}
}

func TestLayoutInvalid(t *testing.T) {
	one := drawing.Point{X: 1, Y: 1}
	for _, l := range []drawing.Layout{{}, {Width: -1, Height: 1, Max: one}, {Width: math.NaN(), Height: 1, Max: one}, {Width: 1, Height: 1},
		{Width: 1e-10, Height: 1, Max: one}} {
		if err := Write(&bytes.Buffer{}, &drawing.Drawing{Layouts: []drawing.Layout{l}}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%.40v: %v", l, err)
		}
	}
}

// The two viewports of an 11x17 sheet, bit for bit as AutoCAD 2004 saved
// them after reading cad/dxf's file of the same sheet (PROVENANCE.md,
// "Observed").
func TestViewportObserved(t *testing.T) {
	const w, h = 431.8, 279.4
	own, model := isheet.Viewports(&drawing.Layout{Width: w, Height: h, Min: drawing.Point{Y: -h}, Max: drawing.Point{X: w}})
	for i, want := range []string{
		"33733333333F1A900666666666676614084AE17A14AEAF7D400F42B5E8DC0D5CD02AA60F42B5E8DC0D5CD000000000000004940AB3733333333F1A9019999999999D985" +
			"00000000000000000000000000000000000000000000009100000000000000910000000000000091000000000000009100E8038E0800000801A9A9A80",
		"33733333333F1A90066666666667661408CDCCCCCCCCFC7A4019999999999D9C502AA619999999999D9C5000000000000004940AB3733333333F1A9019999999999D987" +
			"00000000000000000000000000000000000000000000009100000000000000910000000000000091000000000000009100E8038E0C00000801A9A9A80",
	} {
		v := []isheet.Viewport{own, model}[i]
		if i == 0 { // AutoCAD's double is the next one up from ours
			v.Width = math.Nextafter(v.Width, 1000)
		}
		b := &builder{d: &drawing.Drawing{}}
		b.writeViewport(0x20, &entityCommon{mode: entPspace, color: 256, lweight: lwCodeByLayer}, v, 0)
		f := &rdFile{b: b.objs[0].data, work: 1 << 20}
		o, err := f.readObject(0)
		if err != nil {
			t.Fatal(err)
		}
		w := &bitWriter{}
		copyBits(w, o.main.b, o.main.p, o.end)
		if n := w.pos(); n != 1018 {
			t.Errorf("viewport %d: %d bits, want 1018", i, n)
		}
		for w.pos()%8 != 0 {
			w.bit(false)
		}
		if got := strings.ToUpper(hex.EncodeToString(w.bytes())); strings.TrimRight(got, "0") != strings.TrimRight(want, "0") {
			t.Errorf("viewport %d:\n got %s\nwant %s", i, got, want)
		}
	}
}

// How AutoCAD 2004 ties sheets together: the block records of the sheets
// after the first are counted entries of the block control object and all
// named *Paper_Space; their entities have an owner; the first sheet's
// viewports are in a list of viewport headers.
func TestSheetsObserved(t *testing.T) {
	d := sheetDrawing(drawing.Inches)
	f, err := readDWG(mustWrite(t, d))
	if err != nil {
		t.Fatal(err)
	}
	get := func(h uint64, typ int) *rdObj {
		t.Helper()
		o, err := f.obj(h, typ)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	more, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil || len(more) != 2 {
		t.Fatalf("block control %X %v", more, err)
	}
	var layers = map[uint64]string{}
	for h, o := range f.objs {
		if o.typ == typeLayer {
			lo := get(h, typeLayer)
			layers[h] = lo.tableEntry(lo.owner)
			want := int16(1008)
			if layers[h] == isheet.ViewportLayer {
				want = 992 // never plots
			}
			if fl := lo.main.bs(); fl != want {
				t.Errorf("layer %q flags %d, want %d", layers[h], fl, want)
			}
		}
	}
	var first []uint64 // the first sheet's viewports
	for i, h := range append([]uint64{hard[1]}, more...) {
		br, err := f.blockRecord(h)
		if err != nil {
			t.Fatal(err)
		}
		mode, owner, block := entPspace, uint64(0), "*Paper_Space"
		if i > 0 {
			mode, owner, block = entOwned, h, fmt.Sprintf("*Paper_Space%d", i-1)
		} else {
			first = []uint64{br.first, br.last}
		}
		blk := get(br.blk, typeBlock)
		if s := blk.main.text(); br.name != "*Paper_Space" || s != block {
			t.Errorf("sheet %d: record %q, block %q", i, br.name, s)
		}
		own, model := get(br.first, typeViewport), get(br.last, typeViewport)
		for _, o := range []*rdObj{blk, get(br.endblk, typeEndblk), own, model} {
			if o.mode != mode || o.owner != owner {
				t.Errorf("sheet %d: object %X mode %d, owner %X", i, o.handle, o.mode, o.owner)
			}
		}
		if own.prev != 0 || own.next != model.handle || model.prev != own.handle || model.next != 0 {
			t.Errorf("sheet %d: viewports not linked", i)
		}
		if layers[own.layer] != "0" || layers[model.layer] != isheet.ViewportLayer {
			t.Errorf("sheet %d: viewports on %q and %q", i, layers[own.layer], layers[model.layer])
		}
	}
	// The LAYOUT of the first sheet and what the header repeats of it.
	br, err := f.blockRecord(hard[1])
	if err != nil {
		t.Fatal(err)
	}
	lo := get(br.layout, -1)
	m := lo.main
	m.text()
	if s := m.text(); s != isheet.Device {
		t.Errorf("plotter %q", s)
	}
	m.bs()
	for i := 0; i < 6; i++ {
		m.bd()
	}
	if s := m.text(); s != "ANSI_B_(17.00_x_11.00_Inches)" {
		t.Errorf("paper %q", s)
	}
	m.bd()
	m.bd()
	m.bs()
	m.bs()
	m.bs()
	for i := 0; i < 4; i++ {
		m.bd()
	}
	m.text()
	num, den := m.bd(), m.bd()
	m.text()
	m.bs()
	if s := m.bd(); num != 1 || den != 1 || s != 1 {
		t.Errorf("scale %v to %v, %v", num, den, s)
	}
	m.bd()
	m.bd()
	m.text()
	m.bl()
	m.bs()
	m.bd3r()
	if lim := [4]float64{m.rd(), m.rd(), m.rd(), m.rd()}; lim != [4]float64{0, 0, 17, 11} {
		t.Errorf("limits %v", lim)
	}
	lo.ref(4)
	if h := lo.ref(4).h; h != br.last {
		t.Errorf("last viewport %X, want %X", h, br.last)
	}
	paper := map[string]any{"PEXTMIN": [3]float64{}, "PEXTMAX": [3]float64{17, 11}, "PLIMITS": [4]float64{0, 0, 17, 11}}
	for n, want := range paper {
		if f.hdr[n] != want {
			t.Errorf("%s = %v, want %v", n, f.hdr[n], want)
		}
	}
	// The layout dictionary is in the order of the names.
	dict := get(f.hv("DICT_LAYOUTS"), typeDictionary)
	n := int(dict.main.bl())
	dict.main.bs()
	dict.main.rc()
	var names []string
	for i := 0; i < n; i++ {
		names = append(names, dict.main.text())
	}
	if !slices.IsSorted(names) || len(names) != 4 || names[1] != "Page 10" {
		t.Errorf("layout dictionary %q", names)
	}

	vs, _, err := f.control(f.hv("VPENT_CONTROL"), typeVpEntCtl, 0)
	if err != nil || len(vs) != 3 {
		t.Fatalf("viewport headers %X %v", vs, err)
	}
	if h := f.hv("VPENT_CURRENT"); h != vs[1] {
		t.Errorf("current viewport header %X, want %X", h, vs[1])
	}
	for i, h := range vs {
		o := get(h, typeVpEntHdr)
		o.tableEntry(o.owner)
		on := o.main.bit()
		o.ref(5)
		vp, next := o.ref(4).h, o.ref(5).h
		want := [][2]uint64{{}, {first[0], vs[2]}, {first[1]}}[i]
		if on != (i > 0) || vp != want[0] || next != want[1] || o.done() != nil {
			t.Errorf("viewport header %d: on %v, viewport %X, next %X", i, on, vp, next)
		}
	}
}

// A sheet that Read cannot decode is left out; the rest is read.
func TestReadSkipsSheet(t *testing.T) {
	b := mustWrite(t, sheetDrawing(drawing.Millimeters))
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	more, _, _ := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	br, err := f.blockRecord(more[0])
	if err != nil {
		t.Fatal(err)
	}
	unknown := rebuild(t, b, br.last, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardOwner, 0)
		w.handle(7, 0) // no such code
		for i := 0; i < 6; i++ {
			w.handle(softPointer, 0)
		}
	})
	off := rebuild(t, b, br.last, nil, func(w *bitWriter, o *rdObj) {
		w.bd3(0, 0, 0)
		w.bd(0) // no width
		w.bd(1)
		r := o.main
		r.bd3r()
		r.bd()
		r.bd()
		copyBits(w, r.b, r.p, o.end)
	}, nil)
	for name, data := range map[string][]byte{"unknown handle code": unknown, "no width": off} {
		d, err := Read(bytes.NewReader(relocate(t, b, br.last, data)), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(d.Layouts) != 2 || d.Layouts[0].Name != "Page 3" || len(d.Entities) != 1 {
			t.Errorf("%s: layouts %+v", name, d.Layouts)
		}
	}
	loop := rebuild(t, b, br.last, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardOwner, 0)
		w.handle(softPointer, 0)
		w.handle(softPointer, br.first)
		for i := 0; i < 5; i++ {
			w.handle(hardPointer, 0)
		}
	})
	rec := rebuild(t, b, more[0], nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardOwner, 0)
		w.handle(hardPointer, 0)
		w.handle(hardOwner, br.blk)
		w.handle(softPointer, br.first)
		w.handle(softPointer, 0) // a last entity the list never reaches
		w.handle(hardOwner, br.endblk)
		w.handle(hardPointer, br.layout)
	})
	p := relocate(t, relocate(t, b, br.last, loop), more[0], rec)
	damaged := append([]byte{}, b...)
	damaged[f.omap[br.last]+9] ^= 1 // the CRC no longer fits
	for name, p := range map[string][]byte{"loop": p, "CRC": damaged} {
		if d, err := Read(bytes.NewReader(p), nil); err != nil || len(d.Layouts) != 2 || len(d.Entities) != 1 {
			t.Errorf("%s: %+v %v", name, d, err)
		}
	}
	damaged = append([]byte{}, b...)
	damaged[f.omap[f.hv("DICT_LAYOUTS")]+9] ^= 1
	if d, err := Read(bytes.NewReader(damaged), nil); err != nil || len(d.Layouts) != 0 || len(d.Entities) != 1 {
		t.Errorf("layout dictionary: %+v %v", d, err)
	}
}

// Of several viewports the largest counts, wherever it is in the list.
func TestReadLargestViewport(t *testing.T) {
	d := sheetDrawing(drawing.Millimeters)
	b := mustWrite(t, d)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	more, hard, _ := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	big, err := f.blockRecord(hard[1])
	if err != nil {
		t.Fatal(err)
	}
	small, err := f.blockRecord(more[0])
	if err != nil {
		t.Fatal(err)
	}
	// Join a small sheet's viewports to the first sheet's list.
	p := relocate(t, b, big.last, rebuild(t, b, big.last, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(hardOwner, 0)
		w.handle(softPointer, o.prev)
		w.handle(softPointer, small.first)
		w.handle(hardPointer, o.layer)
		for i := 0; i < 4; i++ {
			w.handle(hardPointer, 0)
		}
	}))
	p = relocate(t, p, hard[1], rebuild(t, b, hard[1], nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardOwner, 0)
		w.handle(hardPointer, 0)
		w.handle(hardOwner, big.blk)
		w.handle(softPointer, big.first)
		w.handle(softPointer, small.last)
		w.handle(hardOwner, big.endblk)
		w.handle(hardPointer, big.layout)
	}))
	g, err := Read(bytes.NewReader(p), nil)
	if err != nil || len(g.Layouts) != 3 {
		t.Fatalf("%+v %v", g, err)
	}
	if w := d.Layouts[0]; g.Layouts[0].Max != w.Max || g.Layouts[0].Min != w.Min {
		t.Errorf("%+v, want the window of %+v", g.Layouts[0], w)
	}
}

// Names are cut to 255 bytes and stay different, as they are in DXF.
func TestLayoutNames(t *testing.T) {
	one := drawing.Point{X: 1, Y: 1}
	d := &drawing.Drawing{}
	for _, n := range []string{strings.Repeat("a", 300), strings.Repeat("a", 301), strings.Repeat("é", 60), strings.Repeat("é", 61), strings.Repeat("É", 60) + "x", strings.Repeat("é", 130), strings.Repeat("É", 130), "Ä", "ä", "Model"} {
		d.Layouts = append(d.Layouts, drawing.Layout{Name: n, Width: 1, Height: 1, Max: one})
	}
	g, err := Read(bytes.NewReader(mustWrite(t, d)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var x bytes.Buffer
	if err := dxf.Write(&x, d, &dxf.WriteOptions{Version: dxf.R2000}); err != nil {
		t.Fatal(err)
	}
	fromDXF, err := dxf.Read(&x, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{"MODEL": true}
	for _, l := range g.Layouts {
		u := strings.ToUpper(l.Name)
		if n := len(escape(l.Name)); n > 255 || seen[u] || strings.Contains(l.Name, "\\") {
			t.Errorf("name of %d bytes, or taken, or cut in an escape: %q", n, l.Name)
		}
		seen[u] = true
	}
	if len(g.Layouts) != len(d.Layouts) || !reflect.DeepEqual(g.Layouts, fromDXF.Layouts) {
		t.Errorf("dwg %+v\ndxf %+v", g.Layouts, fromDXF.Layouts)
	}
}

// The layout dictionary is sorted by the names in lower case, as AutoCAD
// has its dictionaries: "_" comes before the letters.
func TestSheetOrder(t *testing.T) {
	d := &drawing.Drawing{}
	for _, n := range []string{"PlanB", "Plan_2", "Zoo", "Äther", "ärger", "plan a"} {
		d.Layouts = append(d.Layouts, drawing.Layout{Name: n, Width: 1, Height: 1, Max: drawing.Point{X: 1, Y: 1}})
	}
	b := builder{d: d, layers: map[string]uint64{}}
	b.prepareSheets()
	var names []string
	for _, e := range b.tabEntries() {
		names = append(names, decodeString(e.name))
	}
	if want := []string{"Model", "plan a", "Plan_2", "PlanB", "Zoo", "ärger", "Äther"}; !slices.Equal(names, want) {
		t.Errorf("layout dictionary %q, want %q", names, want)
	}
}
