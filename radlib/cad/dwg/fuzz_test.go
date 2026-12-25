package dwg

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// fuzzSource turns fuzz input into values; it returns zeros when the
// input runs out.
type fuzzSource struct{ b []byte }

func (s *fuzzSource) u8() byte {
	if len(s.b) == 0 {
		return 0
	}
	v := s.b[0]
	s.b = s.b[1:]
	return v
}

func (s *fuzzSource) f64() float64 {
	if len(s.b) < 8 {
		return float64(s.u8()) / 4
	}
	v := math.Float64frombits(binary.LittleEndian.Uint64(s.b))
	s.b = s.b[8:]
	return v
}

func (s *fuzzSource) pt() drawing.Point { return drawing.Point{X: s.f64(), Y: s.f64()} }

func (s *fuzzSource) str() string {
	n := int(s.u8() % 12)
	r := make([]rune, n)
	for i := range r {
		c := s.u8()
		if c&0x80 != 0 {
			r[i] = rune(c) * 7 // some non-ASCII runes
		} else {
			r[i] = rune(c)
		}
	}
	return string(r)
}

func (s *fuzzSource) style() drawing.Style {
	layers := []string{"", "0", "A", "b", "B"}
	lts := []string{"", "ByLayer", "ByBlock", "Continuous", "DASH", "Other"}
	st := drawing.Style{
		Layer:      layers[int(s.u8())%len(layers)],
		ACI:        int(int8(s.u8())) * 3,
		Color:      drawing.Color{R: s.u8(), G: s.u8(), B: s.u8()},
		Lineweight: int(int8(s.u8())),
		Hairline:   s.u8()&1 == 1,
		Linetype:   lts[int(s.u8())%len(lts)],
	}
	st.TrueColor = st.Color.R&1 != 0 // no byte of its own: the corpus stays as it is
	return st
}

// fuzzDrawing builds a drawing from fuzz input.
func fuzzDrawing(b []byte) *drawing.Drawing {
	s := &fuzzSource{b}
	d := &drawing.Drawing{Units: drawing.Units(s.u8() % 3), Min: s.pt(), Max: s.pt()}
	d.EnsureLayer("A", drawing.Color{R: s.u8()})
	d.EnsureLinetype(drawing.Linetype{Name: "DASH", Pattern: []float64{s.f64(), -s.f64()}})
	d.EnsureTextStyle(drawing.TextStyle{Name: "T", FontFile: "romans.shx"})
	for len(s.b) > 0 && len(d.Entities) < 64 {
		st := s.style()
		var e drawing.Entity
		switch s.u8() % 8 {
		case 0:
			e = &drawing.Line{Style: st, P1: s.pt(), P2: s.pt()}
		case 1:
			e = &drawing.Circle{Style: st, Center: s.pt(), Radius: s.f64()}
		case 2:
			e = &drawing.Arc{Style: st, Center: s.pt(), Radius: s.f64(), StartAngle: s.f64(), EndAngle: s.f64()}
		case 3:
			p := &drawing.Polyline{Style: st, Closed: s.u8()&1 == 1}
			p.LineWidth = math.Abs(float64(int8(s.u8())) / 8)
			for n := int(s.u8()%6) + 1; n > 0; n-- {
				p.Vertices = append(p.Vertices, drawing.Vertex{P: s.pt(), Bulge: s.f64()})
			}
			e = p
		case 4:
			e = &drawing.Ellipse{Style: st, Center: s.pt(), MajorAxis: s.pt(), Ratio: s.f64(), StartParam: s.f64(), EndParam: s.f64()}
		case 5:
			deg := int(s.u8()%3) + 1
			sp := &drawing.Spline{Style: st, Degree: deg, Closed: s.u8()&1 == 1}
			n := deg + 1 + int(s.u8()%3)
			for i := 0; i < n; i++ {
				sp.ControlPoints = append(sp.ControlPoints, s.pt())
			}
			for i := 0; i < n+deg+1; i++ {
				sp.Knots = append(sp.Knots, float64(i))
			}
			e = sp
		case 6:
			styles := []string{"", "Standard", "T", "New"}
			e = &drawing.Text{Style: st, Insert: s.pt(), Align: s.pt(), Height: s.f64(), Rotation: s.f64(),
				WidthScale: s.f64(), Oblique: s.f64(), Value: s.str(), TextStyle: styles[int(s.u8())%len(styles)],
				HAlign: drawing.HAlign(s.u8() % 6), VAlign: drawing.VAlign(s.u8() % 4)}
		case 7:
			h := &drawing.Hatch{Style: st}
			for n := int(s.u8()%3) + 1; n > 0; n-- {
				var loop []drawing.Vertex
				for k := int(s.u8()%4) + 2; k > 0; k-- {
					loop = append(loop, drawing.Vertex{P: s.pt(), Bulge: s.f64()})
				}
				h.Loops = append(h.Loops, loop)
			}
			e = h
		}
		d.Entities = append(d.Entities, e)
	}
	s = &fuzzSource{b} // sheets take the same bytes again
	for n := len(b) % 4; n > 0; n-- {
		d.Layouts = append(d.Layouts, drawing.Layout{Name: s.str(), Width: s.f64(), Height: s.f64(), Min: s.pt(), Max: s.pt()})
	}
	return d
}

