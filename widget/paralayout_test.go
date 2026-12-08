package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/text"
)

// TestParaLayoutMatchesLayout checks that laying text out a paragraph
// at a time gives the lines, carets and hit tests of one layout.
func TestParaLayoutMatchesLayout(t *testing.T) {
	f := testTheme(t, Light).Body()
	s := "First paragraph that is long enough to wrap twice at this width.\n\nשלום world\n" +
		"emoji 🎉 here\n\n"
	o := text.Options{MaxWidth: 140, Align: text.AlignStart}
	want := f.Layout(s, o)
	var c paraCache
	got := c.layout(f, s, o, nil)
	if got.Height != want.Height || got.Width != want.Width {
		t.Fatalf("size %vx%v, want %vx%v", got.Width, got.Height, want.Width, want.Height)
	}
	gl := got.Lines()
	if len(gl) != len(want.Lines) {
		t.Fatalf("%d lines, want %d", len(gl), len(want.Lines))
	}
	for k, w := range want.Lines {
		g := gl[k]
		if g.Start != w.Start || g.End != w.End || g.Y != w.Y || g.X != w.X || g.Width != w.Width {
			t.Errorf("line %d: %d-%d y%v x%v w%v, want %d-%d y%v x%v w%v", k,
				g.Start, g.End, g.Y, g.X, g.Width, w.Start, w.End, w.Y, w.X, w.Width)
		}
		if got.LineEnd(k) != want.LineEnd(k) {
			t.Errorf("line %d end %d, want %d", k, got.LineEnd(k), want.LineEnd(k))
		}
	}
	for i := 0; i <= len(s); i++ {
		gx, gt, gb := got.Caret(i)
		wx, wt, wb := want.Caret(i)
		if gx != wx || gt != wt || gb != wb {
			t.Errorf("caret %d: %v %v %v, want %v %v %v", i, gx, gt, gb, wx, wt, wb)
		}
	}
	for y := -5.0; y < want.Height+10; y += 3 {
		for x := -5.0; x < 160; x += 7 {
			if g, w := got.Index(x, y), want.Index(x, y); g != w {
				t.Errorf("index (%v,%v) = %d, want %d", x, y, g, w)
			}
		}
	}
	// An edit reshapes only its paragraph.
	before := got.paras[0].lay
	again := c.layout(f, s+"x", o, nil)
	if again.paras[0].lay != before {
		t.Error("unchanged paragraph was laid out again")
	}
}
