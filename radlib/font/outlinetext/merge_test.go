package outlinetext

import (
	"bytes"
	"context"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// A line of a letter or two that the voted face reads poorly is read with
// the other faces too: the one that fits a single shape best at its own
// size can be the wrong one for the line.
func TestShortLinesEveryFace(t *testing.T) {
	rz := newPlot(t)
	wantText(t, rz, "a number and its sign", "100 %", stretched(rz.faces[0], "100 %", 1.12, 1))
	wantText(t, rz, "a decimal", "1.5", stretched(rz.faces[1], "1.5", 0.85, 1.045))
}

// Another face is taken only if it reads all of a short line: of a word with
// an odd letter in it, a face that reads just a part must not give that part.
// TestPartWordsStay covers that side.

// A number set a little wide fits the bold face, and one in bold set narrow
// the regular one; its decimal point stays with it all the same. A round dot
// of another size than the font's is no point: it may be a junction.
func TestPointOfOtherWeight(t *testing.T) {
	rz, reg, bold := bundled(t)
	for _, c := range []struct {
		f *face
		k float64
		s string
	}{{reg, 1.08, "24.5"}, {reg, 1.15, "1.5A"}, {reg, 1.12, "1.2KΩ 20W"}, {reg, 1.12, "3.15"}, {bold, 0.8, "3.15"}} {
		polys := layout(c.f.scaledX(c.k), c.s, 5, 0, drawing.Point{X: 10, Y: 10}, "k")
		if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{c.s}) {
			t.Errorf("%s (bold %v) %v wide: read %q", c.s, c.f.bold, c.k, got)
		}
	}
	dot := bold.byRune["."]
	square := &framed{rings: dot.rings, x0: dot.minX, y0: dot.minY, x1: dot.maxX, y1: dot.maxY}
	var ring []drawing.Point
	for i := range 24 {
		s, c := math.Sincos(2 * math.Pi * float64(i) / 24)
		ring = append(ring, drawing.Point{X: 0.07 + 0.07*c, Y: 0.07 + 0.07*s})
	}
	round := &framed{rings: [][]drawing.Point{ring}, x1: 0.14, y1: 0.14}
	if want := reg.byRune["."]; !markFits(square, want, 1) || markFits(round, want, 1) {
		t.Errorf("square dot fits: %v, want true; round dot fits: %v, want false", markFits(square, want, 1), markFits(round, want, 1))
	}
}

// CAD programs set lettering narrow or wide with a width factor. A page of
// it reads, short labels too: by themselves they do not tell their width,
// and next to lines that do they looked like another typeface, which left
// the whole page as drawn.
func TestPageSetNarrowOrWide(t *testing.T) {
	rz, reg, _ := bundled(t)
	long := []string{"EMERGENCY STOP", "TERMINAL BLOCK", "SHEET 3 OF 12", "BOARD 40", "PUMP CONTROL"}
	short := []string{"PE", "24V", "K12", "TB6", "RUN", "AUX", "GND", "A7", "T1", "KM2", "FU3", "HL1", "SB4", "QF5"}
	for _, k := range []float64{0.85, 1.1} {
		var polys []Poly
		var want []string
		for i, s := range append(slices.Clone(long), short...) {
			line := layout(reg.scaledX(k), s, 5, 0, drawing.Point{X: 100, Y: 20 * float64(i)}, "k")
			// What reads alone reads on the page.
			if got := lineTexts(t, rz, line); slices.Equal(got, []string{s}) {
				want = append(want, s)
			}
			polys = append(polys, line...)
		}
		if len(want) < 15 {
			t.Fatalf("%v wide: only %q read alone", k, want)
		}
		got := lineTexts(t, rz, polys)
		for _, s := range want {
			if !slices.Contains(got, s) {
				t.Errorf("%v wide: %q did not read on the page, got %q", k, s, got)
			}
		}
	}
}

// Tag is the caller's: the polygons of a line may share one, or all leave it
// 0, and every line still reads. A run's Tags are those of its polygons.
func TestTagsNeedNotDiffer(t *testing.T) {
	rz := newPlot(t)
	words := []string{"PUMP 1", "VALVE 27"}
	for _, step := range []int{0, 7} {
		var polys []Poly
		for i, s := range words {
			p := layout(rz.faces[0], s, 10, 0, drawing.Point{X: 100, Y: 100 * float64(i)}, "k")
			for k := range p {
				p[k].Tag = step * i
			}
			polys = append(polys, p...)
		}
		runs, err := rz.Recognize(polys)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range runs {
			got = append(got, r.Text())
			for _, tag := range r.Tags {
				if want := step * slices.Index(words, r.Text()); tag != want {
					t.Errorf("step %d: %q has tag %d, want %d", step, r.Text(), tag, want)
				}
			}
		}
		slices.Sort(got)
		if strings.Join(got, "|") != "PUMP 1|VALVE 27" {
			t.Errorf("step %d: read %q", step, got)
		}
	}
}

