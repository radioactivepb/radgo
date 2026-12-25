package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// compose sends the preedit s, with the input method's cursor at byte cur.
func compose(r *Root, s string, cur int) {
	r.Handle(window.IMEEvent{Preedit: s, CursorBegin: cur, CursorEnd: cur})
	r.Frame()
}

// The view follows the input method's cursor, not the start of the text
// being composed.
func TestComposedTextStaysInView(t *testing.T) {
	pre := strings.Repeat("にほんご", 20)
	for _, cur := range []int{len(pre), len(pre) / 2, 0} {
		r, _, f := fieldWith(t, "")
		compose(r, pre, cur)
		x, _, _ := f.ed.cursorIn(f.ed.layout(Inf))
		ox, _ := f.textOrigin()
		in := f.inner()
		if x += ox; x < in.X-1 || x > in.X+in.W+1 {
			t.Errorf("TextField, cursor %d: at x %.0f, the text area is %.0f..%.0f", cur, x, in.X, in.X+in.W)
		}

		r, _, c := codeWith(t, "a\nb")
		compose(r, pre, cur)
		cx, _ := c.origin()
		if x := cx + c.cursorX(0); x < c.gutterW() || x > c.rect.W {
			t.Errorf("CodeEditor, cursor %d: at x %.0f, the text is at %.0f..%.0f", cur, x, c.gutterW(), c.rect.W)
		}
		compose(r, "", -1)
		if c.s.off.X != 0 {
			t.Errorf("CodeEditor: still scrolled by %.0f after the composition was cancelled", c.s.off.X)
		}
	}

	host := &imeLogHost{testHost: newTestHost(300, 150)}
	r := NewRoot(host, testTheme(t, Light))
	a := NewTextArea()
	a.SetText(strings.Repeat("line\n", 30))
	r.SetContent(a)
	r.Frame()
	a.Focus()
	r.Frame()
	press(r, window.KeyEnd, ModCommand)
	pre = strings.Repeat("にほんご", 30) // wraps
	compose(r, pre, len(pre))
	_, top, bot := a.ed.cursorIn(a.ed.current())
	if _, oy := a.textOrigin(); oy+top < 0 || oy+bot > a.rect.H {
		t.Errorf("TextArea: cursor at y %.0f..%.0f, the area is %.0f high", oy+top, oy+bot, a.rect.H)
	}
}
