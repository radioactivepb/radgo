package window

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// A Surface emptied before its memory is freed (#158) must draw nothing,
// even with the clip and saved states it had before: a caller still
// holding it after Close or a resize must neither crash nor panic.
func TestEmptySurfaceDrawsNothing(t *testing.T) {
	s := gfx.NewSurface(64, 48)
	s.Save()
	s.ClipRect(gfx.Rect{X: 4, Y: 4, W: 40, H: 30})
	emptySurface(s)
	if s.W != 0 || s.H != 0 || s.Stride != 0 || s.Pix != nil {
		t.Fatalf("not empty: %dx%d stride %d, %d bytes", s.W, s.H, s.Stride, len(s.Pix))
	}
	s.Clear(gfx.RGB(255, 0, 0))
	s.FillRect(gfx.Rect{W: 64, H: 48}, gfx.RGB(0, 255, 0))
	s.Restore()
	s.Clear(gfx.RGB(0, 0, 255))
	emptySurface(nil) // does nothing
}
