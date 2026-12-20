package text_test

import (
	"math"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testfont"
	"git.radon.win/radon/radui-go/v2/text"
)

// TestCaretAtIgnorable: the caret before a default-ignorable
// character that starts a line (ZWSP, soft hyphen, LRM) must be at the
// start of the line, and a point at the line's end must hit the end.
func TestCaretAtIgnorable(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(14, fs.Regular...)
	for _, s := range []string{"\u200bab", "\u00adab", "\u200eab", "a\n\u200bab"} {
		l := f.Layout(s, text.Options{})
		k := len(l.Lines) - 1
		ln := l.Lines[k]
		x, _, _ := l.Caret(ln.Start)
		if x != ln.X {
			t.Errorf("%q: Caret(%d) at the start of line %d is x=%v, want %v (the line is %v wide)", s, ln.Start, k, x, ln.X, ln.Width)
		}
		if c := l.LineCarets(k)[0]; math.IsNaN(c) {
			t.Errorf("%q: LineCarets(%d)[0] is NaN: the start of a line is a caret position", s, k)
		}
		endX, _, _ := l.Caret(len(s))
		if i := l.Index(endX, ln.Y-ln.Ascent/2); i != len(s) {
			t.Errorf("%q: Index at the end of the line (x=%v) = %d, want %d", s, endX, i, len(s))
		}
	}
	// In the middle of a line the caret after "x" must not sit inside x.
	want, _, _ := f.Layout("xab", text.Options{}).Caret(1)
	if got, _, _ := f.Layout("x\u200bab", text.Options{}).Caret(1); got != want {
		t.Errorf("caret after x in \"x\\u200bab\" is at %v, want %v (the width of x)", got, want)
	}
}

// TestTruncateOneLine: Options.Truncate "keeps the text on one
// line", also when the text holds VT or FF, which Layout breaks lines at.
func TestTruncateOneLine(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(14, fs.Regular...)
	for _, s := range []string{"a\nb", "a\u2028b", "a\vb", "a\fb"} {
		l := f.Layout(s, text.Options{MaxWidth: 200, Truncate: true})
		if len(l.Lines) != 1 {
			t.Errorf("Truncate of %q gave %d lines (text %q), want 1", s, len(l.Lines), l.Text)
		}
	}
}

// TestCaretIgnorableOnly: a caret position exists at the start and end
// of a line whatever the shaper removed from it, and a zero-width
// character at the end of a line adds no width (#182).
func TestCaretIgnorableOnly(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(14, fs.Regular...)
	for _, s := range []string{"\u200b", "\u200b\u200e", "ab\u200b", "\u200dab", "אב\u200fג", "\u200fאב", "a\u200b\u200bb"} {
		l := f.Layout(s, text.Options{})
		xs := l.LineCarets(0)
		if math.IsNaN(xs[0]) || math.IsNaN(xs[len(xs)-1]) {
			t.Errorf("%q: line carets %v: no position at the start or the end", s, xs)
		}
		for i := 0; i <= len(s); i++ {
			if x, _, _ := l.Caret(i); math.IsNaN(x) {
				t.Errorf("%q: Caret(%d) is NaN", s, i)
			}
		}
	}
	l := f.Layout("ab\u200b", text.Options{})
	x2, _, _ := l.Caret(2)
	x5, _, _ := l.Caret(5)
	if x2 != x5 {
		t.Errorf("caret before and after a trailing ZWSP: %v and %v, want the same", x2, x5)
	}
	l = f.Layout("a\u200b\u200bb", text.Options{})
	want, _, _ := l.Caret(1)
	for _, i := range []int{4, 7} {
		if x, _, _ := l.Caret(i); x != want {
			t.Errorf("a ZWSP ZWSP b: Caret(%d) = %v, want %v (after a)", i, x, want)
		}
	}
}
