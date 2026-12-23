package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

func TestToolWindowShared(t *testing.T) {
	a, _ := newFakeApp()
	owner, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	tw, err := a.NewWindow(Options{Owner: owner, Modal: true, ToolWindow: true})
	if err != nil {
		t.Fatal(err)
	}
	if !tw.ToolWindow() || tw.Modal() || tw.Owner() != owner {
		t.Errorf("ToolWindow %v Modal %v Owner %p; want true, false, the owner", tw.ToolWindow(), tw.Modal(), tw.Owner())
	}
	if tw.modalBlocker() != nil || owner.modalBlocker() != nil {
		t.Error("a tool window holds back input")
	}
	plain, _ := a.NewWindow(Options{ToolWindow: true})
	if plain.ToolWindow() {
		t.Error("ToolWindow without Owner is not ignored")
	}
	owner.Hide()
	if tw.Visible() {
		t.Error("tool window visible after its owner's Hide")
	}
	owner.Show()
	if !tw.Visible() {
		t.Error("tool window not shown with its owner")
	}
	owner.Close()
	if !tw.Closed() {
		t.Error("tool window open after its owner closed")
	}
}

func TestFitStart(t *testing.T) {
	ms := []Monitor{
		{Bounds: gfx.Rect{X: 0, Y: 0, W: 1000, H: 800}, WorkArea: gfx.Rect{X: 0, Y: 30, W: 1000, H: 770}},
		{Bounds: gfx.Rect{X: 1000, Y: 0, W: 500, H: 400}},
	}
	for _, tc := range []struct {
		x, y, w, h, wantX, wantY int
	}{
		{100, 100, 200, 100, 100, 100},   // inside
		{100, 0, 200, 100, 100, 30},      // above the work area
		{900, 750, 200, 100, 800, 700},   // past the bottom right
		{1400, 50, 200, 100, 1300, 50},   // the second monitor, no work area given
		{1300, 600, 100, 100, 1300, 300}, // below the second: its nearest
		{-50, 400, 100, 100, 0, 400},     // left of the first
		{0, 30, 5000, 5000, 0, 30},       // too large: the top left wins
	} {
		x, y := fitStart(ms, tc.x, tc.y, tc.w, tc.h)
		if x != tc.wantX || y != tc.wantY {
			t.Errorf("fitStart(%d,%d %dx%d) = %d,%d, want %d,%d", tc.x, tc.y, tc.w, tc.h, x, y, tc.wantX, tc.wantY)
		}
	}
	if x, y := fitStart(nil, 5, 6, 10, 10); x != 5 || y != 6 {
		t.Errorf("no monitors: %d,%d", x, y)
	}
}

func TestDragEndKindString(t *testing.T) {
	for k, want := range map[DragEndKind]string{DragEndUnknown: "unknown", DragEndDropped: "dropped", DragEndCancelled: "cancelled", 9: "unknown"} {
		if got := k.String(); got != want {
			t.Errorf("%d: %q, want %q", k, got, want)
		}
	}
}
