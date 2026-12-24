package expand

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func lay(t *testing.T, m MText, s Style) []*drawing.Text {
	t.Helper()
	ts, ok := m.layout(s, 1000)
	if !ok {
		t.Fatal("over the limit")
	}
	return ts
}

func values(ts []*drawing.Text) string {
	var s []string
	for _, e := range ts {
		s = append(s, e.Value)
	}
	return strings.Join(s, "|")
}

func TestMTextCodes(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                         "plain",
		`one\Ptwo\P\Pthree`:             "one|two|three",
		"a^Jb\nc\\Xd\\Ne":               "a|b|c|d|e",
		`\A1;7.07`:                      "7.07",
		`{\fArial|b0|i0|c186|p34;A}b`:   "Ab",
		`\Fsimplex.shx;\W0.7;\T1.0;\Lx`: "x",
		`\pi0,l2,xqc;mid`:               "mid",
		`\\P \{x\}`:                     `\P {x}`,
		`a\~b`:                          "a b",
		`4'-0{\H1x;\S1#4;}"`:            `4'-0 1/4"`,
		`3\S1/2;"`:                      `3 1/2"`,
		`5\S+0.1^-0.2;`:                 "5 +0.1 -0.2",
		`m\S2^ ;`:                       "m2",
		`H\S^ 2;O`:                      "H2O",
		`\S1\/2/3;`:                     "1/2/3",
		`x\Sunended`:                    "xunended",
		`a^Ib^ c^Md^`:                   "a b^cd^",
		`\M+182A0;\M+5B0A1`:             "あ;啊",
		`\M+Z1234;x`:                    "+Z1234;x",
		`\C1`:                           "1",
		`\zq`:                           `\zq`,
		`end\`:                          `end\`,
		"}}{{a}":                        "a",
		"\x01b\x7f":                     "b\x7f",
		"   ":                           "",
		"":                              "",
		"  in  ":                        "  in",
		strings.Repeat("{", 5000) + "a" + strings.Repeat("}", 5000) + "b": "ab",
	} {
		if got := values(lay(t, MText{Value: in, Height: 1}, Style{})); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// TestMTextTime: codes without their ; must not each look for one to the
// end of the text.
func TestMTextTime(t *testing.T) {
	start := time.Now()
	lay(t, MText{Value: strings.Repeat(`\H`, 2_000_000), Height: 1}, Style{})
	if d := time.Since(start); d > 20*time.Second { // 100 s and more when each does
		t.Error(d)
	}
}

func TestMTextLook(t *testing.T) {
	m := MText{Style: drawing.Style{Layer: "L", ACI: drawing.ACIByBlock}, TextStyle: "S", Height: 2,
		Value: `a\P{\H1.5x;\W0.8x;\Q10;\C1;b}c\P\H5;\c255;d\P\C0;e\Pf\H0;\H-1x;\Hx;\W;\C999;`}
	got := lay(t, m, Style{Width: 0.5, Oblique: 3})
	want := []struct {
		height, width, oblique float64
		aci                    int
		true                   bool
	}{{2, 0.5, 3, -1, false}, {3, 0.4, 10, 1, false}, {5, 0.5, 3, 10, true}, {5, 0.5, 3, -1, false}, {5, 0.5, 3, -1, false}}
	if len(got) != len(want) {
		t.Fatal(values(got))
	}
	for i, w := range want {
		g := got[i]
		if math.Abs(g.Height-w.height)+math.Abs(g.WidthScale-w.width)+math.Abs(g.Oblique-w.oblique) > 1e-9 || g.Layer != "L" || g.TextStyle != "S" || g.TrueColor != w.true {
			t.Errorf("line %d: %+v, want %+v", i, *g, w)
		}
		if !w.true && g.ACI != w.aci {
			t.Errorf("line %d: index %d, want %d", i, g.ACI, w.aci)
		}
	}
	if got[2].Color != (drawing.Color{R: 255}) {
		t.Errorf("\\c255 is %v, want red", got[2].Color)
	}
}

func TestMTextPlace(t *testing.T) {
	for _, c := range []struct {
		attach  int
		align   drawing.HAlign
		x       float64
		ys      [2]float64
		para    string
		paraX   float64
		paraFor drawing.HAlign
	}{
		{0, 0, 0, [2]float64{-3, -8}, "xqr", 30, 2},
		{1, 0, 0, [2]float64{-3, -8}, "xqc", 15, 1},
		{2, 1, 0, [2]float64{-3, -8}, "xql", -15, 0},
		{6, 2, 0, [2]float64{1, -4}, "xqc", -15, 1},
		{8, 1, 0, [2]float64{5, 0}, "xqr", 15, 2},
	} {
		ts := lay(t, MText{Value: `a\Pb`, Height: 3, Width: 30, Attach: c.attach}, Style{})
		for i, e := range ts {
			if e.HAlign != c.align || e.Insert != e.Align || e.Insert.Dist(pt(c.x, c.ys[i])) > 1e-9 {
				t.Errorf("attachment %d, line %d: align %d at %v", c.attach, i, e.HAlign, e.Insert)
			}
		}
		e := lay(t, MText{Value: `\p` + c.para + `;a`, Height: 3, Width: 30, Attach: c.attach}, Style{})[0]
		if e.HAlign != c.paraFor || e.Insert.X != c.paraX {
			t.Errorf("attachment %d, %s: align %d at %v", c.attach, c.para, e.HAlign, e.Insert)
		}
	}
	// Tall lines take more room, unless the spacing is exact.
	tall := MText{Value: `a\P\H6;b`, Height: 3, Spacing: 2}
	if y := lay(t, tall, Style{})[1].Insert.Y; math.Abs(y+23) > 1e-9 {
		t.Error(y)
	}
	tall.Exact = true
	if y := lay(t, tall, Style{})[1].Insert.Y; math.Abs(y+13) > 1e-9 {
		t.Error(y)
	}
	// The style gives a height where the text has none.
	if e := lay(t, MText{Value: "a"}, Style{Height: 7})[0]; e.Height != 7 {
		t.Error(e.Height)
	}
}

func TestMTextWrap(t *testing.T) {
	words := "the quick brown fox jumps over the lazy dog"
	for _, c := range []struct {
		m    MText
		s    Style
		want string
	}{
		{MText{Value: words, Height: 1}, Style{}, words},
		{MText{Value: words, Height: 1, Width: 11}, Style{}, "the quick brown|fox jumps over|the lazy dog"},
		{MText{Value: words, Height: 1, Width: 11}, Style{Width: 0.5}, "the quick brown fox jumps over the|lazy dog"},
		{MText{Value: words, Height: 1, Width: 11}, Style{SHX: true}, "the quick|brown fox|jumps over the|lazy dog"},
		{MText{Value: words, Height: 1, Width: 11, Drawn: 1.3 + 3*5.0/3}, Style{}, "the quick|brown fox|jumps over the|lazy dog"},
		{MText{Value: words, Height: 1, Width: 11, Drawn: 500}, Style{}, "the quick brown|fox jumps over|the lazy dog"},
		{MText{Value: "unbreakable words", Height: 1, Width: 1}, Style{}, "unbreakable|words"},
		{MText{Value: `un\~breakable`, Height: 1, Width: 1}, Style{}, "un breakable"},
		{MText{Value: "漢字漢字漢", Height: 1, Width: 3}, Style{}, "漢字|漢字|漢"},
	} {
		if got := values(lay(t, c.m, c.s)); got != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.m, got, c.want)
		}
	}
}

func FuzzMText(f *testing.F) {
	for _, s := range []string{`a\P{\H1.5x;\S1/2;}\C1;b`, `\M+58CB8\pxqc;\f`, "^J^I^", `\S1^2`, "漢字 a\\~b", "\\S1^2\\\ta"} {
		f.Add(s, 5.0, 3.0, 5)
	}
	f.Fuzz(func(t *testing.T, s string, width, drawn float64, attach int) {
		m := MText{Value: s, Height: 1, Width: width, Drawn: drawn, Attach: attach}
		ts, ok := m.layout(Style{}, 100)
		if !ok && strings.Count(s, "") < 100 {
			t.Fatal("more lines than letters")
		}
		n := 0
		for _, e := range ts {
			if strings.TrimSpace(e.Value) == "" || (utf8.ValidString(s) && !utf8.ValidString(e.Value)) || strings.ContainsAny(e.Value, "\n\t") {
				t.Fatalf("%q", e.Value)
			}
			if !(e.Height > 0) || math.IsInf(e.Height, 0) || fmt.Sprint(e.Insert) == "" {
				t.Fatalf("%+v", e)
			}
			n += len(e.Value)
		}
		if utf8.ValidString(s) && n > 2*len(s)+2 {
			t.Fatalf("%d bytes from %d", n, len(s))
		}
	})
}

func FuzzTransform(f *testing.F) {
	f.Add(1.0, 0.0, 0.0, -2.0, 3.0, 4.0, 1.0, 30.0, uint8(3))
	f.Fuzz(func(t *testing.T, a, b, c, d, e, g, x, y float64, k uint8) {
		m := Matrix{a, b, c, d, e, g}
		if !m.Valid() || !finite(x, y) {
			return
		}
		vs := []drawing.Vertex{{P: pt(x, y), Bulge: y}, {P: pt(y, x), Bulge: -x}}
		in := []drawing.Entity{
			&drawing.Line{P1: pt(x, y)}, &drawing.Circle{Center: pt(x, y), Radius: math.Abs(x)},
			&drawing.Arc{Radius: math.Abs(y), StartAngle: x, EndAngle: y}, &drawing.Ellipse{MajorAxis: pt(x, y), Ratio: 0.3, StartParam: x, EndParam: y},
			&drawing.Polyline{Vertices: vs, Closed: k&8 != 0}, &drawing.Hatch{Loops: [][]drawing.Vertex{vs}},
			&drawing.Text{Insert: pt(x, y), Height: math.Abs(x), Rotation: y, Oblique: x, WidthScale: y, HAlign: drawing.HAlign(k >> 4)},
		}[k%7]
		out := Transform(in, m)
		if out == nil {
			return
		}
		switch o := out.(type) {
		case *drawing.Polyline:
			if len(o.Vertices) > cost(in, m) || !finiteVertices(o.Vertices) {
				t.Fatalf("%+v", o)
			}
		case *drawing.Text:
			if o.Height < 0 || !finite(o.Height, o.Rotation, o.WidthScale, o.Oblique) {
				t.Fatalf("%+v", o)
			}
		}
	})
}
