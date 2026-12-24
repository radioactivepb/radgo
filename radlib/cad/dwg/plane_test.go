package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// asSeen is an entity somewhere in space, as DWG and DXF store it.
type asSeen struct {
	kind      string
	ext       [3]float64
	z, z2     float64 // z2: the end of a LINE, the major axis of an ELLIPSE
	thickness float64
	p         []drawing.Vertex // points, with bulges
	r         float64          // radius, ratio or text height
	a, b      float64          // angles, in radians
	h, v      int              // alignment
	widths    []float64        // two for each point
}

var seenKinds = []string{"LINE", "CIRCLE", "ARC", "ELLIPSE", "SPLINE", "TEXT", "LWPOLYLINE", "HATCH", "POLYLINE"}

func (w *bitWriter) be(v [3]float64) {
	if v == worldZ {
		w.beDefault()
		return
	}
	w.bit(false)
	w.bd3(v[0], v[1], v[2])
}

// put writes the fields of the entity and the handles after the common ones.
func (e *asSeen) put(o *object, ver Version, style uint64) {
	m, p := &o.main, e.p
	switch e.kind {
	case "LINE":
		m.bit(false)
		m.rd(p[0].P.X)
		m.dd(p[1].P.X, p[0].P.X)
		m.rd(p[0].P.Y)
		m.dd(p[1].P.Y, p[0].P.Y)
		m.rd(e.z)
		m.dd(e.z2, e.z)
		m.bt(e.thickness)
		m.be(e.ext)
	case "CIRCLE", "ARC":
		m.bd3(p[0].P.X, p[0].P.Y, e.z)
		m.bd(e.r)
		m.bt(e.thickness)
		m.be(e.ext)
		if e.kind == "ARC" {
			m.bd(e.a)
			m.bd(e.b)
		}
	case "ELLIPSE":
		m.bd3(p[0].P.X, p[0].P.Y, e.z)
		m.bd3(p[1].P.X, p[1].P.Y, e.z2)
		m.bd3(e.ext[0], e.ext[1], e.ext[2])
		m.bd(e.r)
		m.bd(e.a)
		m.bd(e.b)
	case "SPLINE":
		m.bl(1)
		if ver >= r2013 {
			m.bl(0)
			m.bl(0)
		}
		m.bl(1) // degree
		m.bits(0, 3)
		m.bd(0)
		m.bd(0)
		m.bl(int32(len(p) + 2))
		m.bl(int32(len(p)))
		m.bit(false)
		for i := range len(p) + 2 {
			m.bd(float64(i))
		}
		for _, v := range p {
			m.bd3(v.P.X, v.P.Y, e.z)
		}
	case "TEXT":
		m.rc(0)
		m.rd(e.z)
		m.rd2(p[0].P.X, p[0].P.Y)
		m.dd(p[1].P.X, p[0].P.X)
		m.dd(p[1].P.Y, p[0].P.Y)
		m.be(e.ext)
		m.bt(e.thickness)
		m.rd(e.b) // oblique
		m.rd(e.a)
		m.rd(e.r)
		m.rd(1.5)
		m.text([]byte("abc"))
		m.bs(2) // backwards
		m.bs(int16(e.h))
		m.bs(int16(e.v))
		o.hs.handle(hardPointer, style)
	case "LWPOLYLINE":
		m.bs(lwNormal | lwThickness | lwElevation | lwBulges | lwWidths | lwClosed)
		m.bd(e.z)
		m.bd(e.thickness)
		m.bd3(e.ext[0], e.ext[1], e.ext[2])
		for range 3 {
			m.bl(int32(len(p)))
		}
		for i, v := range p {
			if i == 0 {
				m.rd2(v.P.X, v.P.Y)
			} else {
				m.dd(v.P.X, p[i-1].P.X)
				m.dd(v.P.Y, p[i-1].P.Y)
			}
		}
		for _, v := range p {
			m.bd(v.Bulge)
		}
		for _, w := range e.widths {
			m.bd(w)
		}
	case "HATCH": // everything at once: a gradient, a pattern, a source object, seeds
		if ver >= R2004 {
			m.bl(1)
			m.bl(0)
			m.bd(0.5)
			m.bd(0)
			m.bl(0)
			m.bd(0)
			m.bl(2)
			for i := range 2 {
				m.bd(float64(i))
				m.bs(5)
				m.bl(-0x3D000000)
				m.rc(0)
			}
			m.text([]byte("LINEAR"))
		}
		m.bd(e.z)
		m.bd3(e.ext[0], e.ext[1], e.ext[2])
		m.text([]byte("ANSI31"))
		m.bit(false) // solid
		m.bit(true)  // associative
		m.bl(1)
		m.bl(2 | 4)
		m.bit(true)
		m.bit(true)
		m.bl(int32(len(p)))
		for _, v := range p {
			m.rd2(v.P.X, v.P.Y)
			m.bd(v.Bulge)
		}
		m.bl(2) // boundary objects
		m.bs(0)
		m.bs(1)
		m.bd(0.25)
		m.bd(3)
		m.bit(false)
		m.bs(2) // lines of the pattern
		for i := range 2 {
			for range 5 {
				m.bd(0.125)
			}
			m.bs(int16(i))
			for range i {
				m.bd(-0.5)
			}
		}
		m.bd(0.1) // pixel size
		m.bl(2)
		m.rd2(1, 2)
		m.rd2(3, 4)
		o.hs.handle(softPointer, style)
		o.hs.handle(softPointer, style)
	}
}

