package dwg

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The LWPLINE example of the spec (§20.4.85.1 pp. 205-206), in the R13-R14
// layout. Its flags have the bit 512, which the list of flags on p. 204
// lacks, and it is the outline of a shaft whose ends are at x = 0: it has to
// be closed (see lwClosed).
func TestLwpolylineSpecExample(t *testing.T) {
	b := mustHex("C8003EC0408043D0352010946010082A0C00005EA0208012148500000000000000000000000000000000000000000000" +
		"14A0000000000000000000000000000014A0000000000000781F8000000000402320000000000000781F800000000040" +
		"2320000000000000002000000000004023200000000000001E2000000000004023200000000000001EA0000000000000" +
		"14A00000000000001EA000000000000014A00000000000001F2000000000000000000000000000001F20551FFFFFFFFF" +
		"FFFDF7F556081982887A")
	if len(b) != 202 {
		t.Fatalf("%d bytes", len(b))
	}
	if crc := crc8(0xC0C1, b); crc != 0x9385 { // printed as 85 93
		t.Fatalf("CRC %#x", crc)
	}
	r := &bitReader{b: b[2:]}
	if typ, h := r.bs(), r.handle(); typ != 0x1FB || h.h != 0x10F {
		t.Fatalf("type %#x, handle %X", typ, h.h)
	}
	n := int(r.bs()) // extended data
	r.handle()
	r.skip(n)
	if n := r.bs(); n != 0 {
		t.Fatalf("more extended data: %d", n)
	}
	r.bit()
	end := int(r.rl())
	r.bb()
	r.bl()
	r.bit()
	r.bit()
	r.bs()
	r.bd()
	r.bs()
	flags := r.bs()
	if flags != lwBulges|lwClosed {
		t.Fatalf("flags %d", flags)
	}
	points, bulges := int(r.bl()), int(r.bl())
	var p []drawing.Vertex
	for i := 0; i < points; i++ {
		p = append(p, drawing.Vertex{P: drawing.Point{X: r.rd(), Y: r.rd()}})
	}
	for i := 0; i < bulges; i++ {
		p[i].Bulge = r.bd()
	}
	if r.err != nil || r.p != end || points != 10 {
		t.Fatalf("%d points, the end at bit %d, not %d; %v", points, r.p, end, r.err)
	}
	if p[0].P != (drawing.Point{}) || p[9].P != (drawing.Point{Y: 30}) || math.Abs(p[4].Bulge+1) > 1e-9 || p[8].P != (drawing.Point{X: 12.5, Y: 30}) {
		t.Errorf("%+v", p)
	}
}

// lwObject is the data of an LWPOLYLINE of model space with the fields that
// fields writes (§20.4.85 pp. 204-205).
func lwObject(ver Version, typ int, h, layer uint64, fields func(w *bitWriter)) []byte {
	b := &builder{ver: ver}
	o := b.newEntity(typ, h, &entityCommon{mode: entMspace, color: 256, layer: layer, lweight: lwCodeByLayer})
	fields(&o.main)
	p := o.finish()
	_, k, _ := readMS(p)
	return p[k : len(p)-2]
}

// lwPoints writes points as R2000 and later have them.
func lwPoints(w *bitWriter, ps ...drawing.Point) {
	for i, p := range ps {
		if i == 0 {
			w.rd2(p.X, p.Y)
			continue
		}
		w.dd(p.X, ps[i-1].X)
		w.dd(p.Y, ps[i-1].Y)
	}
}

