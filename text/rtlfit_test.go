package text

import (
	"math/rand"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/unicode/linebreak"
)

// breakable reports whether s has a line break opportunity inside it
// (not counting one at its end).
func breakable(s string) bool {
	n := 0
	for range linebreak.Segments(s) {
		n++
	}
	return n > 1
}

// TestRTLBreaksFitDrawnWidth is the check behind the decision on radui-go
// issue #112: next to Hebrew or Arabic the measurer measures a stretch
// in its paragraph item, so a break can differ from the old
// segment-by-segment breaker (TestRichBreakLinesMatchesOld), but the
// widths it breaks by are the widths the lines are drawn at. Every line
// with a break opportunity inside it (so the breaker could have broken
// there) fits MaxWidth as laid out.
func TestRTLBreaksFitDrawnWidth(t *testing.T) {
	dv, inter := testFonts(t)
	faces := []*Face{NewFace(14, dv), NewFace(13, inter, dv), NewFace(22, inter, dv)}
	words := []string{"שלום", "مرحبا", "-x", "-", "x", "The", "AVATAR", "Wolf", "To", "yy", "(1)", "LTAVWA", "–", ".", ",", "«a»", "123"}
	n := 600
	if testing.Short() {
		n = 150
	}
	r := rand.New(rand.NewSource(112))
	checked := 0
	for i := 0; i < n; i++ {
		var b strings.Builder
		for j := r.Intn(25) + 1; j > 0; j-- {
			b.WriteString(words[r.Intn(len(words))])
			if r.Intn(3) > 0 {
				b.WriteByte(' ')
			}
		}
		s := b.String()
		w := float64(r.Intn(200) + 5)
		f := faces[r.Intn(len(faces))]
		// One face, and the same text in two spans of different faces.
		cut := len(s) / 2
		for cut < len(s) && s[cut]&0xC0 == 0x80 {
			cut++
		}
		layouts := map[string][]Line{
			"Layout": f.Layout(s, Options{MaxWidth: w}).Lines,
			"LayoutRich": LayoutRich([]Span{
				{Text: s[:cut], Style: Style{Face: f}},
				{Text: s[cut:], Style: Style{Face: faces[r.Intn(len(faces))]}},
			}, Options{MaxWidth: w}).Lines,
		}
		for name, lines := range layouts {
			for _, ln := range lines {
				text := strings.TrimRight(s[ln.Start:ln.End], " \n")
				if !breakable(text) {
					continue // one unbreakable stretch may overflow
				}
				checked++
				if ln.Width > w+1e-6 {
					t.Errorf("%s: line %q is %v wide, MaxWidth %v (text %q)", name, text, ln.Width, w, s)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no line with a break opportunity was checked")
	}
}

// TestRTLKernCase is the case from #112: after Arabic, "-x" is measured
// in the Arabic item, where the "-x" kern does not apply, and drawn
// that way too, so a break by that measure never overflows (the old
// segment-by-segment breaker kept "-x" on a 13 px line that is drawn
// 13.076 px wide).
func TestRTLKernCase(t *testing.T) {
	dv, inter := testFonts(t)
	f := NewFace(13, inter, dv)
	s := "مرحبا -x"
	whole := f.Layout(s, Options{}).Lines[0].Width
	for w := 5.0; w <= whole+2; w += 0.25 {
		for _, ln := range f.Layout(s, Options{MaxWidth: w}).Lines {
			if text := strings.TrimRight(s[ln.Start:ln.End], " "); breakable(text) && ln.Width > w+1e-6 {
				t.Errorf("MaxWidth %v: line %q is %v wide", w, text, ln.Width)
			}
		}
	}
}
