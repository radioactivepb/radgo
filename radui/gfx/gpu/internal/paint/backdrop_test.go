package paint

import (
	"image"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// What SaveBackdrop kept is there in the next frames, until one doesn't use
// it.
func TestBackdrop(t *testing.T) {
	defer hangtest.Scene(t, func() { TestBackdrop(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 64, 48)
	defer c.Close()
	red, blue := gfx.RGB(200, 30, 20), gfx.RGB(10, 20, 210)
	all := image.Rect(0, 0, 64, 48)
	pixel := func(what string, x, y int, want gfx.Color) {
		t.Helper()
		if got := read(t, c).Pixel(x, y); got != want {
			t.Errorf("%s: %v at %d,%d, want %v", what, got, x, y, want)
		}
	}

	if c.SaveBackdrop() || c.DrawBackdrop(all) {
		t.Error("a backdrop outside of a frame")
	}
	begin(t, c)
	if c.DrawBackdrop(all) {
		t.Error("a backdrop that wasn't saved")
	}
	c.Clear(red)
	if !c.SaveBackdrop() {
		t.Fatal("no backdrop")
	}
	c.Clear(blue)
	end(t, c)
	pixel("saved", 5, 5, blue)

	begin(t, c)
	c.Translate(7, 7)
	c.ClipRect(gfx.Rect{W: 1, H: 1})
	if !c.DrawBackdrop(image.Rect(-5, 10, 20, 30)) {
		t.Fatal("the backdrop is gone")
	}
	c.FillRect(gfx.Rect{W: 1, H: 10}, blue) // over it
	end(t, c)
	pixel("inside", 0, 10, red)
	pixel("inside", 19, 29, red)
	pixel("outside", 20, 29, blue)
	pixel("outside", 0, 9, blue)

	begin(t, c)
	c.SaveLayer(0.5, gfx.SrcOver)
	if c.SaveBackdrop() || c.DrawBackdrop(all) {
		t.Error("a backdrop inside a layer")
	}
	c.Restore()
	end(t, c)
	begin(t, c)
	if c.DrawBackdrop(all) || c.backdrop != nil {
		t.Error("the backdrop outlived a frame that didn't use it")
	}
	end(t, c)

	begin(t, c)
	c.SaveBackdrop()
	end(t, c)
	if err := c.Resize(30, 30); err != nil {
		t.Fatal(err)
	}
	begin(t, c)
	if c.DrawBackdrop(all) {
		t.Error("a backdrop of another size")
	}
	end(t, c)
}
