package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// Centered keeps its widget at its own size in the middle of the free
// room, also below a sibling in a Column and right to left.
func TestCenteredWidget(t *testing.T) {
	for _, dir := range []widget.Direction{widget.DirLTR, widget.DirRTL} {
		btn := widget.NewButton("Sign in", nil)
		top := widget.NewLabel("Welcome")
		mid := widget.Centered(btn)
		h := widgettest.New(t, widget.Column(top, mid), &widgettest.Options{Width: 400, Height: 300})
		h.Root().SetDirection(dir)
		h.Frame()
		b := h.Find(a11y.RoleButton, "Sign in").Bounds()
		if b.W >= 200 || b.H >= 60 {
			t.Fatalf("dir %v: button %v: want its own size", dir, b)
		}
		room := mid.Rect()
		if room.H < 200 {
			t.Fatalf("dir %v: %v: want the room below the label", dir, room)
		}
		if x := b.X + b.W/2; x < 199 || x > 201 {
			t.Errorf("dir %v: button %v: middle at %v across, want 200", dir, b, x)
		}
		if y, want := b.Y+b.H/2, room.Y+room.H/2; y < want-1 || y > want+1 {
			t.Errorf("dir %v: button %v: middle at %v down, want %v", dir, b, y, want)
		}
	}
}
