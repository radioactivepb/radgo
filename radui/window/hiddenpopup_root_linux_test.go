//go:build linux

package window_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// A menu that is open when its window is hidden is drawn inside the window
// after Show, whether or not something else asked for a layout meanwhile. It
// must not stay as a layer that nobody sees and that still takes input.
func TestHideWithMenuOpen(t *testing.T) {
	for _, relayout := range []bool{true, false} {
		x, r, b, step := renderRoot(t)
		menu := widget.NewLabel("menu")
		l := &widget.Layer{Widget: menu, Owner: b}
		r.Push(l)
		step()
		popup := menu.WindowRect()
		if x.Popups() != 1 || popup.X == 0 {
			t.Fatalf("%d popups with a menu open, at %v", x.Popups(), popup)
		}
		x.Window().Hide()
		if relayout {
			b.Relayout()
		}
		step()
		if x.Popups() != 0 {
			t.Errorf("relayout %v: %d popups on the hidden window", relayout, x.Popups())
		}
		x.Window().Show()
		step()
		if got := menu.WindowRect(); got != (gfx.Rect{W: got.W, H: got.H}) || got.W == 0 {
			t.Errorf("relayout %v: the menu is at %v after Show, not drawn in the window", relayout, got)
		}
		n := len(x.Kinds())
		r.Pop(l)
		step()
		if k := x.Kinds(); len(k) != n+1 || k[n] != "gpu" {
			t.Errorf("relayout %v: the window isn't drawn without the menu: %v", relayout, k)
		}
	}
}
