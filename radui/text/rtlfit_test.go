package text

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
)

// breakable reports whether s has a line break opportunity inside it
// (not counting one at its end).
func breakable(s string) bool {
	n := 0
	for range linebreak.SegmentsOptions(s, &lbOptions) {
		n++
	}
	return n > 1
}

// drawnWidth is the width that the line s[start:end] of rich text would
// be drawn at, worked out here on its own as the test's reference: the
// bidi runs of the line, each shaped in pieces where the spans change,
// without trailing white space. spanStart holds the offset of each span
// and faces its face.
func drawnWidth(s string, faces []*Face, spanStart []int, start, end int) float64 {
	vis := trimNewline(s, start, end)
	ink := trimSpace(s, start, vis)
	runs := []bidi.Run{{Start: start, End: vis}}
	res := bidi.Resolve(s, bidi.Auto)
	if !belowHebrew(s) {
		runs = res.VisualRuns(start, vis)
	}
	w := 0.0
	for _, r := range runs {
		for k := range faces {
			a, b := spanStart[k], len(s)
			if k+1 < len(faces) {
				b = spanStart[k+1]
			}
			a, b = max(a, r.Start), min(b, r.End)
			if a >= b {
				continue
			}
			for _, g := range faces[k].shape(s, a, b, r.RTL() && !belowHebrew(s), nil).Glyphs {
				if g.Cluster < ink {
					w += g.Advance
				}
			}
		}
	}
	return w
}

// checkTight checks the lines of a layout of s, in spans of the given
// faces starting at spanStart, against MaxWidth w as they would be
// drawn (drawnWidth): a line with a break opportunity in it fits, and
// a line that ends at a break opportunity (not a line separator, nor a
// break forced inside a word) ends there because the next word would
// not have fit. It returns how many lines it checked each way.
func checkTight(t *testing.T, name, s string, faces []*Face, spanStart []int, w float64, lines []Line) (fit, full int) {
	t.Helper()
	segEnd := map[int]int{} // break opportunity -> end of the segment after it
	pos := 0
	for sg := range linebreak.SegmentsOptions(s, &lbOptions) {
		segEnd[pos] = pos + len(sg.Text)
		pos += len(sg.Text)
	}
	for i, ln := range lines {
		if got := drawnWidth(s, faces, spanStart, ln.Start, ln.End); math.Abs(got-ln.Width) > 1e-9 {
			t.Errorf("%s: line %q has Width %v, drawn %v", name, s[ln.Start:ln.End], ln.Width, got)
		}
		text := s[ln.Start:trimSpace(s, ln.Start, ln.End)]
		if breakable(text) {
			fit++
			if ln.Width > w+1e-9 {
				t.Errorf("%s: line %q is %v wide, MaxWidth %v (text %q)", name, text, ln.Width, w, s)
			}
		}
		next, ok := segEnd[ln.End]
		if i+1 == len(lines) || !ok || trimNewline(s, ln.Start, ln.End) != ln.End {
			continue
		}
		full++
		if nw := drawnWidth(s, faces, spanStart, ln.Start, next); nw <= w {
			t.Errorf("%s: line %q broke early: with the next word %q it is %v wide, MaxWidth %v (text %q)",
				name, text, s[ln.End:next], nw, w, s)
		}
	}
	return fit, full
}