// dxf is the entity in a DXF file.
func (e *asSeen) dxf() string {
	var b strings.Builder
	g := func(code int, v any) { fmt.Fprintf(&b, "%d\n%v\n", code, v) }
	pt := func(code int, p drawing.Point, z float64) { g(code, p.X); g(code+10, p.Y); g(code+20, z) }
	kind, p := e.kind, e.p
	if kind == "POLYLINE" {
		kind = "LWPOLYLINE" // cad/dxf does not read POLYLINE
	}
	for _, s := range []string{"0", "SECTION", "2", "HEADER", "9", "$ACADVER", "1", "AC1015", "0", "ENDSEC", "0", "SECTION", "2", "ENTITIES"} {
		b.WriteString(s + "\n")
	}
	g(0, kind)
	g(8, "L")
	switch kind {
	case "LINE":
		pt(10, p[0].P, e.z)
		pt(11, p[1].P, e.z2)
	case "CIRCLE", "ARC":
		pt(10, p[0].P, e.z)
		g(40, e.r)
		if kind == "ARC" {
			g(50, deg(e.a))
			g(51, deg(e.b))
		}
	case "ELLIPSE":
		pt(10, p[0].P, e.z)
		pt(11, p[1].P, e.z2)
		g(40, e.r)
		g(41, e.a)
		g(42, e.b)
	case "SPLINE":
		g(71, 1)
		for i := range len(p) + 2 {
			g(40, i)
		}
		for _, v := range p {
			pt(10, v.P, e.z)
		}
	case "TEXT":
		pt(10, p[0].P, e.z)
		pt(11, p[1].P, e.z)
		g(40, e.r)
		g(1, "abc")
		g(41, 1.5)
		g(50, deg(e.a))
		g(51, deg(e.b))
		g(71, 2)
		g(72, e.h)
		g(73, e.v)
	case "LWPOLYLINE":
		g(70, 1)
		g(38, e.z)
		for i, v := range p {
			g(10, v.P.X)
			g(20, v.P.Y)
			g(40, e.widths[2*i])
			g(41, e.widths[2*i+1])
			g(42, v.Bulge)
		}
	case "HATCH":
		pt(10, drawing.Point{}, e.z)
		g(70, 0)
		g(91, 1)
		g(92, 6)
		g(93, len(p))
		for _, v := range p {
			g(10, v.P.X)
			g(20, v.P.Y)
			g(42, v.Bulge)
		}
		g(97, 0)
		g(75, 0)
	}
	g(39, e.thickness)
	pt(210, drawing.Point{X: e.ext[0], Y: e.ext[1]}, e.ext[2])
	return b.String() + "0\nENDSEC\n0\nEOF\n"
}

// seenFile puts entities into files.
type seenFile struct {
	ver                Version
	b                  []byte
	line, layer, style uint64
	verts              []uint64 // of the POLYLINE of a file with one
}

