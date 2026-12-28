package outlinetext

import (
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// percent returns a % sign as other fonts than the bundled one draw it, with
// smaller rings and a steeper slash: two rings of two loops each and a slash,
// none of them touching. Its left side is at x, on the baseline y.
func percent(x, y, em float64, tag int) []Poly {
	box := func(x0, y0, x1, y1 float64) []drawing.Point {
		var r []drawing.Point
		for i := range 24 {
			s, c := math.Sincos(float64(i) * math.Pi / 12)
			r = append(r, drawing.Point{X: x + em*((x0+x1)/2+c*(x1-x0)/2), Y: y + em*((y0+y1)/2+s*(y1-y0)/2)})
		}
		return r
	}
	ring := func(x0, y0 float64) [][]drawing.Point {
		hole := box(x0+0.07, y0+0.07, x0+0.23, y0+0.29)
		slices.Reverse(hole)
		return [][]drawing.Point{box(x0, y0, x0+0.30, y0+0.36), hole}
	}
	at := func(px, py float64) drawing.Point { return drawing.Point{X: x + em*px, Y: y + em*py} }
	slash := []drawing.Point{at(0.15, 0), at(0.23, 0), at(0.60, 0.72), at(0.52, 0.72)}
	var out []Poly
	for i, rings := range [][][]drawing.Point{ring(0, 0.36), {slash}, ring(0.45, 0)} {
		out = append(out, Poly{Rings: rings, Key: "k", Tag: tag + i})
	}
	return out
}

// A % whose pieces do not match the font's stays with its number.
func TestPercentOfAnotherFont(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	for _, s := range []string{"3.107", "69 "} {
		polys := outline(t, s, em, 0, drawing.Point{X: 100, Y: 50})
		x := 100.0
		for _, r := range s {
			x += em * rz.faces[0].adv(string(r))
		}
		polys = append(polys, percent(x+0.3, 50, em, len(polys))...)
		runs, err := rz.Recognize(polys)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].Text() != s+"%" {
			var got []string
			for _, r := range runs {
				got = append(got, r.Text())
			}
			t.Errorf("%q: got %q", s+"%", got)
		}
	}
}

// A word with a sign against it that does not read is left as drawn: without
// the sign it says something else.
func TestLostSign(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	end := func(s string) (x float64) {
		x = 100
		for _, r := range s {
			x += em * rz.faces[0].adv(string(r))
		}
		return x
	}
	texts := func(polys []Poly) (out []string) {
		runs, err := rz.Recognize(polys)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			out = append(out, r.Text())
		}
		return out
	}
	// an asterisk of six arms, unlike the font's
	var star []drawing.Point
	for i := range 12 {
		s, c := math.Sincos(float64(i) * math.Pi / 6)
		r := 0.19
		if i%2 == 1 {
			r = 0.04
		}
		star = append(star, drawing.Point{X: end("KILN 250") + em*(0.22+r*c), Y: 50 + em*(0.52+r*s)})
	}
	polys := outline(t, "KILN 250", em, 0, drawing.Point{X: 100, Y: 50})
	polys = append(polys, Poly{Rings: [][]drawing.Point{star}, Key: "k", Tag: len(polys)})
	if got := texts(polys); !slices.Equal(got, []string{"KILN"}) {
		t.Errorf("with an asterisk: got %q", got)
	}
	// a minus sign, longer than a hyphen, inside brackets
	polys = outline(t, "KILN (7", em, 0, drawing.Point{X: 100, Y: 50})
	x := end("KILN (7") + 0.3
	polys = append(polys, Poly{Rings: [][]drawing.Point{{
		{X: x, Y: 50 + 0.3*em}, {X: x + 0.55*em, Y: 50 + 0.3*em}, {X: x + 0.55*em, Y: 50 + 0.37*em}, {X: x, Y: 50 + 0.37*em},
	}}, Key: "k", Tag: len(polys)})
	close := outline(t, ")", em, 0, drawing.Point{X: x + 0.6*em, Y: 50})
	close[0].Tag = len(polys)
	polys = append(polys, close...)
	if got := texts(polys); !slices.Equal(got, []string{"KILN"}) {
		t.Errorf("with a minus sign: got %q", got)
	}
}

// An underscore shares no height with the letters beside it and is still a
// letter of their word, lying or standing.
func TestUnderscoreInWord(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []float64{0, math.Pi / 2} {
		for _, s := range []string{"KILN_HOIST", "DI_PUMP", "kiln_hoist_dxf", "PE_02"} {
			runs, err := rz.Recognize(outline(t, s, 5, a, drawing.Point{X: 100, Y: 50}))
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || runs[0].Text() != s {
				var got []string
				for _, r := range runs {
					got = append(got, r.Text())
				}
				t.Errorf("%q at %v: got %q", s, a, got)
			}
		}
	}
}

// A rule under a label, whole or dashed, is no underscore of its letters.
func TestRuleIsNoUnderscore(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	bar := func(x0, x1 float64, tag int) Poly {
		return Poly{Rings: [][]drawing.Point{{{X: x0, Y: 49.0}, {X: x1, Y: 49.0}, {X: x1, Y: 49.4}, {X: x0, Y: 49.4}}}, Key: "k", Tag: tag}
	}
	for _, s := range []string{"M", "7", "PUMP", "FAN"} {
		for name, step := range map[string]float64{"a rule": 0, "a dashed line": 3.4} {
			polys := outline(t, s, em, 0, drawing.Point{X: 100, Y: 50})
			if step == 0 {
				polys = append(polys, bar(100, 100+0.6*em*float64(len(s)), len(polys)))
			} else {
				for x := 94.0; x < 116; x += step {
					polys = append(polys, bar(x, x+2.4, len(polys)))
				}
			}
			runs, err := rz.Recognize(polys)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range runs {
				got = append(got, r.Text())
			}
			if len(s) > 1 && !slices.Equal(got, []string{s}) || len(s) == 1 && slices.ContainsFunc(got, func(g string) bool { return g != s }) {
				t.Errorf("%q over %s: got %q", s, name, got)
			}
		}
	}
}
