package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

func TestTitleBarAreas(t *testing.T) {
	a, _ := newFakeApp()
	plain, _ := a.NewWindow(Options{})
	w, _ := a.NewWindow(Options{CustomTitleBar: true})
	if plain.CustomTitleBar() || !w.CustomTitleBar() {
		t.Fatal("CustomTitleBar not reported")
	}
	areas := []TitleBarArea{
		{gfx.Rect{W: 300, H: 40}, TitleBarDrag},
		{gfx.Rect{X: 100, Y: 5, W: 50, H: 30}, TitleBarClient},
		{gfx.Rect{X: 250, W: 25, H: 40}, TitleBarMaximize},
	}
	plain.SetTitleBarAreas(areas...)
	w.SetTitleBarAreas(areas...)
	areas[0].Part = TitleBarClient // the window keeps its own copy
	for _, tc := range []struct {
		x, y float64
		want TitleBarPart
	}{
		{10, 10, TitleBarDrag},
		{0, 0, TitleBarDrag},
		{299.5, 39.5, TitleBarDrag},
		{300, 10, TitleBarClient},
		{10, 40, TitleBarClient},
		{120, 20, TitleBarClient}, // cut out by the later area
		{120, 2, TitleBarDrag},
		{260, 20, TitleBarMaximize},
	} {
		if got := w.titleBarPart(tc.x, tc.y); got != tc.want {
			t.Errorf("part at %v,%v = %d, want %d", tc.x, tc.y, got, tc.want)
		}
		if got := plain.titleBarPart(tc.x, tc.y); got != TitleBarClient {
			t.Errorf("window without a custom title bar: part at %v,%v = %d", tc.x, tc.y, got)
		}
	}
	many := make([]TitleBarArea, 300)
	w.SetTitleBarAreas(many...)
	if len(w.titleAreas) != maxTitleBarAreas {
		t.Errorf("%d areas kept, want %d", len(w.titleAreas), maxTitleBarAreas)
	}
	w.SetTitleBarAreas()
	if w.titleBarPart(10, 10) != TitleBarClient {
		t.Error("areas not cleared")
	}
	if r := w.SystemButtons(); r != (gfx.Rect{}) {
		t.Errorf("SystemButtons %v on a backend without them", r)
	}
	if p, err := w.NewPopup(PopupOptions{Width: 10, Height: 10}); err == nil && p.CustomTitleBar() {
		t.Error("a popup has a custom title bar")
	}
}

func TestTitleBarDoubleClick(t *testing.T) {
	for _, tc := range []struct {
		pt, t  uint32
		px, py float64
		x, y   float64
		want   bool
		name   string
	}{
		{1000, 1300, 10, 10, 12, 9, true, "quick and close"},
		{1000, 1401, 10, 10, 10, 10, false, "too slow"},
		{1000, 1100, 10, 10, 15, 10, false, "too far"},
		{0, 100, 0, 0, 0, 0, false, "no first click"},
		{0xffffff00, 0x10, 5, 5, 5, 5, true, "time wraps"},
	} {
		if got := doubleClick(tc.pt, tc.t, tc.px, tc.py, tc.x, tc.y); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// The room for the system's buttons reaches from the edge they are at.
func TestSystemButtonsRect(t *testing.T) {
	if got, want := systemButtonsRect(7, 61, 600, 28), (gfx.Rect{W: 69, H: 28}); got != want {
		t.Errorf("buttons at the left: %v, want %v", got, want)
	}
	if got, want := systemButtonsRect(539, 593, 600, 28), (gfx.Rect{X: 531, W: 69, H: 28}); got != want {
		t.Errorf("buttons at the right: %v, want %v", got, want)
	}
}
