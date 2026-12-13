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
// words and grapheme clusters too), empty and face-less spans, long
// unbreakable words and line separators.
func TestRichBreakLinesMatchesOld(t *testing.T) {
	dv, inter := testFonts(t)
	faces := []*Face{NewFace(14, dv), NewFace(13, inter, dv), NewFace(22, inter, dv), nil}
	words := []string{"The", "quick", "brown", "fox", "AVATAR", "Wolf", "To", "yy", "supercalifragilisticexpialidocious",
		"שלום", "مرحبا", "日本語のテキスト", "a\u0301e\u0301", "\n", "  ", "x", "LTAVWA", "\t", "-", "https://example.com/a/b?c=d",
		strings.Repeat("W", 90), strings.Repeat("ab", 70), strings.Repeat("مرحبا", 20)}
	r := rand.New(rand.NewSource(106))
	n := 600
	if testing.Short() {
		n = 150
	}
	bad := 0
	for i := 0; i < n; i++ {
		var b strings.Builder
		for j := r.Intn(30); j > 0; j-- {
			b.WriteString(words[r.Intn(len(words))])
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
		if want := oldRichBreakLines(spans, w); !slices.Equal(got, want) {
			if bad++; bad < 5 {
				t.Errorf("w=%v %q (%d spans):\nnew %v\nold %v", w, s, len(spans), got, want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, n)
	}
}

// TestLayoutLongWordLinear is the regression test for radui-go issue
// #106: wrapping a long word with no break opportunity, in one span or in
// thousands, shapes each byte a bounded number of times instead of
// reshaping the rest of the word after every line.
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
	}
	for _, c := range cases {
		before := shapedBytes.Load()
		l := c.lay()
		shaped := shapedBytes.Load() - before
		if len(l.Lines) < n/100 {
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
