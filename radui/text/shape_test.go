package text

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// TestShapeOpenType checks shaping against HarfBuzz (testdata/shape.py):
// ligatures, Arabic joining and the lam-alef ligature, Hebrew points,
// composed and stacked marks, and kerning.
func TestShapeOpenType(t *testing.T) {
	fo, err := Open("testdata/dejavu-shape.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/shape.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][][5]int
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	face := NewFace(20, fo)
	k := fo.data().upem / face.Size
	for s, gs := range want {
		rtl := strings.IndexFunc(s, func(r rune) bool { return r >= 0x590 && r < 0x700 }) >= 0
		run := face.Shape(s, rtl)
		if len(run.Glyphs) != len(gs) {
			t.Errorf("%q: %d glyphs, want %d", s, len(run.Glyphs), len(gs))
			continue
		}
		pen := 0.0
		for i, g := range run.Glyphs {
			w := gs[i]
			cluster := utf8.RuneCountInString(s[:g.Cluster])
			adv := int(math.Round(g.Advance * k))
			dx := int(math.Round((g.X - pen) * k))
			dy := int(math.Round(-g.Y * k))
			if int(g.ID) != w[0] || cluster != w[1] || adv != w[2] || dx != w[3] || dy != w[4] {
				t.Errorf("%q glyph %d: id %d cluster %d advance %d offset %d,%d; HarfBuzz %v", s, i, g.ID, cluster, adv, dx, dy, w)
			}
			pen += g.Advance
		}
	}
}

// Carets step through a ligature evenly, and stay in order.
func TestCaretLigature(t *testing.T) {
	fo, err := Open("testdata/dejavu-shape.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	face := NewFace(20, fo)
	l := face.Layout("office", Options{})
	run := l.Lines[0].Runs[0]
	if len(run.Glyphs) != 4 {
		t.Fatalf("%d glyphs for office, want 4 (o, ffi, c, e)", len(run.Glyphs))
	}
	lig := run.Glyphs[1]
	prev := -1.0
	for i := 0; i <= 6; i++ {
		x, _, _ := l.Caret(i)
		if x <= prev {
			t.Errorf("caret %d at %v, not after %v", i, x, prev)
		}
		prev = x
	}
	x2, _, _ := l.Caret(2)
	if want := lig.X + lig.Advance/3; math.Abs(x2-want) > 1e-9 {
		t.Errorf("caret inside ffi at %v, want a third of the way, %v", x2, want)
	}
	if got := l.Index(x2+0.1, 5); got != 2 {
		t.Errorf("Index at the second caret of ffi = %d, want 2", got)
	}
}

// Text in two scripts and two fonts is split into runs the shaper can
// take, with spaces and digits joining their neighbours.
func TestItemize(t *testing.T) {
	dv, inter := testFonts(t)
	face := NewFace(14, inter, dv) // Inter lacks Hebrew; DejaVu has it
	s := "Hi, שלום 12!"
	var got []string
	for _, it := range face.itemize(s, 0, len(s), nil) {
		got = append(got, it.font.Family()+"/"+it.script+":"+s[it.a:it.b])
	}
	want := []string{"Inter/Latn:Hi, ", "DejaVu Sans/Hebr:שלום", "Inter/Hebr: 12!"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("items %q, want %q", got, want)
	}
}

// The ASCII shortcut agrees with full segmentation.
func TestFirstGrapheme(t *testing.T) {
	for _, s := range []string{"ab", "áb", "\r\nx", "\r\r", "a", "", "a‍z", "ë", "1️⃣", "ab̀", "\x7f̀"} {
		for i := 0; i <= len(s); i++ {
			if got, want := firstGrapheme(s[i:]), segment.FirstGrapheme(s[i:]); got != want {
				t.Errorf("%q at %d: %d, want %d", s, i, got, want)
			}
		}
	}
}
