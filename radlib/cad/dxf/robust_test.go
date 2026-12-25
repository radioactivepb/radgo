package dxf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func writeStr(t *testing.T, d *drawing.Drawing, v Version) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, d, &WriteOptions{Version: v}); err != nil {
		t.Fatal(err)
	}
	validate(t, "write", buf.Bytes())
	return buf.String()
}

func TestFmtFloat(t *testing.T) {
	for _, f := range []float64{1e300, -1.7e308, 1e-20, 5e-324, 123456789012345678, 0.000012345678901234, math.Copysign(0, -1), 1, -2.5, 1e15, 1e-5, 0.41421356237309503, -0.1 - 0.2} {
		s := fmtFloat(f)
		got, err := strconv.ParseFloat(s, 64)
		if err != nil || (got != f && f != 0) || len(s) > 25 {
			t.Errorf("fmtFloat(%v) = %q (parses to %v, %v)", f, s, got, err)
		}
	}
	// Plain decimal from 1e-5 to 1e15 (older readers), E form outside.
	for f, want := range map[float64]string{
		0.41421356237309503: "0.41421356237309503", 1: "1.0", -2.5: "-2.5", 1e15: "1000000000000000.0",
		1e-5: "0.00001", 1e16: "1E+16", 1e-6: "1E-06", 1e300: "1E+300", 0: "0.0",
	} {
		if got := fmtFloat(f); got != want {
			t.Errorf("fmtFloat(%v) = %q, want %q", f, got, want)
		}
	}
}