func newSeenFile(t *testing.T, ver Version, polyline bool) *seenFile {
	t.Helper()
	s := &seenFile{ver: ver}
	if polyline { // of three points
		d := &drawing.Drawing{Layers: []drawing.Layer{{Name: "L"}}, Entities: []drawing.Entity{&drawing.Polyline{
			Style: drawing.Style{Layer: "L"}, Closed: true, Vertices: make([]drawing.Vertex, 3)}}}
		switch {
		case ver >= r2007:
			b, err := buildNewer(d, ver, true)
			if err != nil {
				t.Fatal(err)
			}
			s.b = b
		case ver == R2004:
			s.b = mustVertices(t, d)
		default:
			s.b = mustWriteAs(t, d, ver)
		}
	} else {
		s.b, s.line, s.layer = lineFileAs(t, ver)
	}
	f, err := readDWG(s.b)
	if err != nil {
		t.Fatal(err)
	}
	for h, i := range f.objs {
		switch i.typ {
		case typeStyle:
			s.style = h
		case typePolyline2D:
			o, err := f.obj(h, -1)
			if err != nil {
				t.Fatal(err)
			}
			s.line, s.layer = h, o.layer
			s.verts = []uint64{h + 1, h + 2, h + 3}
		}
	}
	return s
}

func (s *seenFile) with(t *testing.T, e *asSeen) []byte {
	t.Helper()
	bu := &builder{ver: s.ver}
	data := func(o *object) []byte {
		p := o.finish()
		_, k, _ := readMS(p)
		return p[k : len(p)-2]
	}
	c := entityCommon{mode: entMspace, color: 256, layer: s.layer, lweight: lwCodeByLayer}
	objs := map[uint64][]byte{}
	if e.kind != "POLYLINE" {
		typ := map[string]int{"LINE": typeLine, "CIRCLE": typeCircle, "ARC": typeArc, "ELLIPSE": typeEllipse, "SPLINE": typeSpline,
			"TEXT": typeText, "LWPOLYLINE": typeLwpolyline, "HATCH": typeHatch}[e.kind]
		o := bu.newEntity(typ, s.line, &c)
		e.put(o, s.ver, s.style)
		objs[s.line] = data(o)
	} else {
		o := bu.newEntity(typePolyline2D, s.line, &c)
		m := &o.main
		m.bs(1)
		m.bs(0)
		m.bd(3)
		m.bd(4)
		m.bt(e.thickness)
		m.bd(e.z)
		m.be(e.ext)
		if s.ver >= R2004 {
			m.bl(3)
		}
		bu.owned(o, s.verts)
		o.hs.handle(hardOwner, s.line+4)
		objs[s.line] = data(o)
		for i, h := range s.verts {
			vc := c
			vc.mode, vc.owner = entOwned, s.line
			if i > 0 {
				vc.prev = h - 1
			}
			if i < 2 {
				vc.next = h + 1
			}
			o := bu.newEntity(typeVertex2D, h, &vc)
			m := &o.main
			m.rc(0)
			m.bd3(e.p[i].P.X, e.p[i].P.Y, 99) // which does not count
			m.bd(e.widths[2*i])
			m.bd(e.widths[2*i+1])
			m.bd(e.p[i].Bulge)
			if s.ver >= r2010 {
				m.bl(0)
			}
			m.bd(0)
			objs[h] = data(o)
		}
	}
	if s.ver >= R2004 {
		return craft(t, s.b, objs, 0, 0)
	}
	b := s.b
	for h, d := range objs {
		b = relocate(t, b, h, d)
	}
	return b
}

