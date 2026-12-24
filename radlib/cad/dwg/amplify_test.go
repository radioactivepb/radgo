package dwg

import (
	"bytes"
	"errors"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// readCost reads the file b, of R2004 or later, with the default limits, and checks that
// Read allocates at most most bytes for each byte that the pages of the
// file decompress to, which is how the documentation of Read bounds it, and
// 1 MiB for the fixed costs of a small file.
func readCost(t *testing.T, name string, b []byte, most float64) error {
	t.Helper()
	c, err := openSections(b, Version(b[:6]), 1<<30, false)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, s := range []string{secHeader, secClasses, secHandles, secObjects} {
		switch c := c.(type) {
		case *reader2007:
			size += int64(c.secs[s].size)
		case *containerReader:
			size += int64(c.secs[s].size)
		}
	}
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err = Read(bytes.NewReader(b), nil)
	runtime.ReadMemStats(&m1)
	alloc := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("%s: file %d bytes, sections %d, allocated %d, %.1f a byte; %.100v", name, len(b), size, alloc, float64(alloc)/float64(size), err)
	if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
		t.Errorf("%s: unexpected error %v", name, err)
	}
	if lim := most*float64(size) + 1<<20; float64(alloc) > lim {
		t.Errorf("%s: allocated %d bytes, more than %v for each of the %d bytes of the sections", name, alloc, most, size)
	}
	return err
}

// repeated is n times h.
func repeated(n int, h uint64) []uint64 {
	hs := make([]uint64, n)
	for i := range hs {
		hs[i] = h
	}
	return hs
}

// Files that make Read decode the same objects again and again, with all
// checksums right: the model space lists one polyline n times, which lists
// one vertex n times.
func TestReadRepeatedObjects(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Polyline{Vertices: make([]drawing.Vertex, 3)}}}
	b := mustVertices(t, d)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	_, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil {
		t.Fatal(err)
	}
	pl, spare := ms.owned[0], f.hv("HANDSEED")+1<<30
	// zeros is the size of the objects with pages of zeros that the file
	// leaves out, and other the size of an object that nothing refers to.
	file := func(polylines, vertices, zeros int, other []byte) []byte {
		objs := map[uint64][]byte{
			hard[0]: ownList(t, b, hard[0], int32(polylines), repeated(polylines, pl), ms.blk, ms.endblk, ms.layout),
			pl:      ownVertices(t, b, pl, int32(vertices), repeated(vertices, pl+1), pl+4),
			spare:   other,
		}
		return craft(t, b, objs, max(polylines, vertices), zeros)
	}
	cases := map[string][]byte{
		"one vertex often":             file(1, 1000, 4<<20, nil),
		"one polyline often":           file(1000, 1, 4<<20, nil),
		"both, in a small file":        file(900, 900, 4<<20, nil), // allocated 340 MB
		"both, with pages of one byte": file(900, 900, 0, bytes.Repeat([]byte{1}, 2<<20)),
		"both, and no more":            file(900, 900, 0, nil),
	}
	if !testing.Short() {
		noise := make([]byte, 4<<20) // so that the file may decompress to more
		rand.New(rand.NewSource(1)).Read(noise)
		cases["both, in a large file"] = file(4000, 4000, 255<<20, noise) // allocated 6.7 GB
	}
	for name, p := range cases {
		if err := readCost(t, name, p, 4); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v, want ErrFormat", name, err)
		}
	}
}

