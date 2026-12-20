package text

import (
	"strings"
	"testing"
)

// TestLayoutInvalidUTF8 is the regression test for radui-go issue #110:
// font fallback sliced a cluster by the length of U+FFFD (3 bytes) when
// its base was an invalid byte, and panicked on short invalid input.
func TestLayoutInvalidUTF8(t *testing.T) {
	dv, inter := testFonts(t)
	f := NewFace(14, inter, dv)
	for _, s := range []string{
		"\xd9", "\xff", "\xe2\x82", "a\xd9", "\xd9\u0301", "\xff\U0001F3FB", "x\xe2\x82 y\xf0\x9f",
		"\xd9\xd9\xd9 \xc0\xaf " + strings.Repeat("\xed\xa0\x80", 3), "مرحبا\xd9", "🇺\xff🇸",
	} {
		for _, w := range []float64{0, 3, 40} {
			l := f.Layout(s, Options{MaxWidth: w})
			checkCover(t, l)
			LayoutRich([]Span{{Text: s, Style: Style{Face: f}}, {Text: s[:len(s)/2], Style: Style{Face: NewFace(20, dv)}}},
				Options{MaxWidth: w})
		}
	}
}

// FuzzLayout lays out arbitrary bytes with Layout and LayoutRich, cut
// into spans at a fuzzed position. It must not panic and Layout's lines
// must cover the text.
func FuzzLayout(f *testing.F) {
	dv, inter := testFonts(f)
	face, other := NewFace(14, inter, dv), NewFace(9, dv)
	f.Add("hello world", 3, 40.0)
	f.Add("\xd9", 0, 5.0)
	f.Add("🇺🇸🇫🇷 مرحبا\u0301 日本語", 4, 12.5)
	f.Add("a\r\n\tb\u2028c", 2, 0.0)
	f.Fuzz(func(t *testing.T, s string, cut int, w float64) {
		if len(s) > 4096 || w > 1e6 || w < -1e6 || w != w {
			return
		}
		checkCover(t, face.Layout(s, Options{MaxWidth: w}))
		c := 0
		if len(s) > 0 {
			c = (cut%len(s) + len(s)) % len(s)
		}
		LayoutRich([]Span{{Text: s[:c], Style: Style{Face: face}}, {Text: s[c:], Style: Style{Face: other}}},
			Options{MaxWidth: w})
	})
}
