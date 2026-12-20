//go:build linux

package window

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// A Framebuffer still held when its window closes must draw nothing, not
// write to the munmapped MIT-SHM segment and kill the process (#158).
func TestX11FramebufferAfterClose(t *testing.T) {
	needX11E2E(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	fb := w.Framebuffer()
	if fb.W == 0 {
		t.Fatal("empty framebuffer")
	}
	w.Close()
	if fb.W != 0 || fb.H != 0 || fb.Pix != nil {
		t.Errorf("held framebuffer still %dx%d, %d bytes after Close", fb.W, fb.H, len(fb.Pix))
	}
	fb.Clear(gfx.RGB(255, 0, 0)) // SIGSEGV before the fix, with MIT-SHM
}