// A character on its own that looks the same upside down, cut into pieces,
// reads upright: the pieces make one side fit a little better than the other.
func TestLoneLetterUpright(t *testing.T) {
	rz := newPlot(t)
	for _, c := range []struct {
		em       float64
		seed     int64
		vertical bool
	}{{8.7, 4, false}, {13, 8, false}, {24.7, 1, false}, {8.7, 1, true}} {
		cut := cutter{grid: 0.06, vertical: c.vertical, rnd: rand.New(rand.NewSource(c.seed))}
		polys := cut.plot(rz.faces[0], "N", c.em, 0, drawing.Point{X: 100, Y: 50})
		for i := range polys {
			polys[i].Tag = i
		}
		got, runs := readAll(t, rz, polys)
		if got != "N" || runs[0].Angle != 0 {
			t.Errorf("em %v, seed %d: read %q at %.0f°", c.em, c.seed, got, runs[0].Angle*180/math.Pi)
		}
	}
}

type panicWriter struct{}

func (panicWriter) Write([]byte) (int, error) { panic("debug writer") }

// A panic while lines are read, here from the caller's own Debug writer,
// reaches the caller, who can recover it, and does not end the program from
// a goroutine of the recogniser.
func TestPanicReachesCaller(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, Debug: panicWriter{}})
	if err != nil {
		t.Fatal(err)
	}
	polys := layout(rz.faces[0], "PE", 10, 0, drawing.Point{}, "k")
	for range 2 { // the second time: no lock is left held
		func() {
			defer func() {
				if v := recover(); v != "debug writer" {
					t.Errorf("recovered %v", v)
				}
			}()
			rz.RecognizeContext(context.Background(), polys)
			t.Error("returned")
		}()
	}
}

// I and l are a bar each, a hair apart in width: the letters beside them say
// which it is.
func TestBarsSettledByNeighbours(t *testing.T) {
	rz, reg, _ := bundled(t)
	for drawn, want := range map[string]string{
		"PlLOT": "PILOT", "FIuid": "Fluid", "ReIease": "Release", "lTEM": "ITEM",
	} {
		polys := layout(reg, drawn, 5, 0, drawing.Point{X: 10, Y: 10}, "k")
		if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: read %q, want %q", drawn, got, want)
		}
	}
}

// Fonts that share Arial's widths differ in the leg of the R by as much as
// another typeface would, so the R does not count when a line is judged.
func TestLineJudgedWithoutR(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 5
	for _, s := range []string{"PARR", "ARRO"} {
		for _, k := range []float64{0.88, 1.14} {
			var polys []Poly
			x := 10.0
			for _, c := range s {
				f, w := reg, 1.0
				if c == 'R' {
					f, w = reg.scaledX(k), k
				}
				polys = append(polys, layout(f, string(c), em, 0, drawing.Point{X: x, Y: 10}, "k")...)
				x += reg.byRune[string(c)].adv * em * w
			}
			if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{s}) {
				t.Errorf("%s with an R %v wide: read %q", s, k, got)
			}
		}
	}
}

// Of two touching letters the second may be an f or a t; its foot says
// which, since the bundled t is shorter than Arial's and an f fits that too.
func TestTouchingPairFoot(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 5
	a, b := reg.byRune["o"], reg.byRune["f"]
	polys := layout(reg, "o", em, 0, drawing.Point{X: 10, Y: 10}, "k")
	polys = append(polys, layout(reg, "f", em, 0, drawing.Point{X: 10 + (a.maxX-b.minX-0.05)*em, Y: 10}, "k")...)
	polys[1].Tag = 1
	r := &rec{polys: polys, opt: rz.opt, faces: rz.faces}
	r.makeBlobs()
	if len(r.blobs) != 1 {
		t.Fatalf("%d shapes, want the letters to touch", len(r.blobs))
	}
	ps, _ := r.splitPair(newScorer(r.frame([]int{0}, 0), em, 10), reg, false, nil)
	if len(ps) != 2 || ps[0].t.r+ps[1].t.r != "of" {
		var got string
		for _, p := range ps {
			got += p.t.r
		}
		t.Errorf("read %q, want \"of\"", got)
	}
}

// The hook of a ç crosses the c in some fonts, as an outline of its own, so
// it may have the c's no counter or one.
func TestCedillaCounters(t *testing.T) {
	for n, want := range []bool{true, true, false} {
		if got := holesOK(n, &template{r: "ç"}); got != want {
			t.Errorf("ç with %d counters: %v", n, got)
		}
	}
}

