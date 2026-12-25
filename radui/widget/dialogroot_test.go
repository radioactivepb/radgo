package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestCentered(t *testing.T) {
	m := window.Monitor{Bounds: gfx.Rect{X: 100, W: 1280, H: 800}, WorkArea: gfx.Rect{X: 100, Y: 20, W: 1280, H: 730}}
	o := centered(window.Options{Width: 320, Height: 200}, m)
	if !o.Positioned || o.ScreenX != 580 || o.ScreenY != 270 {
		t.Errorf("at %d, %d (positioned %v), want 580, 270", o.ScreenX, o.ScreenY, o.Positioned)
	}
	if o := centered(window.Options{Width: 320, Height: 200}, window.Monitor{}); o.Positioned {
		t.Error("positioned on a monitor that is not known")
	}
}
