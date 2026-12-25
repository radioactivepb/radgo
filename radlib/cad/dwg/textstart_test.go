package dwg

import (
	"bytes"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// TestAlignedText: aligned text starts, and fitted text is as wide, as
// AutoCAD 2004 worked out for the same text in Arial (#11). A file that
// gives the alignment point as the start shows all of it starting there.
func TestAlignedText(t *testing.T) {
	t.Parallel()
	pt := func(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }
	for _, ver := range []Version{R2000, R2004} {
		for _, c := range []struct {
			text  drawing.Text
			start drawing.Point
			width float64
		}{
			{drawing.Text{Value: "ends at cross", HAlign: drawing.AlignRight, Align: pt(325, 156)}, pt(291.7667, 156), 1},
			{drawing.Text{Value: "centred on cross", HAlign: drawing.AlignCenter, Align: pt(325, 144)}, pt(304.3452, 144), 1},
			{drawing.Text{Value: "middle on cross", HAlign: drawing.AlignCenter, VAlign: drawing.VAlignMiddle, Align: pt(325, 130)}, pt(305.4338, 128), 1},
			{drawing.Text{Value: "fitted between crosses", HAlign: drawing.AlignFit, Insert: pt(280, 114), Align: pt(370, 114)}, pt(280, 114), 1.6187368},
		} {
			for _, insert := range []drawing.Point{c.text.Insert, c.text.Align, c.start, pt(-900, 3)} {
				if c.text.HAlign == drawing.AlignFit {
					insert = c.text.Insert // the first of the two points
				}
				e := c.text
				e.Insert, e.Height = insert, 4
				d, err := Read(bytes.NewReader(mustWriteAs(t, &drawing.Drawing{Entities: []drawing.Entity{&e}}, ver)), nil)
				if err != nil {
					t.Fatal(err)
				}
				g := d.Entities[0].(*drawing.Text)
				if math.Hypot(g.Insert.X-c.start.X, g.Insert.Y-c.start.Y) > 0.002 || math.Abs(g.WidthScale-c.width) > 1e-4 || g.Align != c.text.Align || g.Height != 4 {
					t.Errorf("%v, %q with start %v: starts at %v, want %v; width factor %v, want %v", ver, e.Value, insert, g.Insert, c.start, g.WidthScale, c.width)
				}
			}
		}
	}
}

// ends returns where a text drawn as p begins and ends on its baseline.
func ends(p placed, value string, ts drawing.TextStyle) (a, b drawing.Point) {
	w, _ := textWidth(value, ts)
	w *= p.height * p.width
	sin, cos := math.Sincos(p.rotation * math.Pi / 180)
	return p.start, drawing.Point{X: p.start.X + w*cos, Y: p.start.Y + w*sin}
}

func TestPlaceText(t *testing.T) {
	arial := drawing.TextStyle{FontFile: "arial.ttf"}
	near := func(a, b drawing.Point) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) < 1e-9 }
	const deg = 30.0
	sin, cos := math.Sincos(deg * math.Pi / 180)
	at := func(along, up float64) drawing.Point {
		return drawing.Point{X: 7 + along*cos - up*sin, Y: 5 + along*sin + up*cos}
	}
	for _, c := range []struct {
		h     drawing.HAlign
		v     drawing.VAlign
		where float64 // of Align, from the start (0) to the end (1)
		up    float64 // of Align over the baseline, in heights
	}{
		{drawing.AlignLeft, drawing.VAlignTop, 0, 1},
		{drawing.AlignLeft, drawing.VAlignBottom, 0, -0.296043656},
		{drawing.AlignCenter, drawing.VAlignTop, 0.5, 1},
		{drawing.AlignRight, drawing.VAlignMiddle, 1, 0.5},
		{alignMiddle, drawing.VAlignBaseline, 0.5, 0.5},
	} {
		e := &drawing.Text{Value: "TB1-14", Height: 2, Rotation: deg, Align: at(0, 0), HAlign: c.h, VAlign: c.v}
		p := placeText(e, arial, 0.5)
		a, b := ends(p, e.Value, arial)
		got := drawing.Point{X: a.X + c.where*(b.X-a.X) - 2*c.up*sin, Y: a.Y + c.where*(b.Y-a.Y) + 2*c.up*cos}
		if math.Hypot(got.X-e.Align.X, got.Y-e.Align.Y) > 1e-6 || p.height != 2 || p.width != 0.5 || p.rotation != deg {
			t.Errorf("%d/%d: the alignment point is %v, want %v (%+v)", c.h, c.v, got, e.Align, p)
		}
	}
	for _, h := range []drawing.HAlign{alignAligned, drawing.AlignFit} {
		e := &drawing.Text{Value: "TB1-14", Height: 2, Insert: at(0, 0), Align: at(40, 0), HAlign: h}
		p := placeText(e, arial, 1)
		if a, b := ends(p, e.Value, arial); !near(a, e.Insert) || !near(b, e.Align) {
			t.Errorf("%d: from %v to %v, want %v to %v", h, a, b, e.Insert, e.Align)
		}
		if h == drawing.AlignFit && p.height != 2 || h == alignAligned && p.width != 1 {
			t.Errorf("%d: %+v", h, p)
		}
	}
	// With a font whose widths are not known, a start that may be right stays.
	shx := drawing.TextStyle{FontFile: "romans.shx"}
	e := &drawing.Text{Value: "TB1-14", Height: 2, Insert: drawing.Point{X: 11}, Align: drawing.Point{X: 20}, HAlign: drawing.AlignRight}
	if p := placeText(e, shx, 1); p.start != e.Insert {
		t.Errorf("SHX: start %v, want %v kept", p.start, e.Insert)
	}
	e.Insert = drawing.Point{X: 25}
	if p := placeText(e, shx, 1); p.start != (drawing.Point{X: 8}) {
		t.Errorf("SHX: start %v, want 8", p.start)
	}
	// One that is not on the right baseline, or too far off, does not, as
	// one from before the text was changed.
	for _, ts := range []drawing.TextStyle{shx, {FontFile: "times.ttf"}, arial} {
		for v, up := range map[drawing.VAlign]float64{drawing.VAlignTop: 1, drawing.VAlignMiddle: 0.5} {
			e := &drawing.Text{Value: "NOTE", Height: 4, Insert: drawing.Point{X: 100, Y: 50}, Align: drawing.Point{X: 100, Y: 50}, VAlign: v}
			if p := placeText(e, ts, 1); !near(p.start, drawing.Point{X: 100, Y: 50 - 4*up}) {
				t.Errorf("%s, vertical alignment %d: start %v", ts.FontFile, v, p.start)
			}
		}
		e := &drawing.Text{Value: "NOTE", Height: 4, Align: drawing.Point{X: 100, Y: 50}, Insert: drawing.Point{X: 100, Y: 50}, VAlign: drawing.VAlignBottom}
		if p := placeText(e, ts, 1); !(p.start.Y > 50.4) {
			t.Errorf("%s, bottom: start %v", ts.FontFile, p.start)
		}
		e = &drawing.Text{Value: "12345678", Height: 4, Align: drawing.Point{X: 100}, Insert: drawing.Point{X: 87.5}, HAlign: drawing.AlignRight}
		if p := placeText(e, ts, 1); p.start == e.Insert {
			t.Errorf("%s: the start of a text half as long is kept", ts.FontFile)
		}
	}
	fit := &drawing.Text{Value: "NOTE", Height: 4, Align: drawing.Point{X: 20}, HAlign: drawing.AlignFit}
	for has, want := range map[float64]float64{1.1: 1.1, 0.5: 1.25, 1: 1.25} {
		if p := placeText(fit, shx, has); p.width != want {
			t.Errorf("SHX, fitted, width factor %v gives %v, want %v", has, p.width, want)
		}
	}
	// Two points in one place, or numbers past what a file holds, do no harm.
	for _, e := range []*drawing.Text{
		{Value: "A", Height: 2, HAlign: drawing.AlignFit},
		{Value: "A", Height: 1e-300, Align: drawing.Point{X: 1e300}, HAlign: drawing.AlignFit},
		{Value: "AAA", Height: 1e308, Align: drawing.Point{X: -1.7e308}, HAlign: drawing.AlignRight},
		{Value: "", Height: 2, Align: drawing.Point{X: 1}, HAlign: alignAligned},
	} {
		if p := placeText(e, arial, 1); !p.sound() {
			t.Errorf("%+v: %+v", e, p)
		}
	}
}

