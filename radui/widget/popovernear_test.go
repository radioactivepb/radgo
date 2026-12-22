package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A popover at an anchor belongs to its widget: it takes the widget's
// direction and theme, and closes as ShowPopover's does.
func TestShowPopoverNear(t *testing.T) {
	owner := NewLabel("owner")
	r, _ := newTestRoot(t, 400, 300, NewStack(owner))
	owner.SetDirection(DirRTL)
	dark := testTheme(t, Dark)
	owner.SetTheme(dark)
	content := NewLabel("content")
	closed := 0
	c := owner.ShowPopoverNear(content, gfx.Rect{X: 100, Y: 100, W: 1, H: 16}, window.PopupBelow, func() { closed++ })
	r.Step(nil)
	if content.Root() == nil {
		t.Fatal("not shown")
	}
	if content.Direction() != DirRTL || content.Theme() != dark {
		t.Fatalf("direction %v, theme from the owner %v", content.Direction(), content.Theme() == dark)
	}
	if wr := content.WindowRect(); wr.Y < 116 {
		t.Fatalf("content at %v, want below the anchor", wr)
	}
	c()
	if closed != 1 || content.Root() != nil {
		t.Fatalf("closed %d", closed)
	}
	if NewLabel("x").ShowPopoverNear(content, gfx.Rect{}, window.PopupBelow, nil) == nil {
		t.Fatal("nil close for a widget not in a Root")
	}
}