// sameAsDXF reads e from a DWG and from a DXF file and compares.
func sameAsDXF(t *testing.T, s *seenFile, e *asSeen) (kept bool) {
	t.Helper()
	b := s.with(t, e)
	got, left, err := skipping(b)
	want, err2 := dxf.Read(strings.NewReader(e.dxf()), nil)
	if err2 != nil {
		if errors.Is(err, ErrFormat) {
			return false
		}
		t.Fatalf("%s: %v, but cad/dxf: %v\n%+v", s.ver, err, err2, e)
	}
	if errors.Is(err, ErrFormat) && len(want.Entities) == 0 && strings.Contains(err.Error(), "non-finite") {
		return false // cad/dxf left it out before it came to the bad number
	}
	if err != nil {
		t.Fatalf("%s: %v\n%+v", s.ver, err, e)
	}
	if len(want.Entities) == 1 && !finiteEntity(want.Entities[0]) {
		want.Entities = nil // cad/dxf keeps a projection that overflows
	}
	if len(want.Entities) == 0 {
		if len(got.Entities) != 0 || !maps.Equal(left, map[string]int{e.kind: 1}) {
			t.Fatalf("%s: got %+v, left out %v, cad/dxf has nothing\n%+v", s.ver, got.Entities, left, e)
		}
		return false
	}
	if len(got.Entities) != 1 || left != nil {
		t.Fatalf("%s: %d entities, left out %v\n%+v", s.ver, len(got.Entities), left, e)
	}
	var p problems
	p.same(e.kind, reflect.ValueOf(got.Entities[0]), reflect.ValueOf(want.Entities[0]))
	if p != nil {
		t.Fatalf("%s: %v\n%+v", s.ver, p, e)
	}
	return true
}

func seenEntity(kind string) asSeen {
	return asSeen{kind: kind, ext: worldZ, r: 0.5, a: 0.25, b: 2, h: 0, v: 0,
		p:      []drawing.Vertex{{P: drawing.Point{X: 1, Y: 2}}, {P: drawing.Point{X: 5, Y: -3}}, {P: drawing.Point{X: 4, Y: 7.5}}},
		widths: []float64{0.5, 0.5, 0.5, 0.5, 0.5, 0.5}}
}

// With SkipUnsupported an entity anywhere in space gives what cad/dxf's Read
// gives for the same in DXF, or is left out where that leaves it out.
func TestReadOutOfPlane(t *testing.T) {
	t.Parallel()
	inf := math.Inf(1)
	exts := map[string][3]float64{"world": worldZ, "mirrored": {0, 0, -1}, "nearly mirrored": {1e-16, 0, -1}, "not of length 1": {0, 0, 2.5},
		"tilted": {0.3, -0.4, 0.5}, "slightly tilted": {0.01, 0.01, 1}, "edge on": {1, 0, 0}, "zero": {}, "huge": {1e300, 1e300, 1e300}}
	edits := map[string]func(e *asSeen){
		"plain":            func(*asSeen) {},
		"with height":      func(e *asSeen) { e.z, e.z2 = 3, -4 },
		"with thickness":   func(e *asSeen) { e.thickness = 2 },
		"with bulges":      func(e *asSeen) { e.z, e.p[1].Bulge = 7, 0.5 },
		"widths differ":    func(e *asSeen) { e.widths[3] = 1 },
		"negative width":   func(e *asSeen) { e.widths = []float64{-1, -1, -1, -1, -1, -1} },
		"other alignment":  func(e *asSeen) { e.h, e.v = 2, 0 },
		"another":          func(e *asSeen) { e.h, e.v = 5, 1 },
		"far out":          func(e *asSeen) { e.p[0].P = drawing.Point{X: 1.7e308, Y: 1.7e308}; e.z = 1.7e308 },
		"a full turn":      func(e *asSeen) { e.a, e.b = 0, 2*math.Pi },
		"the other way":    func(e *asSeen) { e.a, e.b = 5, 1 },
		"NaN height":       func(e *asSeen) { e.z = math.NaN() },
		"infinite height":  func(e *asSeen) { e.z = inf },
		"NaN extrusion":    func(e *asSeen) { e.ext[1] = math.NaN() },
		"inf extrusion":    func(e *asSeen) { e.ext[0] = inf },
		"NaN point":        func(e *asSeen) { e.p[0].P.X = math.NaN() },
		"infinite width":   func(e *asSeen) { e.widths[2] = inf },
		"NaN major height": func(e *asSeen) { e.z2 = math.NaN() },
	}
	n, kept := 0, 0
	for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
		plain, poly := newSeenFile(t, ver, false), newSeenFile(t, ver, true)
		for _, kind := range seenKinds {
			s := plain
			if kind == "POLYLINE" {
				s = poly
			}
			for en, ext := range exts {
				if ver != R2000 && en != "mirrored" && (testing.Short() || en != "tilted") {
					continue
				}
				if testing.Short() && ver != R2000 && ver != r2018 {
					continue
				}
				if testing.Short() && en != "world" && en != "mirrored" && en != "tilted" && en != "zero" {
					continue
				}
				for name, edit := range edits {
					if !sampled(8, string(ver), kind, en, name) {
						continue
					}
					e := seenEntity(kind)
					e.ext = ext
					edit(&e)
					if kind == "POLYLINE" && name == "negative width" {
						continue // it stands for a start and an end width (§20.4.11 p. 114)
					}
					t.Run("", func(t *testing.T) {
						t.Logf("%s, %s, %s, %s", ver, kind, en, name)
						if sameAsDXF(t, s, &e) {
							kept++
						}
					})
					n++
				}
			}
		}
	}
	t.Logf("%d of %d kept", kept, n)
}