func TestTextWidth(t *testing.T) {
	const a, bold = 1366.0 / arialCapital, 1479.0 / arialCapital // the A of Arial
	for _, c := range []struct {
		value string
		ts    drawing.TextStyle
		width float64
		known bool
	}{
		{"A", drawing.TextStyle{FontFile: "arial.ttf"}, a, true},
		{"A", drawing.TextStyle{FontFile: `C:\WINDOWS\Fonts\ARIAL.TTF`}, a, true},
		{"A", drawing.TextStyle{FontFile: "arial.ttf", Family: "Arial", Bold: true}, bold, true},
		{"A", drawing.TextStyle{FontFile: "arialbd.ttf"}, bold, true},
		{"A", drawing.TextStyle{FontFile: "x.ttf", Family: "arial"}, a, true},
		{"A", drawing.TextStyle{FontFile: "times.ttf"}, a, false},
		{"A", drawing.TextStyle{FontFile: "arial.ttf", Family: "Times New Roman"}, a, false},
		{"Aé", drawing.TextStyle{FontFile: "romans.shx", Family: "Arial"}, 2, false},
		{"%%uA%%u", drawing.TextStyle{FontFile: "arial.ttf"}, a, true},
		{"%%d", drawing.TextStyle{FontFile: "arial.ttf"}, 819.0 / arialCapital, true},
		{"%%065", drawing.TextStyle{FontFile: "arial.ttf"}, 1139.0 / arialCapital, false},
		{"Ω", drawing.TextStyle{FontFile: "arial.ttf"}, float64(arialOther) / arialCapital, false},
	} {
		if w, known := textWidth(c.value, c.ts); math.Abs(w-c.width) > 1e-12 || known != c.known {
			t.Errorf("%q in %+v: %v, %v, want %v, %v", c.value, c.ts, w, known, c.width, c.known)
		}
	}
}
