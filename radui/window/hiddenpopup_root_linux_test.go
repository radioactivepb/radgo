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

// A menu opened in the same turn as Show gets its popup once the window has
// a frame again (#353). The fake compositor ends the connection, as Mutter
// does, over one that comes before.
func TestMenuRightAfterShow(t *testing.T) {
	x, r, b, step := renderRoot(t)
	x.Window().Hide()
	x.Window().Show()
	menu := widget.NewLabel("menu")
	r.Push(&widget.Layer{Widget: menu, Owner: b})
	step()
	step()
	if err := x.Window().App().Err(); err != nil {
		t.Fatal(err)
	}
	if x.Popups() != 1 || menu.WindowRect().X == 0 {
		t.Errorf("%d popups, the menu at %v", x.Popups(), menu.WindowRect())
	}
}
