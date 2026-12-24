package dwg

import (
	"bytes"
	"errors"
	"maps"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// skipping reads b with SkipUnsupported and returns what was left out.
func skipping(b []byte) (*drawing.Drawing, map[string]int, error) {
	left := map[string]int{"not set": 1}
	d, err := Read(bytes.NewReader(b), &ReadOptions{SkipUnsupported: true, Skipped: &left})
	return d, left, err
}

// With SkipUnsupported Read leaves out and counts what it refuses otherwise,
// and still refuses what is damaged.
func TestSkipUnsupported(t *testing.T) {
	t.Parallel()
	for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
		if testing.Short() && ver > R2004 && ver != r2018 {
			continue
		}
		b, line, layer := lineFileAs(t, ver)
		put := func(typ int, layer uint64, fields func(w *bitWriter)) []byte {
			data := lwObject(ver, typ, line, layer, fields)
			if ver == R2000 {
				return relocate(t, b, line, data)
			}
			return replace(t, b, line, data)
		}
		none := func(*bitWriter) {}
		edgeOn := func(w *bitWriter) { // a circle of which only a line is seen from above
			w.bd3(1, 2, 3)
			w.bd(1)
			w.bt(0)
			w.bit(false)
			w.bd3(1, 0, 0)
		}
		for name, c := range map[string]struct {
			b    []byte
			want map[string]int // nil for ErrFormat
		}{
			"INSERT":              {put(0x07, layer, none), map[string]int{"INSERT": 1}},
			"MTEXT":               {put(0x2C, layer, none), map[string]int{"MTEXT": 1}},
			"dimension":           {put(0x15, layer, none), map[string]int{"DIMENSION": 1}},
			"OLE2FRAME":           {put(0x4A, layer, none), map[string]int{"OLE2FRAME": 1}},
			"proxy":               {put(typeProxyEntity, layer, none), map[string]int{"ACAD_PROXY_ENTITY": 1}},
			"circle edge on":      {put(typeCircle, layer, edgeOn), map[string]int{"CIRCLE": 1}},
			"a type of no use":    {put(0x09, layer, none), map[string]int{"type 9": 1}},
			"an INSERT, no layer": {put(0x07, 0x7FFFFF, none), nil},
			"a class not there":   {put(900, layer, none), nil},
			"a polyline cut off":  {put(typeLwpolyline, layer, none), nil},
		} {
			d, left, err := skipping(c.b)
			if c.want == nil {
				if !errors.Is(err, ErrFormat) || left["not set"] != 1 {
					t.Errorf("%s, %s: %v, %v, want ErrFormat", ver, name, left, err)
				}
				continue
			}
			if err != nil || len(d.Entities) != 0 || !maps.Equal(left, c.want) {
				t.Errorf("%s, %s: %v, %v, want %v", ver, name, left, err, c.want)
			}
			if _, err := Read(bytes.NewReader(c.b), nil); !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s, %s: %v by default", ver, name, err)
			}
		}
		if d, left, err := skipping(b); err != nil || len(d.Entities) != 1 || left != nil {
			t.Errorf("%s, nothing to leave out: %v, %v", ver, left, err)
		}
		if _, err := Read(bytes.NewReader(put(0x07, layer, none)), &ReadOptions{SkipUnsupported: true}); err != nil {
			t.Errorf("%s, without Skipped: %v", ver, err)
		}
	}
}

// The common data of an entity can hold what Read refuses in R2000 and R2004
// files: a picture of it, and the handle of a plot style.
func TestSkipUnsupportedCommon(t *testing.T) {
	t.Parallel()
	b, line, layer := lineFile(t)
	file := func(picture, cut int, plotStyle bool) []byte {
		bu := &builder{ver: R2004}
		o := bu.newObject(typeLine, line, nil)
		m := &o.main
		m.bit(picture > 0)
		if picture > 0 {
			m.rl(uint32(picture))
			for i := cut; i < picture; i++ {
				m.rc(0x55)
			}
		}
		m.bb(entMspace)
		m.bl(0)
		o.noXdict()
		m.bs(256)
		m.bd(1)
		m.bb(0)
		if plotStyle {
			m.bb(3)
		} else {
			m.bb(0)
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
		o.hs.handle(hardPointer, layer)
		if plotStyle {
			o.hs.handle(hardPointer, layer)
		}
		p := o.finish()
		_, k, _ := readMS(p)
		return replace(t, b, line, p[k:len(p)-2])
	}
	for name, p := range map[string][]byte{"picture": file(20, 0, false), "plot style": file(0, 0, true)} {
		if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v by default", name, err)
		}
		if d, left, err := skipping(p); err != nil || len(d.Entities) != 0 || left["LINE"] != 1 {
			t.Errorf("%s: %v, %v", name, left, err)
		}
	}
	if _, _, err := skipping(file(1<<30, 1<<30-4, false)); !errors.Is(err, ErrFormat) {
		t.Errorf("a picture that does not fit: %v", err)
	}
}

// Many entities to leave out cost no more than as many that Read keeps.
func TestSkipUnsupportedCost(t *testing.T) {
	n := 5000
	if testing.Short() {
		n = 1000
	}
	d := &drawing.Drawing{Entities: make([]drawing.Entity, n)}
	for i := range d.Entities {
		d.Entities[i] = &drawing.Line{}
	}
	b := mustWriteAs(t, d, R2004)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	secs := r2004Sections(t, b)
	for _, s := range secs {
		if s.name != secObjects {
			continue
		}
		for h, at := range f.omap {
			if f.objs[h].typ == typeLine {
				_, k, _ := readMS(s.data[at:])
				s.data[at+k] ^= (typeLine ^ 0x07) >> 2 // INSERT, in the BS that starts the object
			}
		}
		fixObjectCRCs(f, s.data)
	}
	b = mustContainerAs(t, secs, R2004)
	res := testing.Benchmark(func(tb *testing.B) {
		tb.ReportAllocs()
		for range tb.N {
			if _, left, err := skipping(b); err != nil || left["INSERT"] != n {
				tb.Fatal(left, err)
			}
		}
	})
	if a := res.AllocedBytesPerOp(); a > int64(30*len(f.b)) {
		t.Errorf("%d bytes for %d of objects", a, len(f.b))
	} else {
		t.Logf("%d bytes for %d of objects", a, len(f.b))
	}
}