// A word with a sign against it that was not read, as an asterisk or a
// footnote mark, stays as drawn: without the sign it says something else. A
// plain bar or block beside it may be of the drawing.
func TestUnreadSignKeepsWord(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 10
	word := layout(reg, "24V", em, 0, drawing.Point{X: 100, Y: 50}, "k")
	left, right := bbox(word[0].Rings[0])[0], bbox(word[2].Rings[0])[2]
	for name, x := range map[string]float64{"before": left - 0.25*em, "after": right + 0.25*em} {
		// A notched square with three holes, which no character has.
		at := func(dx, dy float64) drawing.Point { return drawing.Point{X: x + dx*em, Y: 50 + (0.5+dy)*em} }
		sign := [][]drawing.Point{{at(-0.18, -0.18), at(0.18, -0.18), at(0.18, 0.18), at(0.04, 0.18), at(0, 0.06), at(-0.04, 0.18), at(-0.18, 0.18)},
			{at(-0.13, -0.13), at(-0.05, -0.13), at(-0.05, -0.05), at(-0.13, -0.05)},
			{at(0.05, -0.13), at(0.13, -0.13), at(0.13, -0.05), at(0.05, -0.05)},
			{at(-0.13, 0.03), at(-0.07, 0.03), at(-0.07, 0.1), at(-0.13, 0.1)}}
		block := []drawing.Point{{X: x - 0.18*em, Y: 50 + 0.3*em}, {X: x + 0.18*em, Y: 50 + 0.3*em},
			{X: x + 0.18*em, Y: 50 + 0.66*em}, {X: x - 0.18*em, Y: 50 + 0.66*em}}
		for _, c := range []struct {
			what string
			ring [][]drawing.Point
			want []string
		}{{"a sign", sign, nil}, {"a block", [][]drawing.Point{block}, []string{"24V"}}} {
			polys := append(slices.Clone(word), Poly{Key: "k", Rings: c.ring})
			if got := lineTexts(t, rz, polys); !slices.Equal(got, c.want) {
				t.Errorf("%s %s the word: read %q, want %q", c.what, name, got, c.want)
			}
		}
	}
}

// A great many polygons too large for text, one over the other, are not
// compared with each other.
func TestManyHugePolygons(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 1})
	if err != nil {
		t.Fatal(err)
	}
	var polys []Poly
	for i := range 8000 {
		d := 0.01 * float64(i)
		polys = append(polys, Poly{Rings: [][]drawing.Point{rect(d, d, 1000-d, 1000-d)}, Key: "k", Tag: i})
	}
	d := testutil.Cost(func() {
		if _, err := rz.Recognize(polys); err != nil {
			t.Error(err)
		}
	})
	if d > testutil.Scale(2*time.Second) {
		t.Errorf("took %v", d)
	}
}

// The exported names that show what the recogniser knows.
func TestFontNames(t *testing.T) {
	rz, reg, bold := bundled(t)
	for _, c := range []string{"A", "W", "i", " "} {
		want := reg.spaceAdv
		if c != " " {
			want = reg.byRune[c].adv
		}
		if got := rz.Advance(c); got != want || got <= 0 {
			t.Errorf("Advance(%q) = %v, want %v", c, got, want)
		}
	}
	// Liberation Sans has Arial's widths.
	if w, ok := ArialAdvance('A'); !ok || math.Abs(w-0.667) > 0.001 {
		t.Errorf("ArialAdvance('A') = %v, %v", w, ok)
	}
	if w, ok := ArialAdvance('Ž'); !ok || w <= 0 {
		t.Errorf("ArialAdvance('Ž') = %v, %v: a letter the recogniser does not read", w, ok)
	}
	if _, ok := ArialAdvance('\U0010FFFD'); ok {
		t.Error("ArialAdvance has a character the font has not")
	}
	r, b := Bundled()
	if !bytes.Equal(r, regularTTF) || !bytes.Equal(b, boldTTF) {
		t.Error("Bundled does not give the bundled fonts")
	}
	r[0]++
	if again, _ := Bundled(); again[0] == r[0] {
		t.Error("changing what Bundled gave changes the font")
	}
	for _, c := range []struct {
		f    *face
		bold bool
	}{{reg, false}, {bold, true}} {
		out := rz.Outlines("H", c.bold)
		if len(out) == 0 || out[0].Adv != c.f.byRune["H"].adv || out[0].CapH != c.f.capH || len(out[0].Rings) == 0 {
			t.Errorf("Outlines(H, %v) = %d shapes", c.bold, len(out))
			continue
		}
		out[0].Rings[0][0].X += 100
		if rz.Outlines("H", c.bold)[0].Rings[0][0].X == out[0].Rings[0][0].X {
			t.Error("changing an outline changes the recogniser")
		}
	}
	if out := rz.Outlines("€", false); out != nil {
		t.Errorf("a character that is not read has %d outlines", len(out))
	}
	runs, err := rz.Recognize(layout(reg.scaledX(1.1), "EMERGENCY", 5, 0, drawing.Point{}, "k"))
	if err != nil || len(runs) != 1 || math.Abs(runs[0].Width-1.1) > 0.02 {
		t.Errorf("runs %v, %v: want one, 1.1 wide", runs, err)
	}
}

// The bundled fonts hold every character that is read; the DejaVu files are
// cut down to them (fonts/SOURCES.md).
func TestBundledFontsHaveCharset(t *testing.T) {
	for name, data := range map[string][]byte{
		"Liberation": regularTTF, "Liberation Bold": boldTTF, "DejaVu": dejaVuTTF, "DejaVu Bold": dejaVuBoldTTF,
	} {
		f, err := loadFace(name, data, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range charset {
			if f.byRune[string(r)] == nil {
				t.Errorf("%s has no %q", name, r)
			}
		}
	}
}