// A table that lists one entry again and again.
func TestReadRepeatedEntries(t *testing.T) {
	b := mustWriteAs(t, sheetDrawing(drawing.Inches), R2004)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Read(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"LAYER_CONTROL", "STYLE_CONTROL", "LTYPE_CONTROL"}
	if testing.Short() {
		names = names[2:]
	}
	for _, name := range names {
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
		const n = 100000
		data := rebuild(t, b, h, nil, func(w *bitWriter, o *rdObj) { w.bl(n) }, func(w *bitWriter, o *rdObj) {
			w.handle(softPointer, 0)
			for i := 0; i < n; i++ {
				w.handle(softOwner, hs[min(i, len(hs)-1)])
			}
			for _, h := range hard {
				w.handle(hardOwner, h)
			}
		})
		p := craft(t, b, map[uint64][]byte{h: data, f.hv("HANDSEED") + 1<<30: bytes.Repeat([]byte{1}, 4<<20)}, n, 0)
		if err := readCost(t, name, p, 6); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, err := Read(bytes.NewReader(p), nil); err != nil || len(got.Layers) != len(want.Layers) || len(got.TextStyles) != len(want.TextStyles) || len(got.Linetypes) != len(want.Linetypes) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

// What Read allocates for files made of the things that cost it most for
// their bytes. ReadOptions and Read document the figure.
func TestReadCostR2004(t *testing.T) { testReadCost(t, R2004, 30) }

func testReadCost(t *testing.T, ver Version, most float64) {
	n := 50000
	if testing.Short() {
		n = 5000
	}
	each := func(e func(i int) drawing.Entity) *drawing.Drawing {
		d := &drawing.Drawing{}
		for i := 0; i < n; i++ {
			d.Entities = append(d.Entities, e(i))
		}
		return d
	}
	files := map[string][]byte{}
	for name, d := range map[string]*drawing.Drawing{
		"lines":     each(func(int) drawing.Entity { return &drawing.Line{} }),
		"circles":   each(func(int) drawing.Entity { return &drawing.Circle{Radius: 1} }),
		"arcs":      each(func(int) drawing.Entity { return &drawing.Arc{Radius: 1, EndAngle: 90} }),
		"texts":     each(func(int) drawing.Entity { return &drawing.Text{Height: 1, Value: "é"} }),
		"polylines": each(func(int) drawing.Entity { return &drawing.Polyline{Vertices: make([]drawing.Vertex, 2)} }),
		"hatches":   each(func(int) drawing.Entity { return &drawing.Hatch{Loops: [][]drawing.Vertex{make([]drawing.Vertex, 2)}} }),
		"splines": each(func(int) drawing.Entity {
			return &drawing.Spline{Degree: 1, Knots: make([]float64, 4), ControlPoints: make([]drawing.Point, 2)}
		}),
		"layers": func() *drawing.Drawing {
			d := &drawing.Drawing{}
			for i := 0; i < n; i++ {
				d.Layers = append(d.Layers, drawing.Layer{Name: strconv.Itoa(i)})
			}
			return d
		}(),
		"linetypes": func() *drawing.Drawing {
			d := &drawing.Drawing{}
			for i := 0; i < n; i++ {
				d.Linetypes = append(d.Linetypes, drawing.Linetype{Name: strconv.Itoa(i)})
			}
			return d
		}(),
		"styles": func() *drawing.Drawing {
			d := &drawing.Drawing{}
			for i := 0; i < n; i++ {
				d.TextStyles = append(d.TextStyles, drawing.TextStyle{Name: strconv.Itoa(i), FontFile: "a.ttf"})
			}
			return d
		}(),
		"sheets": func() *drawing.Drawing {
			d := &drawing.Drawing{Max: drawing.Point{X: 1, Y: 1}}
			for i := 0; i < n/50; i++ {
				d.Layouts = append(d.Layouts, drawing.Layout{Name: strconv.Itoa(i), Width: 100, Height: 100, Max: drawing.Point{X: 100, Y: 100}})
			}
			return d
		}(),
		"one text": {Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: strings.Repeat("é", 4000)}}},
	} {
		if sampled(8, string(ver), name) {
			files[name] = mustWriteAs(t, d, ver)
		}
	}
	b, line, layer := lineFileAs(t, ver)
	for name, k := range map[string]int{"knots": 1 << 15, "too many knots": 20 * n} {
		if !sampled(8, string(ver), name) {
			continue
		}
		files[name] = mustWriteAs(t, &drawing.Drawing{Entities: []drawing.Entity{&drawing.Spline{Degree: 1, Knots: make([]float64, k+2), ControlPoints: make([]drawing.Point, k)}}}, ver)
	}
	for name, k := range map[string]int{"equal points": 1 << 16, "too many equal points": 40 * n} {
		if !sampled(8, string(ver), name) {
			continue
		}
		files[name] = replace(t, b, line, lwObject(ver, typeLwpolyline, line, layer, func(w *bitWriter) {
			w.bs(0)
			w.bl(int32(k))
			lwPoints(w, make([]drawing.Point, k)...)
		}))
	}
	for name, p := range files {
		err := readCost(t, name, p, most)
		if tooMany := strings.HasPrefix(name, "too many"); tooMany && !errors.Is(err, ErrTooLarge) || !tooMany && err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