func TestVersionNames(t *testing.T) {
	// ParseVersion accepts "R2013"; the file must still say AC1027.
	var buf bytes.Buffer
	if err := Write(&buf, &drawing.Drawing{}, &WriteOptions{Version: "R2013"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "$ACADVER\n  1\nAC1027\n") {
		t.Errorf("header: %.200s", buf.String())
	}
}

func TestNilDrawing(t *testing.T) {
	if err := Write(&bytes.Buffer{}, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("got %v", err)
	}
}

func TestWriteFileKeepsOldFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.dxf")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: math.NaN()}}}}
	if err := WriteFile(p, d, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "old" {
		t.Errorf("file was replaced by %q", b)
	}
	if err := WriteFile(p, &drawing.Drawing{}, &WriteOptions{Version: "AC1009"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "old" {
		t.Errorf("file was replaced by %q", b)
	}
}

func TestHandleSeed(t *testing.T) {
	// $HANDSEED was the constant FFFFFF, so a file with more handles
	// than that had handles above its own seed. Start the counter near
	// the old limit; validate checks every handle against the seed.
	d := &drawing.Drawing{}
	for i := 0; i < 300; i++ {
		d.Entities = append(d.Entities, &drawing.Line{Style: drawing.Style{Layer: fmt.Sprint("L", i)}})
	}
	w, err := newWriter(&bytes.Buffer{}, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w.w.Reset(&buf)
	w.handle += 0xFFFF00
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	validate(t, "late handles", buf.Bytes())
}

func TestTextCannotInjectGroups(t *testing.T) {
	in := "x\n  0\nENDSEC\n  0\nEOF\r\n  8\nhack"
	for _, v := range []Version{R2000, R2018} {
		s := writeStr(t, &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: in}}}, v)
		if strings.Count(s, "EOF") != 2 || strings.Count(s, "ENDSEC") != 7 {
			t.Errorf("%s: text broke out of its value", v)
		}
		d, err := Read(strings.NewReader(s), nil)
		if err != nil || len(d.Entities) != 1 {
			t.Fatalf("%s: %v", v, err)
		}
		if got := d.Entities[0].(*drawing.Text).Value; got != "x   0 ENDSEC   0 EOF    8 hack" {
			t.Errorf("%s: got %q", v, got)
		}
	}
}

func TestTextEscapes(t *testing.T) {
	const in = "é Ω 漢 😀"
	s := writeStr(t, &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: in}}}, R2000)
	for _, r := range s {
		if r > 127 {
			t.Fatalf("non-ASCII %q in an R2000 file", r)
		}
	}
	d, err := Read(strings.NewReader(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Entities[0].(*drawing.Text).Value; got != in {
		t.Errorf("got %q want %q", got, in)
	}
}

func TestLongStringsAreCut(t *testing.T) {
	long := strings.Repeat("é", 3000)
	for _, v := range []Version{R2000, R2018} {
		d := &drawing.Drawing{Entities: []drawing.Entity{
			&drawing.Text{Height: 1, Value: long},
			&drawing.Line{Style: drawing.Style{Layer: long}},
		}}
		writeStr(t, d, v) // validate: values at most 2049 bytes, names 255
	}
}

func TestNamesAreCleaned(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Line{Style: drawing.Style{Layer: "a<b>:c", Linetype: "nope"}},
		&drawing.Line{Style: drawing.Style{Layer: "A_B__C"}},
		&drawing.Text{Height: 1, Value: "t", TextStyle: "missing"},
	}}
	d.Layers = []drawing.Layer{{Name: ""}, {Name: "Dup"}, {Name: "DUP"}}
	d.TextStyles = []drawing.TextStyle{{Name: "standard", FontFile: "x.shx"}, {Name: "S"}, {Name: "s"}}
	d.Linetypes = []drawing.Linetype{{Name: "continuous"}, {Name: "L"}, {Name: "l"}}
	s := writeStr(t, d, R2018)
	if strings.Contains(s, "a<b>") || strings.Contains(s, "nope") {
		t.Error("illegal characters or an undefined linetype were written")
	}
	got, err := Read(strings.NewReader(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range got.Layers {
		names = append(names, l.Name)
	}
	if want := "0 Dup a_b__c"; strings.Join(names, " ") != want {
		t.Errorf("layers %q, want %q", names, want)
	}
	if len(got.TextStyles) != 1 || len(got.Linetypes) != 1 {
		t.Errorf("styles %v linetypes %v", got.TextStyles, got.Linetypes)
	}
}

func TestDegenerateEntitiesAreLeftOut(t *testing.T) {
	pt := func(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Polyline{}, &drawing.Polyline{Vertices: []drawing.Vertex{{}}},
		&drawing.Hatch{}, &drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: pt(1, 0)}}}},
		&drawing.Circle{}, &drawing.Circle{Radius: -1},
		&drawing.Arc{Radius: 1, StartAngle: 10, EndAngle: 10}, &drawing.Arc{},
		&drawing.Ellipse{}, &drawing.Ellipse{MajorAxis: pt(1, 0), EndParam: 6},
		&drawing.Spline{Degree: 3, ControlPoints: []drawing.Point{{}}, Knots: []float64{0}},
		&drawing.Text{Height: -1, Value: "x"}, &drawing.Text{Height: 1},
		&drawing.Line{}, // zero length is valid
	}}
	s := writeStr(t, d, R2018)
	if n := strings.Count(s, "  0\nLINE\n"); n != 1 {
		t.Errorf("%d lines", n)
	}
	for _, k := range []string{"LWPOLYLINE", "HATCH", "CIRCLE", "ARC", "ELLIPSE", "SPLINE", "TEXT"} {
		if strings.Contains(s, "  0\n"+k+"\n") {
			t.Errorf("%s written", k)
		}
	}
}