func TestReadLwpolyline(t *testing.T) {
	t.Parallel()
	ps := []drawing.Point{{X: 1, Y: 2}, {X: 11, Y: 2}, {X: 11, Y: 7.25}, {X: 1.5, Y: 7.25}}
	vs := func(bulges ...float64) (v []drawing.Vertex) {
		for i, p := range ps {
			v = append(v, drawing.Vertex{P: p})
			if bulges != nil {
				v[i].Bulge = bulges[i]
			}
		}
		return v
	}
	nan := math.NaN()
	type file struct {
		fields func(w *bitWriter)
		want   *drawing.Polyline
		err    error
	}
	plain := func(flags int16, rest func(w *bitWriter)) func(w *bitWriter) {
		return func(w *bitWriter) {
			w.bs(flags)
			w.bl(4)
			if rest != nil {
				rest(w)
			}
			lwPoints(w, ps...)
		}
	}
	for name, c := range map[string]file{
		"open":                       {plain(0, nil), &drawing.Polyline{Vertices: vs()}, nil},
		"closed":                     {plain(512, nil), &drawing.Polyline{Vertices: vs(), Closed: true}, nil},
		"closed, linetype all along": {plain(512|128, nil), &drawing.Polyline{Vertices: vs(), Closed: true}, nil},
		"bulges": {func(w *bitWriter) {
			w.bs(16)
			w.bl(4)
			w.bl(4)
			lwPoints(w, ps...)
			for _, v := range []float64{0, -1, 0.5, 1} {
				w.bd(v)
			}
		}, &drawing.Polyline{Vertices: vs(0, -1, 0.5, 1)}, nil},
		"everything": {func(w *bitWriter) {
			w.bs(1 | 2 | 4 | 8 | 16 | 32 | 512)
			w.bd(0.5)      // constant width
			w.bd(0)        // elevation
			w.bd(0)        // thickness
			w.bd3(0, 0, 1) // normal
			w.bl(4)
			w.bl(4)
			w.bl(4)
			lwPoints(w, ps...)
			for i := 0; i < 4; i++ {
				w.bd(1)
			}
			for i := 0; i < 8; i++ {
				w.bd(0.5)
			}
		}, &drawing.Polyline{Vertices: vs(1, 1, 1, 1), Closed: true, Style: drawing.Style{LineWidth: 0.5}}, nil},
		"one width for all": {func(w *bitWriter) {
			w.bs(32)
			w.bl(4)
			w.bl(4)
			lwPoints(w, ps...)
			for i := 0; i < 8; i++ {
				w.bd(2.5)
			}
		}, &drawing.Polyline{Vertices: vs(), Style: drawing.Style{LineWidth: 2.5}}, nil},
		"widths that differ": {func(w *bitWriter) {
			w.bs(32)
			w.bl(4)
			w.bl(4)
			lwPoints(w, ps...)
			for i := 0; i < 8; i++ {
				w.bd(float64(i))
			}
		}, nil, ErrUnsupported},
		"elevation": {func(w *bitWriter) { w.bs(8); w.bd(3); w.bl(4); lwPoints(w, ps...) }, nil, ErrUnsupported},
		"thickness": {func(w *bitWriter) { w.bs(2); w.bd(3); w.bl(4); lwPoints(w, ps...) }, nil, ErrUnsupported},
		"normal":    {func(w *bitWriter) { w.bs(1); w.bd3(0, 0, -1); w.bl(4); lwPoints(w, ps...) }, nil, ErrUnsupported},
		"no points": {func(w *bitWriter) { w.bs(0); w.bl(0) }, nil, ErrUnsupported},
		"not all bulges": {func(w *bitWriter) {
			w.bs(16)
			w.bl(4)
			w.bl(3)
			lwPoints(w, ps...)
			w.bd(0)
			w.bd(0)
			w.bd(0)
		}, nil, ErrFormat},
		"count negative":             {func(w *bitWriter) { w.bs(0); w.bl(-4); lwPoints(w, ps...) }, nil, ErrFormat},
		"count huge":                 {func(w *bitWriter) { w.bs(0); w.bl(math.MaxInt32); lwPoints(w, ps...) }, nil, ErrFormat},
		"count one more":             {func(w *bitWriter) { w.bs(0); w.bl(5); lwPoints(w, ps...) }, nil, ErrFormat},
		"count one less":             {func(w *bitWriter) { w.bs(0); w.bl(3); lwPoints(w, ps...) }, nil, ErrFormat},
		"a field of an unknown flag": {func(w *bitWriter) { w.bs(64); w.bl(4); lwPoints(w, ps...); w.bd(3) }, nil, ErrFormat},
		"vertex identifiers":         {func(w *bitWriter) { w.bs(1024); w.bl(4); lwPoints(w, ps...) }, nil, ErrUnsupported},
		"NaN":                        {func(w *bitWriter) { w.bs(0); w.bl(2); lwPoints(w, drawing.Point{X: nan}, ps[0]) }, nil, ErrFormat},
		"NaN bulge":                  {func(w *bitWriter) { w.bs(16); w.bl(1); w.bl(1); lwPoints(w, ps[0]); w.bd(nan) }, nil, ErrFormat},
	} {
		for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
			if !sampled(6, name, string(ver)) {
				continue
			}
			b, line, layer := lineFileAs(t, ver)
			if name == "vertex identifiers" && ver >= r2010 {
				continue // TestReadVertexIDs
			}
			data := lwObject(ver, typeLwpolyline, line, layer, c.fields)
			put := func(data []byte) []byte {
				if ver == R2000 {
					return relocate(t, b, line, data)
				}
				return replace(t, b, line, data)
			}
			p := put(data)
			got, err := Read(bytes.NewReader(p), nil)
			if !errors.Is(err, c.err) || c.err == nil && err != nil {
				t.Errorf("%s, %s: %v, want %v", name, ver, err, c.err)
				continue
			}
			if err != nil {
				continue
			}
			c.want.Layer, c.want.Lineweight = "L", drawing.LineweightByLayer
			c.want.ACI = drawing.ACIByLayer
			if !reflect.DeepEqual(got.Entities, []drawing.Entity{c.want}) {
				t.Errorf("%s, %s: got %+v\nwant %+v", name, ver, got.Entities[0], c.want)
			}
			// As a class, which the spec has it as too.
			f, err := parseFile(put(lwObject(ver, 510, line, layer, c.fields)), readLimits(nil), false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.toDrawing(); !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s, %s: type 510 without a class: %v", name, ver, err)
			}
			f.classes[510] = rdClass{dxf: "LWPOLYLINE", entity: true}
			if got, err := f.toDrawing(); err != nil || !reflect.DeepEqual(got.Entities, []drawing.Entity{c.want}) {
				t.Errorf("%s, %s, as a class: %v", name, ver, err)
			}
		}
	}
}

// Every changed byte of an LWPOLYLINE reads without a panic, and fails only
// with this package's errors.
func TestReadCorruptLwpolyline(t *testing.T) {
	b, line, layer := lineFileAs(t, R2000)
	data := lwObject(R2000, typeLwpolyline, line, layer, func(w *bitWriter) {
		w.bs(4 | 16 | 32 | 512)
		w.bd(1)
		w.bl(3)
		w.bl(3)
		w.bl(3)
		lwPoints(w, drawing.Point{X: 1}, drawing.Point{X: 2}, drawing.Point{X: 2, Y: 2})
		for i := 0; i < 9; i++ {
			w.bd(1)
		}
	})
	if _, err := Read(bytes.NewReader(relocate(t, b, line, data)), nil); err != nil {
		t.Fatal(err)
	}
	for i := range data {
		for _, x := range []byte{0x01, 0x10, 0x80, 0xFF} {
			p := bytes.Clone(data)
			p[i] ^= x
			_, err := Read(bytes.NewReader(relocate(t, b, line, p)), nil)
			if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("byte %d: unexpected error %v", i, err)
			}
		}
	}
}
