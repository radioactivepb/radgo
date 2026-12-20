package text

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/unicode/bidi"
)

// TestEmptyForcedRTL: empty text laid out with a forced right-to-left
// base direction has a right-to-left line, so its caret aligns right
// (an empty field in a right-to-left layout, #27).
func TestEmptyForcedRTL(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(14, dv)
	for _, dir := range []bidi.Direction{bidi.Auto, bidi.LeftToRight, bidi.RightToLeft} {
		want := dir == bidi.RightToLeft
		l := f.Layout("", Options{Dir: dir, MaxWidth: 100, Align: AlignStart})
		if len(l.Lines) != 1 || l.Lines[0].RTL != want {
			t.Errorf("Layout dir %v: lines %+v, want one with RTL %v", dir, l.Lines, want)
		} else if x, _, _ := l.Caret(0); want && x != 100 {
			t.Errorf("Layout dir %v: caret at %v, want 100", dir, x)
		}
		rl := LayoutRich([]Span{{Text: "", Style: Style{Face: f}}}, Options{Dir: dir})
		if len(rl.Lines) != 1 || rl.Lines[0].RTL != want {
			t.Errorf("LayoutRich dir %v: lines %+v, want one with RTL %v", dir, rl.Lines, want)
		}
	}
}
