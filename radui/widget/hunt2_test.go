package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// A plain paragraph whose bytes equal another paragraph's styled key
// gets its own layout (bug hunt 2, B8: it drew the other line's text).
func TestParaKeyCollision(t *testing.T) {
	st := []TextStyle{{Start: 0, End: 1, Color: gfx.Color{R: 255, A: 255}}}
	keys := map[string]string{}
	for _, c := range []struct {
		para   string
		styles []TextStyle
	}{
		{"a", nil}, {"a", st}, {styleKey("a", st), nil}, {"\x00pa", nil}, {"\x00a", nil},
		{"a\x00", st}, {"", st}, {"", nil}, {paraKey("\x00", nil), nil},
	} {
		k := paraKey(c.para, c.styles)
		if prev, dup := keys[k]; dup {
			t.Errorf("paraKey(%q, %d styles) collides with %s", c.para, len(c.styles), prev)
		}
		keys[k] = c.para
	}

	f := testTheme(t, Light).Body()
	evil := styleKey("a", st)
	s := "a\n" + evil
	sty := &paraStyle{styles: func(i int, p string) []TextStyle {
		if i == 0 {
			return st
		}
		return nil
	}, faceFor: func(bool, bool) *text.Face { return f }}
	var c paraCache
	pl := c.layout(f, s, text.Options{}, sty)
	if p1 := pl.paras[1]; p1.lay == pl.paras[0].lay || p1.lay.Lines[len(p1.lay.Lines)-1].End != len(evil) {
		t.Errorf("paragraph 1 (%d bytes) got paragraph 0's layout", len(evil))
	}
}

// A tab removed or added between the press on a close button and the
// release does not make the release close the tab that slid under the
// pointer (bug hunt 2, B10).
func TestTabBarCloseAfterRemove(t *testing.T) {
	for _, change := range []func(*TabBar){
		func(tb *TabBar) { tb.Remove(0) },
		func(tb *TabBar) { tb.Insert(0, "new") },
	} {
		tb := NewTabBar()
		for _, s := range []string{"aaaa", "bbbb", "cccc", "dddd"} {
			tb.Add(s)
		}
		var closed []string
		tb.OnClose = func(i int) { closed = append(closed, tb.Title(i)) }
		r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
		wr := tb.WindowRect()
		cr := tb.closeRect(2)
		x, y := wr.X+cr.X+cr.W/2, wr.Y+cr.Y+cr.H/2
		move(r, x, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
		change(tb) // the app changes the tabs meanwhile
		r.Layout()
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
		if len(closed) != 0 {
			t.Errorf("pressed close on cccc, then the tabs changed: closed %v", closed)
		}
	}
}