// FuzzWrite writes random drawings and checks that the test reader
// reads back what was written, or that Write rejects the drawing with
// ErrInvalid and writes nothing.
func FuzzWrite(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("\x01\x00\x00\x00\x00\x00\x00\xf0\x3f\x02\x03\x04\x05\x06\x07\x08\x09"))
	f.Add(bytes.Repeat([]byte{0x40, 0x13, 0x77, 0x01}, 40))
	// Arcs at the circle boundary: a full turn that float rounding
	// leaves non-zero mod 360, sweeps past a turn, and angles that
	// collapse once stored in radians.
	for _, a := range [][2]float64{
		{152.2, 512.2}, {0, 400}, {400, 0}, {0, -400},
		{0, -1e-15}, {-1e-15, 0}, {0, 5e-324},
	} {
		f.Add(arcSeed(a[0], a[1]))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		fuzzWrite(t, b, R2000)
		fuzzWrite(t, b, R2004)
		for _, v := range newerVersions {
			fuzzWrite(t, b, v)
		}
	})
}

func fuzzWrite(t *testing.T, b []byte, v Version) {
	d := fuzzDrawing(b)
	var buf bytes.Buffer
	if err := Write(&buf, d, &Options{Version: v}); err != nil {
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("unexpected error %v", err)
		}
		if buf.Len() != 0 {
			t.Fatal("bytes written on error")
		}
		return
	}
	rf, err := readDWG(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got, err := rf.toDrawing()
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.verifyAll(); err != nil {
		t.Fatal(err)
	}
	if len(got.Layouts) > len(d.Layouts) {
		t.Fatalf("%d layouts, want %d", len(got.Layouts), len(d.Layouts))
	}
	want := fuzzDrawing(b)
	for _, e := range want.Entities { // Write works out where aligned text starts
		if e, ok := e.(*drawing.Text); ok {
			ts, width := drawing.TextStyle{Name: "Standard", FontFile: "arial.ttf"}, e.WidthScale
			for _, s := range want.TextStyles {
				if equalFold(s.Name, cmp.Or(e.TextStyle, "Standard")) {
					ts = s
				}
			}
			if width == 0 {
				width = 1
			}
			p := placeText(e, ts, width)
			e.Insert, e.Height, e.WidthScale, e.Rotation = p.start, p.height, p.width, p.rotation
		}
	}
	normalizeAs(want, v)
	// got is in stored form already: normalizing it again would take a
	// near-full-turn ARC (end just below start) for a circle.
	if len(got.Entities) != len(want.Entities) {
		t.Fatalf("%d entities, want %d", len(got.Entities), len(want.Entities))
	}
	for i := range want.Entities {
		w := want.Entities[i]
		// Layer and linetype names are case-insensitive: the
		// reader reports the first spelling used.
		ws, gs := w.EntityStyle(), got.Entities[i].EntityStyle()
		if equalFold(ws.Layer, gs.Layer) {
			ws.Layer = gs.Layer
		}
		if equalFold(ws.Linetype, gs.Linetype) {
			ws.Linetype = gs.Linetype
		}
		if t2, ok := w.(*drawing.Text); ok && equalFold(t2.TextStyle, got.Entities[i].(*drawing.Text).TextStyle) {
			t2.TextStyle = got.Entities[i].(*drawing.Text).TextStyle
		}
		if !reflect.DeepEqual(got.Entities[i], w) && !sameNaNFree(got.Entities[i], w) {
			t.Fatalf("entity %d:\n got %+v\nwant %+v", i, got.Entities[i], w)
		}
	}
}

// arcSeed is fuzz input that fuzzDrawing turns into one arc of radius 1
// from start to end degrees.
func arcSeed(start, end float64) []byte {
	b := make([]byte, 1+16+16+1+16)   // units, Min, Max, layer A colour, DASH pattern
	b = append(b, make([]byte, 8)...) // style
	b = append(b, 2)                  // kind: arc
	for _, v := range []float64{0, 0, 1, start, end} {
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	}
	return b
}

func equalFold(a, b string) bool {
	return len(a) == len(b) && bytes.EqualFold([]byte(a), []byte(b))
}

// sameNaNFree reports equality where the only differences are signed
// zeros, which compare equal as numbers but not with reflect.
func sameNaNFree(a, b drawing.Entity) bool {
	return reflect.DeepEqual(zeroSign(a), zeroSign(b))
}

func zeroSign(e drawing.Entity) drawing.Entity {
	fix := func(f *float64) {
		if *f == 0 {
			*f = 0
		}
	}
	fixP := func(p *drawing.Point) { fix(&p.X); fix(&p.Y) }
	switch e := e.(type) {
	case *drawing.Line:
		fixP(&e.P1)
		fixP(&e.P2)
	case *drawing.Text:
		fixP(&e.Insert)
		fixP(&e.Align)
	}
	return e
}