func TestFullTurnArcIsCircle(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Arc{Radius: 2, StartAngle: 0, EndAngle: 360}}}
	got, err := Read(strings.NewReader(writeStr(t, d, R2018)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := got.Entities[0].(*drawing.Circle); !ok || c.Radius != 2 {
		t.Errorf("got %+v", got.Entities[0])
	}
}

// Near-full-turn and sliver arcs keep their sweep (issue #32): the sweep
// comes from the angle difference, not from the two angles reduced to
// [0, 360) on their own, which rounded -10 to -10-1e-14 to equal angles
// (left out) and -1e-15 to 0 to 360 to 0.
func TestNearFullTurnArcs(t *testing.T) {
	for _, c := range []struct{ start, end, want float64 }{
		{0, 359.999, 359.999},
		{0, 360 - 1e-9, 360 - 1e-9},
		{0, 360 - 1e-13, 360},
		{10, 10 - 1e-13, 360},
		{-10, -10 - 1e-14, 360},
		{-1e-15, -2e-15, 360},
		{0, -1e-15, 360},
		{0, -0.001, 359.999}, // negative direction wraps through 0
		{0, -359.999, 0.001}, // likewise, the short way
		{-90, -180, 270},
		{0, 1e-9, 1e-9},
		{0, 1e-13, 1e-13},
		{-1e-15, 0, 0},
		{350, 10, 20},
		{10, 350, 340},
		{0, 360, 360}, {360, 0, 360}, {0, -360, 360}, {-360, 0, 360}, {0, 720, 360},
		{10, 10, 0},
	} {
		d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Arc{Radius: 1, StartAngle: c.start, EndAngle: c.end}}}
		got, err := Read(strings.NewReader(writeStr(t, d, R2018)), nil)
		if err != nil {
			t.Fatal(err)
		}
		sweep := 0.0
		if len(got.Entities) > 0 {
			switch e := got.Entities[0].(type) {
			case *drawing.Circle:
				sweep = 360
			case *drawing.Arc:
				if !(e.StartAngle >= 0 && e.StartAngle < 360 && e.EndAngle >= 0 && e.EndAngle < 360) || e.StartAngle == e.EndAngle {
					t.Errorf("%v to %v: written as ARC %v to %v", c.start, c.end, e.StartAngle, e.EndAngle)
					continue
				}
				sweep = e.EndAngle - e.StartAngle
				if sweep < 0 {
					sweep += 360
				}
			default:
				t.Fatalf("%v to %v: %T", c.start, c.end, e)
			}
		}
		if math.Abs(sweep-c.want) > 1e-9 {
			t.Errorf("%v to %v: sweep %v, want %v", c.start, c.end, sweep, c.want)
		}
	}
}

func TestTextVAlignWritesAlignPoint(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: "x", Insert: drawing.Point{X: 1}, Align: drawing.Point{X: 5, Y: 6}, VAlign: drawing.VAlignMiddle}}}
	got, err := Read(strings.NewReader(writeStr(t, d, R2018)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tx := got.Entities[0].(*drawing.Text); tx.Align != (drawing.Point{X: 5, Y: 6}) || tx.VAlign != drawing.VAlignMiddle {
		t.Errorf("got %+v", tx)
	}
}

func TestEllipseRatioAboveOne(t *testing.T) {
	// Major 1 along x, "ratio" 2: the minor axis is 2, along y. The file
	// needs the long axis as the major one. Compare points on the curve.
	e := &drawing.Ellipse{Center: drawing.Point{X: 3, Y: 4}, MajorAxis: drawing.Point{X: 1}, Ratio: 2, StartParam: 0.5, EndParam: 2}
	got, err := Read(strings.NewReader(writeStr(t, &drawing.Drawing{Entities: []drawing.Entity{e}}, R2018)), nil)
	if err != nil {
		t.Fatal(err)
	}
	g := got.Entities[0].(*drawing.Ellipse)
	if g.Ratio <= 0 || g.Ratio > 1 {
		t.Fatalf("ratio %v", g.Ratio)
	}
	at := func(e *drawing.Ellipse, t float64) drawing.Point {
		u := e.MajorAxis
		v := drawing.Point{X: -u.Y * e.Ratio, Y: u.X * e.Ratio}
		return e.Center.Add(u.Scale(math.Cos(t))).Add(v.Scale(math.Sin(t)))
	}
	for _, f := range []float64{0, 0.5, 1} {
		a := at(e, e.StartParam+f*(e.EndParam-e.StartParam))
		span := g.EndParam - g.StartParam
		if span < 0 {
			span += 2 * math.Pi
		}
		b := at(g, g.StartParam+f*span)
		if a.Dist(b) > 1e-9 {
			t.Errorf("f=%v: %v vs %v", f, a, b)
		}
	}
}

func TestLineweightsAreStandard(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{Style: drawing.Style{Lineweight: 12345}}, &drawing.Line{Style: drawing.Style{Lineweight: 26}}}}
	s := writeStr(t, d, R2018)
	if strings.Contains(s, "370\n12345\n") || strings.Contains(s, "370\n26\n") || !strings.Contains(s, "370\n25\n") {
		t.Error("non-standard lineweight written")
	}
}