// By default Read refuses all of them.
func TestReadOutOfPlaneDefault(t *testing.T) {
	t.Parallel()
	for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
		plain, poly := newSeenFile(t, ver, false), newSeenFile(t, ver, true)
		for _, kind := range seenKinds {
			s := plain
			if kind == "POLYLINE" {
				s = poly
			}
			for i, edit := range []func(e *asSeen){
				func(e *asSeen) { e.z = 1 },
				func(e *asSeen) { e.z, e.ext = 1, [3]float64{0, 0, -1} },
			} {
				if !sampled(5, string(ver), kind, strconv.Itoa(i)) {
					continue
				}
				e := seenEntity(kind)
				edit(&e)
				if _, err := Read(bytes.NewReader(s.with(t, &e)), nil); !errors.Is(err, ErrUnsupported) {
					t.Errorf("%s, %s, %d: %v, want ErrUnsupported", ver, kind, i, err)
				}
			}
		}
	}
}

// Nor does it take a text drawn backwards, a pattern, or a width that changes.
func TestReadLooseDefault(t *testing.T) {
	t.Parallel()
	for _, ver := range append([]Version{R2000, R2004}, newerVersions...) {
		plain, poly := newSeenFile(t, ver, false), newSeenFile(t, ver, true)
		for _, kind := range []string{"TEXT", "HATCH", "LWPOLYLINE", "POLYLINE"} {
			s, e := plain, seenEntity(kind)
			if kind == "POLYLINE" {
				s = poly
			}
			e.widths[1] = 2
			if _, err := Read(bytes.NewReader(s.with(t, &e)), nil); !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s, %s: %v, want ErrUnsupported", ver, kind, err)
			}
		}
	}
}

// Every changed byte of such an entity reads without a panic, to finite
// numbers, and fails only with this package's errors.
func TestReadCorruptOutOfPlane(t *testing.T) {
	t.Parallel()
	for _, ver := range []Version{R2000, r2018} {
		s := newSeenFile(t, ver, false)
		if ver == r2018 && testing.Short() {
			continue
		}
		for _, kind := range seenKinds {
			if kind == "POLYLINE" {
				continue
			}
			e := seenEntity(kind)
			e.z, e.ext = 3, [3]float64{0.3, 0.4, -0.5}
			b := s.with(t, &e)
			f, err := parseFile(b, readLimits(nil), false)
			if err != nil {
				t.Fatal(err)
			}
			var data []byte // of the entity, after its size
			if ver == R2000 {
				n, k, _ := readMS(b[f.omap[s.line]:])
				data = b[f.omap[s.line]+k:][:n]
			} else {
				bu := &builder{ver: ver}
				o := bu.newEntity(map[string]int{"LINE": typeLine, "CIRCLE": typeCircle, "ARC": typeArc, "ELLIPSE": typeEllipse, "SPLINE": typeSpline,
					"TEXT": typeText, "LWPOLYLINE": typeLwpolyline, "HATCH": typeHatch}[kind], s.line,
					&entityCommon{mode: entMspace, color: 256, layer: s.layer, lweight: lwCodeByLayer})
				e.put(o, ver, s.style)
				p := o.finish()
				_, k, _ := readMS(p)
				data = p[k : len(p)-2]
			}
			for i := range data {
				for _, x := range []byte{0x01, 0x24, 0x80, 0xFF} {
					if !sampled(4, kind, strconv.Itoa(i), string(x)) {
						continue
					}
					p := bytes.Clone(data)
					p[i] ^= x
					var c []byte
					if ver == R2000 {
						c = relocate(t, s.b, s.line, p)
					} else {
						c = replace(t, s.b, s.line, p)
					}
					d, _, err := skipping(c)
					if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
						t.Fatalf("%s, %s, byte %d: unexpected error %v", ver, kind, i, err)
					}
					if err == nil {
						for _, e := range d.Entities {
							if !finiteEntity(e) {
								t.Fatalf("%s, %s, byte %d: %+v", ver, kind, i, e)
							}
						}
					}
				}
			}
		}
	}
}

