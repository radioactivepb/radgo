package outlinetext

import (
	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"math"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// otherFace makes another sans serif out of the bundled one: capitals with
// arms and bowls narrower, round ones and most small letters wider, each
// with room of its own.
func otherFace(f *face) *face {
	g := *f
	g.glyphs = nil
	for _, t := range f.glyphs {
		k := 1.0
		switch {
		case strings.Contains("EFPCSLKBaszc5", t.r):
			k = 0.84
		case strings.Contains("rtfkxTNUD36", t.r):
			k = 1.2
		}
		u := *(&face{glyphs: []*template{t}}).scaledX(k).glyphs[0]
		u.adv += 0.03
		g.glyphs = append(g.glyphs, &u)
	}
	g.index()
	return &g
}

func bundled(t *testing.T) (rz *Recognizer, regular, bold *face) {
	t.Helper()
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1, TouchEps: 0.03})
	if err != nil {
		t.Fatal(err)
	}
	return rz, rz.faces[0], rz.faces[1]
}

// lineTexts reads polys and returns the texts, sorted.
func lineTexts(t *testing.T, rz *Recognizer, polys []Poly) []string {
	t.Helper()
	for i := range polys {
		polys[i].Tag = i
	}
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range runs {
		out = append(out, r.Text())
	}
	slices.Sort(out)
	return out
}

// corpusPage draws the corpus in one size, a line below the other.
func corpusPage(f *face, em, y float64) (polys []Poly) {
	for i, s := range crossCorpus {
		polys = append(polys, layout(f, s, em, 0, drawing.Point{X: 100, Y: y + 4*em*float64(i)}, "k")...)
	}
	return polys
}

// A page in another typeface stays as drawn: read with the template font
// it gives text that is partly wrong.
func TestOtherTypeface(t *testing.T) {
	rz, reg, bold := bundled(t)
	for _, f := range []*face{otherFace(reg), otherFace(bold), otherFace(reg).scaledX(1.1)} {
		if got := lineTexts(t, rz, corpusPage(f, 5, 50)); len(got) > 0 {
			t.Errorf("%s: read %d texts, such as %q", f.name, len(got), got[0])
		}
	}
}

// Labels in the template font read beside a title block in another
// typeface, and a short label however little there is of it.
func TestTwoTypefaces(t *testing.T) {
	rz, reg, _ := bundled(t)
	labels := []string{"MOTOR STARTER M1", "PUMP CONTROL PANEL", "SEE SHEET 4 OF 7", "GROUND BUS"}
	polys := corpusPage(otherFace(reg), 7, 50)
	for i, s := range labels {
		polys = append(polys, layout(reg, s, 4, 0, drawing.Point{X: 600, Y: 50 + 20*float64(i)}, "k")...)
	}
	want := slices.Sorted(slices.Values(labels))
	if got := lineTexts(t, rz, polys); !slices.Equal(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
	if got := lineTexts(t, rz, layout(reg, "TB6", 4, 0, drawing.Point{X: 10, Y: 10}, "k")); !slices.Equal(got, []string{"TB6"}) {
		t.Errorf("one label: read %q", got)
	}
}

// The template font still reads when it is bold, set narrow, or rounded to
// a plotter's grid as coarse as half a stroke.
func TestOwnTypeface(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("slow, and nothing in it is concurrent that other tests do not cover")
	}
	rz, reg, bold := bundled(t)
	for _, f := range []*face{reg, bold, reg.scaledX(0.85), bold.scaledX(0.85)} {
		for _, grid := range []float64{0.02, 0.05} {
			const em = 5
			polys := corpusPage(f, em, 50)
			if q := grid * em; q > 0 {
				for _, p := range polys {
					for _, r := range p.Rings {
						for i := range r {
							r[i] = drawing.Point{X: math.Round(r[i].X/q) * q, Y: math.Round(r[i].Y/q) * q}
						}
					}
				}
			}
			for i := range polys {
				polys[i].Tag = i
			}
			runs, err := rz.Recognize(polys)
			if err != nil {
				t.Fatal(err)
			}
			var all []*Run
			for i := range runs {
				all = append(all, &runs[i])
			}
			n, off := misfit(all)
			t.Logf("%s on a grid of %v em: %d letters, misfit %.2f", f.name, grid, n, off)
			// Narrow and coarse, a line or two read wrong and are left out.
			if n < 85 {
				t.Errorf("%s on a grid of %v em: only %d letters read", f.name, grid, n)
			}
		}
	}
}