func TestHugeExtents(t *testing.T) {
	d := &drawing.Drawing{Min: drawing.Point{X: -1.7e308, Y: -1.7e308}, Max: drawing.Point{X: 1.7e308, Y: 1.7e308}}
	s := writeStr(t, d, R2018)
	if strings.Contains(s, "Inf") || strings.Contains(s, "NaN") {
		t.Error("non-finite number written")
	}
}

// FuzzWrite builds drawings from fuzzed numbers and strings: Write must
// either refuse them with ErrInvalid or give a file that passes validate
// and reads back.
func FuzzWrite(f *testing.F) {
	f.Add("A", "text", 1.0, 2.0, 3.0, uint8(0))
	f.Add("a<b>\n0", "x\n0\nEOF", math.Inf(1), 1e300, -1.0, uint8(7))
	f.Add("é😀", "Ω", 1e-300, 0.0, 400.0, uint8(200))
	f.Add("^", "text", 31.0, -10.0, 21.0, uint8(22))
	f.Fuzz(func(t *testing.T, name, val string, a, b, c float64, k uint8) {
		pt := drawing.Point{X: a, Y: b}
		st := drawing.Style{Layer: name, Linetype: name, ACI: int(k) * 3, Lineweight: int(k) * 7}
		d := &drawing.Drawing{
			Units: drawing.Units(k % 4), Min: pt, Max: drawing.Point{X: c, Y: a},
			Layers:     []drawing.Layer{{Name: name, ACI: int(k) * 3, Lineweight: int(k) * 7, Linetype: name, Off: k&1 != 0, Frozen: k&4 != 0, Locked: k&8 != 0, TrueColor: k&16 != 0}},
			Linetypes:  []drawing.Linetype{{Name: name, Description: val, Pattern: []float64{a, b}}},
			TextStyles: []drawing.TextStyle{{Name: name, FontFile: val, Family: val}},
			Entities: []drawing.Entity{
				&drawing.Line{Style: st, P1: pt, P2: drawing.Point{X: c}},
				&drawing.Circle{Style: st, Center: pt, Radius: c},
				&drawing.Arc{Style: st, Center: pt, Radius: b, StartAngle: a, EndAngle: c},
				&drawing.Polyline{Style: st, Closed: k&1 == 0, Vertices: []drawing.Vertex{{P: pt, Bulge: c}, {P: drawing.Point{X: c, Y: c}}}},
				&drawing.Ellipse{Style: st, Center: pt, MajorAxis: drawing.Point{X: c, Y: b}, Ratio: a, StartParam: b, EndParam: c},
				&drawing.Spline{Style: st, Degree: int(k % 5), ControlPoints: []drawing.Point{pt, pt, pt, pt}, Knots: []float64{0, 0, 0, 0, a, b, c, 1}},
				&drawing.Text{Style: st, Insert: pt, Align: pt, Height: c, Value: val, TextStyle: name, HAlign: drawing.HAlign(k % 8), VAlign: drawing.VAlign(k % 5), WidthScale: a},
				&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{{{P: pt}, {P: drawing.Point{X: c}}, {P: drawing.Point{Y: c}}}}},
			},
		}
		if k&2 == 0 {
			l := drawing.Layout{Name: name, Width: math.Abs(a), Height: math.Abs(b), Min: pt, Max: drawing.Point{X: c, Y: c}}
			d.Layouts = []drawing.Layout{l, l, {Name: val, Width: 17, Height: 11, Max: drawing.Point{X: 17, Y: 11}}}
		}
		for _, v := range []Version{R2000, R2018} {
			var buf bytes.Buffer
			err := Write(&buf, d, &WriteOptions{Version: v})
			if errors.Is(err, ErrInvalid) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			validate(t, string(v), buf.Bytes())
			if _, err := Read(bytes.NewReader(buf.Bytes()), nil); err != nil {
				t.Fatalf("%s: read back: %v", v, err)
			}
		}
	})
}