// TestRTLBreaksFitDrawnWidth is the check for radui-go issue #112: in
// text with Hebrew or Arabic, a line is drawn in bidi runs, which can
// split what the breaker's measurer shapes as one piece (in an RTL
// paragraph the hyphens of "-AV-" go with the right-to-left run, so the
// "-A" and "V-" kerns are not drawn). Lines must still fit MaxWidth as
// drawn when they have a break opportunity, and break only when the
// next word does not fit as drawn: Layout and LayoutRich (two spans of
// different faces) on a random Hebrew/Arabic/Latin and punctuation
// corpus with kerning pairs next to neutrals.
func TestRTLBreaksFitDrawnWidth(t *testing.T) {
	dv, inter := testFonts(t)
	faces := []*Face{NewFace(14, dv), NewFace(13, inter, dv), NewFace(22, inter, dv)}
	words := []string{"שלום", "مرحبا", "-x", "-", "x", "The", "AVATAR", "Wolf", "To", "yy", "(1)", "LTAVWA", "–", ".", ",", "«a»", "123",
		"AV", "-AV-", "-AV", "مرحبا-AV-", "\n"}
	n := 600
	if testing.Short() {
		n = 150
	}
	r := rand.New(rand.NewSource(112))
	fit, full := 0, 0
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
		f, g := faces[r.Intn(len(faces))], faces[r.Intn(len(faces))]
		// One face, and the same text in two spans of different faces.
		cut := len(s) / 2
		for cut < len(s) && s[cut]&0xC0 == 0x80 {
			cut++
		}
		a, b2 := checkTight(t, "Layout", s, []*Face{f}, []int{0}, w, f.Layout(s, Options{MaxWidth: w}).Lines)
		fit, full = fit+a, full+b2
		a, b2 = checkTight(t, "LayoutRich", s, []*Face{f, g}, []int{0, cut}, w, LayoutRich([]Span{
			{Text: s[:cut], Style: Style{Face: f}},
			{Text: s[cut:], Style: Style{Face: g}},
		}, Options{MaxWidth: w}).Lines)
		fit, full = fit+a, full+b2
		if t.Failed() {
			return
		}
	}
	if fit < n || full < n {
		t.Fatalf("checked %d lines for fit and %d for breaking early; too few", fit, full)
	}
}

// TestRTLKernCase sweeps MaxWidth over the case from #112 and the one
// from its review: lines with a break opportunity fit as drawn, and no
// line breaks before it must. "مرحبا-AV- שלום ,שלום שלום" at 13 px
// MaxWidth 172.25 was drawn 172.68 px wide in one line, as the "-A"/"V-"
// kerns the measurer counted are not drawn.
func TestRTLKernCase(t *testing.T) {
	dv, inter := testFonts(t)
	f := NewFace(13, inter, dv)
	for _, s := range []string{"مرحبا -x", "مرحبا-AV- שלום ,שלום שלום"} {
		whole := f.Layout(s, Options{}).Lines[0].Width
		for w := 5.0; w <= whole+2; w += 0.25 {
			lines := f.Layout(s, Options{MaxWidth: w}).Lines
			checkTight(t, "Layout", s, []*Face{f}, []int{0}, w, lines)
			if w >= whole && len(lines) != 1 {
				t.Errorf("%q at MaxWidth %v (whole %v): %d lines, want 1", s, w, whole, len(lines))
			}
		}
	}
	s := "مرحبا-AV- שלום ,שלום שלום"
	for _, w := range []float64{172.25, 172.5} {
		for _, ln := range f.Layout(s, Options{MaxWidth: w}).Lines {
			if ln.Width > w {
				t.Errorf("MaxWidth %v: line %q is %v wide", w, s[ln.Start:ln.End], ln.Width)
			}
		}
	}
}

// BenchmarkLayoutParagraph wraps one long paragraph (about 40 KB, some
// 700 lines at 400 px) in plain Latin text and in mixed Latin, Hebrew
// and Arabic, with Layout and with LayoutRich in spans of a few words.
func BenchmarkLayoutParagraph(b *testing.B) {
	dv, inter := testFonts(b)
	f := NewFace(14, inter, dv)
	texts := map[string][]string{
		"Latin": {"The", "quick", "brown", "fox", "jumps", "over", "the", "lazy", "dog.", "AVATAR", "Wolf,", "(1)"},
		"Mixed": {"The", "quick", "brown", "fox", "שלום", "مرحبا", "-AV-", "AVATAR", "Wolf,", "(1)", "עולם", "كتاب"},
	}
	for _, name := range []string{"Latin", "Mixed"} {
		words := texts[name]
		r := rand.New(rand.NewSource(1))
		var sb strings.Builder
		var spans []Span
		for sb.Len() < 40000 {
			n := sb.Len()
			for k := 0; k < 4; k++ {
				sb.WriteString(words[r.Intn(len(words))])
				sb.WriteByte(' ')
			}
			spans = append(spans, Span{Text: sb.String()[n:], Style: Style{Face: f}})
		}
		s := sb.String()
		b.Run(name+"/Layout", func(b *testing.B) {
			for range b.N {
				f.Layout(s, Options{MaxWidth: 400})
			}
		})
		b.Run(name+"/LayoutRich", func(b *testing.B) {
			for range b.N {
				LayoutRich(spans, Options{MaxWidth: 400})
			}
		})
	}
}