// Arial's t is taller than the bundled one, and the bundled f fits it as
// well as the t does. The foot decides.
func TestTallT(t *testing.T) {
	_, reg, bold := bundled(t)
	for _, f := range []*face{reg, bold} {
		for want, other := range map[string]string{"t": "f", "f": "t"} {
			const em = 3
			g := f.byRune[want]
			c := &framed{x0: g.minX * em, y0: g.minY * em, x1: g.maxX * em, y1: g.maxY * em}
			for _, rg := range g.rings {
				q := make([]drawing.Point, len(rg))
				for i, p := range rg {
					q[i] = p.Scale(em)
				}
				c.rings = append(c.rings, q)
			}
			alt := map[string]match{want: {t: g, score: 0.847}, other: {t: f.byRune[other], score: 0.848}}
			if got := preferCommon(alt[other], alt, c, em, 0).t.r; got != want {
				t.Errorf("%s: a %s that fits the %s a little better reads %q", f.name, want, other, got)
			}
		}
	}
}

// A word with a letter that is not in the charset stays as drawn, all of
// it, and the words beside it read.
func TestLetterOutOfCharset(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 5
	// "a^" is an a with a bar over it, and "c`" a c with a tail.
	draw := func(s string) (polys []Poly) {
		x := 10.0
		for _, c := range s {
			r := string(c)
			g := reg.byRune[r]
			switch {
			case r == "^" || r == "`":
				last := &polys[len(polys)-1]
				b := bbox(last.Rings[0])
				mid := (b[0] + b[2]) / 2
				bar := func(x0, y0, x1, y1 float64) []drawing.Point {
					return []drawing.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
				}
				if r == "^" {
					polys = append(polys, Poly{Key: "k", Rings: [][]drawing.Point{bar(mid-0.12*em, b[3]+0.06*em, mid+0.12*em, b[3]+0.14*em)}})
				} else {
					polys = append(polys, Poly{Key: "k", Rings: [][]drawing.Point{bar(mid-0.05*em, b[1]-0.2*em, mid+0.05*em, b[1]+0.05*em)}})
				}
			case g == nil:
				x += reg.spaceAdv * em
			default:
				polys = append(polys, layout(reg, r, em, 0, drawing.Point{X: x, Y: 10}, "k")...)
				x += g.adv * em
			}
		}
		return polys
	}
	for s, want := range map[string][]string{
		"na^o deve ser lido":     {"deve ser lido"},
		"numa fabricac`a^o nova": {"nova", "numa"},
		"RELAC`A^O DE BORNES":    {"DE BORNES"},
		"minimum limit judged":   {"minimum limit judged"},
	} {
		if got := lineTexts(t, rz, draw(s)); !slices.Equal(got, want) {
			t.Errorf("%q: read %q, want %q", s, got, want)
		}
	}
}

// The dot of an i or j that is a shape of its own belongs to its stem, also
// where no tall letter is near.
func TestDotApart(t *testing.T) {
	rz, reg, _ := bundled(t)
	for _, s := range []string{"revision", "issue a project", "Drawing size", "mini major"} {
		var polys []Poly
		for _, p := range layout(reg, s, 3, 0, drawing.Point{X: 10, Y: 10}, "k") {
			if len(p.Rings) == 2 && holeCount(p.Rings) == 0 {
				polys = append(polys, Poly{Key: "k", Rings: p.Rings[1:]})
				p.Rings = p.Rings[:1]
			}
			polys = append(polys, p)
		}
		if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{s}) {
			t.Errorf("read %q, want %q", got, s)
		}
	}
}