// Counts of a HATCH that its data do not hold.
func TestReadHatchCounts(t *testing.T) {
	t.Parallel()
	for _, ver := range []Version{R2000, R2004, r2018} {
		s := newSeenFile(t, ver, false)
		for name, n := range map[string][3]int32{ // gradient colours, source objects, seeds
			"good": {1, 1, 1}, "colours": {math.MaxInt32, 1, 1}, "no colours": {-1, 1, 1},
			"objects": {1, math.MaxInt32, 1}, "no objects": {1, -1, 1},
			"seeds": {1, 1, math.MaxInt32}, "no seeds": {1, 1, -1}, "seeds that wrap": {1, 1, 1 << 28},
		} {
			o := (&builder{ver: ver}).newEntity(typeHatch, s.line, &entityCommon{mode: entMspace, color: 256, layer: s.layer, lweight: lwCodeByLayer})
			m := &o.main
			if ver >= R2004 {
				m.bl(1)
				m.bl(0)
				m.bd(0)
				m.bd(0)
				m.bl(0)
				m.bd(0)
				m.bl(n[0])
				m.bd(0)
				m.bs(0)
				m.bl(0)
				m.rc(0)
				m.text(nil)
			} else if n[0] != 1 {
				continue
			}
			m.bd(0)
			m.bd3(0, 0, 1)
			m.text([]byte("SOLID"))
			m.bit(true)
			m.bit(true)
			m.bl(1)
			m.bl(2)
			m.bit(false)
			m.bit(true)
			m.bl(2)
			m.rd2(1, 2)
			m.rd2(3, 4)
			m.bl(n[1])
			m.bs(0)
			m.bs(1)
			m.bl(n[2])
			m.rd2(1, 2)
			o.hs.handle(softPointer, s.style)
			p := o.finish()
			_, k, _ := readMS(p)
			p = p[k : len(p)-2]
			if ver == R2000 {
				p = relocate(t, s.b, s.line, p)
			} else {
				p = replace(t, s.b, s.line, p)
			}
			d, _, err := skipping(p)
			if name == "good" && (err != nil || len(d.Entities) != 1) || name != "good" && !errors.Is(err, ErrFormat) {
				t.Errorf("%s, %s: %v", ver, name, err)
			}
		}
	}
}

// FuzzReadOutOfPlane puts entities anywhere and compares with cad/dxf.
func FuzzReadOutOfPlane(f *testing.F) {
	f.Add(uint8(0), 0.0, 0.0, -1.0, 3.0, 1.0, 2.0, 0.5, 1.0, 5.0)
	f.Add(uint8(12), 0.3, 0.4, 0.5, 3.0, 1.0, 2.0, 0.5, 1.0, 5.0)
	f.Add(uint8(5), 0.0, 1e-10, 1.0, 3.0, 1.0, 2.0, 0.5, 1.0, 5.0)
	f.Add(uint8(3), 1.0, 0.0, 1e-9, 3.0, 1e300, 2.0, 0.5, 6.0, 5.0)
	files := map[Version]*seenFile{}
	f.Fuzz(func(t *testing.T, kind uint8, n1, n2, n3, z, x, y, r, a, b float64) {
		ver := []Version{R2000, r2018}[kind>>4&1]
		if files[ver] == nil {
			files[ver] = newSeenFile(t, ver, false)
		}
		if !finite(n1, n2, n3, z, x, y, r, a, b) || !finite(deg(a), deg(b)) {
			return
		}
		e := seenEntity(seenKinds[int(kind&15)%8])
		e.ext, e.z, e.z2, e.r, e.a, e.b = [3]float64{n1, n2, n3}, z, y, r, a, b
		e.p[0].P, e.h, e.v = drawing.Point{X: x, Y: y}, int(kind>>5)%6, int(kind>>4)&1
		if kind&0x80 != 0 {
			e.p[1].Bulge = r
		}
		sameAsDXF(t, files[ver], &e)
	})
}
