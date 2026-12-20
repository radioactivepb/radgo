package text

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestRichBreakLinesMatchesOld checks that LayoutRich breaks lines where
// the breaker before radui-go issue #106 did, on random rich text: mixed
// faces and scripts, spans cut anywhere between characters (inside
// words and grapheme clusters too, flags split between their regional
// indicators included), empty and face-less spans, long unbreakable words
// and line separators.
//
// Text without right-to-left words must match exactly. Text with Hebrew
// or Arabic words may differ in a rare few cases, which are logged and
// capped, not failed: the breaker measures a stretch in the context of
// its span, where spaces and punctuation after Hebrew or Arabic join
// that script's item, so in "مرحبا -x" the "-" is measured in the
// Arabic item and loses the "-x" kern; the old breaker shaped each
// stretch on its own. Face.Layout's measurer has measured that way since
// it replaced its own old breaker (TestBreakLinesMatchesOld's corpus has
// no such text). Neither breaker measures what is drawn, which is in
// bidi runs; since issue #112 breaks are decided by the line as drawn
// (see wrap), which TestRTLBreaksFitDrawnWidth checks. The flags are only
// in the exact corpus, so the tolerance cannot hide a flag case.
//
// Only the test fonts are compared. In them, Arabic joining forms have
// the same advances, so this cannot show the other deliberate
// difference: after a forced break inside a word, the rest is now
// measured in its contextual forms (see measurer).
func TestRichBreakLinesMatchesOld(t *testing.T) {
	dv, inter := testFonts(t)
	faces := []*Face{NewFace(14, dv), NewFace(13, inter, dv), NewFace(22, inter, dv), nil}
	common := []string{"The", "quick", "brown", "fox", "AVATAR", "Wolf", "To", "yy", "supercalifragilisticexpialidocious",
		"日本語のテキスト", "a\u0301e\u0301", "\n", "  ", "x", "LTAVWA", "\t", "-", "https://example.com/a/b?c=d",
		strings.Repeat("W", 90), strings.Repeat("ab", 70)}
	corpora := []struct {
		name  string
		seed  int64
		words []string
		rtl   bool // differences are tolerated, see above
	}{
		{"rtl", 106, append([]string{"שלום", "مرحبا", strings.Repeat("مرحبا", 20)}, common...), true},
		{"flags", 110, append([]string{"🇺", "🇺🇸🇫🇷", strings.Repeat("🇸🇫", 12)}, common...), false},
	}
	n := 600
	if testing.Short() {
		n = 150
	}
	for _, c := range corpora {
		r := rand.New(rand.NewSource(c.seed))
		bad := 0
		for i := 0; i < n; i++ {
			var b strings.Builder
			for j := r.Intn(30); j > 0; j-- {
				b.WriteString(c.words[r.Intn(len(c.words))])
				if r.Intn(3) > 0 {
					b.WriteByte(' ')
				}
			}
			s := b.String()
			// Cut s into spans between random characters.
			var cuts []int
			for k := r.Intn(12); k > 0 && len(s) > 0; k-- {
				c := r.Intn(len(s) + 1)
				for c < len(s) && !utf8.RuneStart(s[c]) {
					c++
				}
				cuts = append(cuts, c)
			}
			cuts = append(cuts, 0, len(s))
			slices.Sort(cuts)
			var spans []Span
			for k := 1; k < len(cuts); k++ {
				f := faces[r.Intn(len(faces))]
				if k == 1 && f == nil {
					f = faces[0]
				}
				spans = append(spans, Span{Text: s[cuts[k-1]:cuts[k]], Style: Style{Face: f}})
			}
			w := float64(r.Intn(300) + 5)
			var got [][2]int
			for _, ln := range LayoutRich(spans, Options{MaxWidth: w}).Lines {
				got = append(got, [2]int{ln.Start, ln.End})
			}
			want := oldRichBreakLines(spans, w)
			if slices.Equal(got, want) {
				continue
			}
			bad++
			if c.rtl {
				t.Logf("%s: known difference, w=%v %q:\nnew %v\nold %v", c.name, w, s, got, want)
			} else if bad < 5 {
				t.Errorf("%s: w=%v %q (%d spans, cut at %v):\nnew %v\nold %v", c.name, w, s, len(spans), cuts, got, want)
			}
		}
		if !c.rtl && bad > 0 {
			t.Errorf("%s: %d of %d differ", c.name, bad, n)
		}
		if c.rtl && bad*50 > n {
			t.Errorf("%s: %d of %d differ; expected a rare few", c.name, bad, n)
		}
	}
}