// Symbols that read as single letters do not speak for the typeface of the
// labels among them.
func TestLabelsAmongSymbols(t *testing.T) {
	rz, reg, _ := bundled(t)
	polys := junkPolys(1, 400)
	want := []string{"MOTOR STARTER M1", "PUMP CONTROL PANEL"}
	for i, s := range want {
		polys = append(polys, layout(reg, s, 5, 0, drawing.Point{X: 100, Y: 1000 + 20*float64(i)}, "k")...)
	}
	got := lineTexts(t, rz, polys)
	for _, s := range want {
		if !slices.Contains(got, s) {
			t.Errorf("%q did not read", s)
		}
	}
}

// A junction dot or an arrow that comes close to a label is no accent, and
// the dot over an I is not the I's.
func TestMarksOfTheDrawing(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 5
	disc := func(x, y, r float64) (out []drawing.Point) {
		for i := range 24 {
			a := float64(i) * math.Pi / 12
			out = append(out, drawing.Point{X: x + r*math.Cos(a), Y: y + r*math.Sin(a)})
		}
		return out
	}
	arrow := func(x, y, r float64) []drawing.Point {
		return []drawing.Point{{X: x, Y: y - r}, {X: x + 0.7*r, Y: y + r}, {X: x - 0.7*r, Y: y + r}}
	}
	for _, s := range []string{"DI1", "K12", "24V", "TB2", "FIN"} {
		letters := layout(reg, s, em, 0, drawing.Point{X: 10, Y: 10}, "k")
		for i, p := range letters {
			b := bbox(p.Rings[0])
			x := (b[0] + b[2]) / 2
			for name, mark := range map[string][]drawing.Point{
				"dot":   disc(x, b[3]+0.14*em, 0.07*em),
				"arrow": arrow(x, b[3]+0.13*em, 0.09*em),
			} {
				polys := append(slices.Clone(letters), Poly{Key: "k", Rings: [][]drawing.Point{mark}})
				if got := lineTexts(t, rz, polys); !slices.Contains(got, s) {
					t.Errorf("%q with a %s over letter %d: read %q", s, name, i+1, got)
				}
			}
		}
		b := bbox(letters[0].Rings[0])
		polys := append(slices.Clone(letters), Poly{Key: "k", Rings: [][]drawing.Point{
			{{X: b[0] - 0.7*em, Y: b[1] - 0.2*em}, {X: b[0] - 0.1*em, Y: b[1] + 0.2*em}, {X: b[0] - 0.7*em, Y: b[1] + 0.6*em}}}})
		if got := lineTexts(t, rz, polys); !slices.Contains(got, s) {
			t.Errorf("%q beside an arrow: read %q", s, got)
		}
	}
}

// In narrow lettering an accent is as wide as it is high and still no dot,
// and the letter under it may read as a digit.
func TestNarrowAccent(t *testing.T) {
	rz, reg, _ := bundled(t)
	f, em := reg.scaledX(0.82), 5.0
	for _, s := range []string{"TENSION", "SRODEK", "BLOK"} {
		polys := layout(f, s, em, 0, drawing.Point{X: 10, Y: 10}, "k")
		i := strings.IndexAny(s, "SO")
		if s == "TENSION" {
			i = 5
		}
		b := bbox(polys[i].Rings[0])
		x, y := (b[0]+b[2])/2, b[3]
		polys = append(polys, Poly{Key: "k", Rings: [][]drawing.Point{{
			{X: x - 0.06*em, Y: y + 0.04*em}, {X: x, Y: y + 0.04*em}, {X: x + 0.08*em, Y: y + 0.16*em}, {X: x - 0.02*em, Y: y + 0.16*em}}}})
		// The word may be read with its accent, and not without.
		want := []string{s[:i] + "Ó" + s[i+1:]}
		if got := lineTexts(t, rz, polys); len(got) > 0 && !slices.Equal(got, want) {
			t.Errorf("%s with an accent: read %q", s, got)
		}
	}
}
