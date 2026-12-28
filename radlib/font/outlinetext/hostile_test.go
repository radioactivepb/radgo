package outlinetext

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// roof is a thin angle with its point up, w wide and h high. A great many of
// them fit over each other without touching.
func roof(x, y, w, h, thick float64) []drawing.Point {
	return []drawing.Point{{X: x, Y: y}, {X: x + w/2, Y: y + h - thick}, {X: x + w, Y: y},
		{X: x + w, Y: y + thick}, {X: x + w/2, Y: y + h}, {X: x, Y: y + thick}}
}

func within(t *testing.T, limit time.Duration, f func()) {
	t.Helper()
	if d := testutil.Cost(f); d > testutil.Scale(limit) {
		t.Errorf("took %v", d)
	}
}

// Many small shapes that each may be the accent of many others: 400 of them
// took a minute, and no deadline was looked at.
func TestManyMarksOverManyLetters(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40})
	if err != nil {
		t.Fatal(err)
	}
	const n = 200
	var polys []Poly
	for i := range n {
		up := 0.02 * float64(i) / n
		polys = append(polys, Poly{Key: "k", Rings: [][]drawing.Point{roof(0, up, 1, 1, 0.01/n)}},
			Poly{Key: "k", Rings: [][]drawing.Point{roof(0.25, 1.12+up, 0.45, 0.2, 0.01/n)}})
	}
	within(t, 5*time.Second, func() {
		if got := lineTexts(t, rz, polys); len(got) > 0 {
			t.Errorf("read %q", got)
		}
	})
}

// Many bars beside many letters that have many rules under them, at another
// height: every pair of a bar and a letter was held against every pair of a
// rule and a letter.
func TestManyBarsManyRules(t *testing.T) {
	rz, _, _ := bundled(t)
	const n = 350
	r := &rec{opt: rz.opt, faces: rz.faces}
	add := func(x, y, w, h float64) {
		r.blobs = append(r.blobs, blob{polys: []int{len(r.blobs)}, bb: [4]float64{x, y, x + w, y + h}, key: "k"})
	}
	for i := range n {
		d := float64(i) / n
		add(0, 0.02*d, 1, 1)
		add(1.1, -0.2+0.01*d, 0.8, 0.02)
		add(0, -0.4+0.01*d, 1, 0.02)
	}
	all := make([]int, len(r.blobs))
	for i := range all {
		all[i] = i
	}
	var lines [][]int
	within(t, 2*time.Second, func() { lines = r.lines(all, 0) })
	// The letters and the bars beside them are one line.
	most := 0
	for _, l := range lines {
		most = max(most, len(l))
	}
	if most != 2*n {
		t.Errorf("the longest line has %d shapes, want %d", most, 2*n)
	}
}

// A long row of bars costs no more a bar than a short one.
func TestManyBarsInARow(t *testing.T) {
	g := []Glyph{{Rune: "a"}}
	for range 100000 {
		g = append(g, Glyph{Rune: "I"})
	}
	within(t, time.Second, func() { settleBars(g) })
	for _, q := range g[1:] {
		if q.Rune != "l" {
			t.Fatalf("a bar after a small letter is %q", q.Rune)
		}
	}
}

// wordWithMarks is a rec with a word of n letters and as many small shapes
// that did not read, high over them.
func wordWithMarks(n int) (r *rec, run *Run, left []int, at map[int]int) {
	r = &rec{}
	run, at = &Run{Size: 1, Key: "k"}, map[int]int{}
	add := func(x, y, w, h float64) int {
		i := len(r.polys)
		ring := []drawing.Point{{X: x, Y: y}, {X: x + w/2, Y: y - h/9}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}}
		r.polys = append(r.polys, Poly{Rings: [][]drawing.Point{ring}, Key: "k"})
		r.blobs = append(r.blobs, blob{polys: []int{i}, ink: [][]int{{i}}, bb: bbox(ring), key: "k"})
		at[i] = i
		return i
	}
	for i := range n {
		x := float64(i)
		p := add(x, 0, 0.5, 0.7)
		run.Glyphs = append(run.Glyphs, Glyph{Rune: "o", Origin: drawing.Point{X: x}, End: drawing.Point{X: x + 0.6}, tags: []int{p}})
		run.Tags = append(run.Tags, p)
		left = append(left, add(x+0.1, 1.2, 0.3, 0.2))
	}
	return r, run, left, at
}

// A long word under a great many small shapes: each letter looks only at
// those over it.
func TestManyMarksOverAWord(t *testing.T) {
	r, run, left, at := wordWithMarks(60000)
	within(t, 2*time.Second, func() {
		if out := r.wholeWords(run, left, at, map[int]bool{}, 1); len(out) != 1 || len(out[0].Glyphs) != len(run.Glyphs) {
			t.Error("the word was cut")
		}
	})
}

// A context that is done stops the work on one run and on one line.
func TestStopsWithinALine(t *testing.T) {
	r, run, left, at := wordWithMarks(10)
	done := make(chan struct{})
	close(done)
	r.done = done
	if out := r.wholeWords(run, left, at, map[int]bool{}, 1); out != nil {
		t.Error("wholeWords went on")
	}
	if fs := r.joinPercent([]*framed{r.frame([]int{0}, 0)}); fs != nil {
		t.Error("joinPercent went on")
	}
}

// The accent of a letter set narrow or wide is as narrow or wide.
func TestAccentsSetNarrowOrWide(t *testing.T) {
	_, reg, _ := bundled(t)
	for _, k := range []float64{0.6, 1.5} {
		f := reg.scaledX(k)
		for _, c := range []string{"Ñ", "Á", "ê"} {
			r := &rec{polys: layout(f, c, 1, 0, drawing.Point{}, "k")}
			r.makeBlobs()
			all := make([]int, len(r.blobs))
			for i := range all {
				all[i] = i
			}
			if !slices.ContainsFunc(r.frame(all, 0).marked(f, 1), func(t *template) bool { return t.r == c }) {
				t.Errorf("%v wide: the accent of %s is not its own", k, c)
			}
		}
	}
}

// The DejaVu templates are made once for all recognizers, not by every New:
// they were half of its work and memory.
func TestNewLeavesDejaVu(t *testing.T) {
	size := func(f func()) uint64 {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		f()
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	dejaVuFaces()
	own := size(func() {
		for _, d := range [][]byte{regularTTF, boldTTF} {
			f, err := loadFace("", d, false)
			if err != nil {
				t.Fatal(err)
			}
			setShapes([]*face{f, f.scaledY(1.045)})
		}
	})
	got := size(func() {
		if _, err := New(&Options{NoSystemFonts: true}); err != nil {
			t.Fatal(err)
		}
	})
	if got > own*5/4 {
		t.Errorf("New takes %d bytes, the faces of the drawing's font %d", got, own)
	}
}