// TestLayoutLongWordLinear is the regression test for radui-go issue
// #106: wrapping a long word with no break opportunity, in one span or in
// thousands, shapes each byte a bounded number of times instead of
// reshaping the rest of the word after every line. It counts shaped bytes
// in package-wide counters, so it must not use t.Parallel, nor may other
// tests in this package that lay out text.
func TestLayoutLongWordLinear(t *testing.T) {
	dv, inter := testFonts(t)
	f, g := NewFace(14, dv), NewFace(15, inter, dv)
	const n = 40000
	word := strings.Repeat("abcdefghij", n/10)
	var many []Span // 8000 spans alternating faces, all one word
	for i := 0; i < n; i += 5 {
		st := Style{Face: f}
		if i%10 != 0 {
			st.Face = g
		}
		many = append(many, Span{Text: word[i : i+5], Style: st})
	}
	cases := []struct {
		name string
		lay  func() *Layout
	}{
		{"Layout", func() *Layout { return f.Layout(word, Options{MaxWidth: 300}) }},
		{"LayoutRich one span", func() *Layout {
			return LayoutRich([]Span{{Text: word, Style: Style{Face: f}}}, Options{MaxWidth: 300}).Layout
		}},
		{"LayoutRich many spans", func() *Layout { return LayoutRich(many, Options{MaxWidth: 300}).Layout }},
		// Flags paired across the span edge, so the second span's own
		// clusters never line up with the paragraph's (measured on
		// their own, see measurer.at).
		{"LayoutRich split flags", func() *Layout {
			return LayoutRich([]Span{{Text: "🇺", Style: Style{Face: f}},
				{Text: strings.Repeat("🇸🇫", n/8-1) + "🇸", Style: Style{Face: f}}}, Options{MaxWidth: 300}).Layout
		}},
	}
	countShaped.Store(true)
	defer countShaped.Store(false)
	for _, c := range cases {
		before := shapedBytes.Load()
		l := c.lay()
		shaped := shapedBytes.Load() - before
		if len(l.Lines) < n/200 {
			t.Errorf("%s: %d lines; the word did not wrap", c.name, len(l.Lines))
		}
		checkCover(t, l)
		// Measuring, breaking between clusters and the final shaping of
		// each line each pass over the text about once. Before the fix
		// this was about 500 times the length.
		t.Logf("%s: %.2f shaped bytes per byte", c.name, float64(shaped)/n)
		if shaped > 8*n {
			t.Errorf("%s: shaped %d bytes for %d bytes of text (%.1f each)", c.name, shaped, n, float64(shaped)/n)
		}
	}
}

func BenchmarkLayoutRichLongWord(b *testing.B) {
	dv, inter := testFonts(b)
	f, g := NewFace(14, dv), NewFace(15, inter, dv)
	word := strings.Repeat("abcdefghij", 4000)
	var many []Span
	for i := 0; i < len(word); i += 5 {
		st := Style{Face: f}
		if i%10 != 0 {
			st.Face = g
		}
		many = append(many, Span{Text: word[i : i+5], Style: st})
	}
	b.Run("OneSpan", func(b *testing.B) {
		for range b.N {
			LayoutRich([]Span{{Text: word, Style: Style{Face: f}}}, Options{MaxWidth: 300})
		}
	})
	b.Run("ManySpans", func(b *testing.B) {
		for range b.N {
			LayoutRich(many, Options{MaxWidth: 300})
		}
	})
}

// TestRichBreakRegionalIndicatorsAcrossSpans covers a review finding on
// radui-go issue #106: a flag whose two regional indicators are in
// different spans makes cluster boundaries of the whole text fall inside
// the clusters of a span's own text. The breaker must still measure such
// stretches as the old breaker did, not round them out to the span's
// clusters.
func TestRichBreakRegionalIndicatorsAcrossSpans(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(14, dv)
	cases := [][]Span{
		{{Text: "🇺", Style: Style{Face: f}}, {Text: strings.Repeat("🇸🇫", 60) + " x", Style: Style{Face: f}}},
		{{Text: "a 🇺", Style: Style{Face: f}}, {Text: "🇸🇫🇷 " + strings.Repeat("🇸🇫", 7) + " 🇫🇷", Style: Style{Face: f}}},
		{{Text: "🇺🇸🇫", Style: Style{Face: f}}, {Text: "🇷🇺", Style: Style{Face: f}}, {Text: "🇸 " + strings.Repeat("🇫🇷", 30), Style: Style{Face: f}}},
	}
	for i, spans := range cases {
		bad := 0
		for w := 5.0; w <= 400; w += 0.5 {
			var got [][2]int
			for _, ln := range LayoutRich(spans, Options{MaxWidth: w}).Lines {
				got = append(got, [2]int{ln.Start, ln.End})
			}
			if want := oldRichBreakLines(spans, w); !slices.Equal(got, want) {
				if bad++; bad < 3 {
					t.Errorf("case %d w=%v:\nnew %v\nold %v", i, w, got, want)
				}
			}
		}
		if bad > 0 {
			t.Errorf("case %d: %d widths differ", i, bad)
		}
	}
}
