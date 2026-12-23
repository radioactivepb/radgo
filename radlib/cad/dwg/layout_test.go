package dwg

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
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
			{Name: "Page 1", Width: 17, Height: 11, Max: drawing.Point{X: 17, Y: 11}},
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
		{Name: strings.Repeat("a", maxString+1), Width: 1, Height: 1, Max: one}} {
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
	vs, _, err := f.control(f.hv("VPENT_CONTROL"), typeVpEntCtl, 0)
	if err != nil || len(vs) != 3 {
		t.Fatalf("viewport headers %X %v", vs, err)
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
	relative := rebuild(t, b, br.last, nil, nil, func(w *bitWriter, o *rdObj) {
		w.handle(softPointer, o.owner)
		w.handle(hardOwner, 0)
		w.handle(8, 0) // the object before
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
	for name, data := range map[string][]byte{"relative handle": relative, "no width": off} {
		d, err := Read(bytes.NewReader(relocate(t, b, br.last, data)), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(d.Layouts) != 2 || d.Layouts[0].Name != "Page 1" || len(d.Entities) != 1 {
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
	if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrFormat) {
		t.Errorf("looped sheet: %v", err)
	}
}
