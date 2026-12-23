//go:build darwin

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestFramebufferOldSizesInUse: when the window server still holds every
// buffer in an old size, as it can during a resize, the next frame gets a
// buffer of its own size. It got one of the old ones and panicked with
// "pixel buffer too small for surface", in the middle of a resize.
func TestFramebufferOldSizesInUse(t *testing.T) {
	if err := darwin.Load(); err != nil {
		t.Skip(err)
	}
	cw := &cocoaWindow{w: &Window{width: 400, height: 300, scale: 1}}
	defer func() {
		for _, s := range cw.surfaces {
			s.Release()
		}
	}()
	hold := func(s *darwin.Surface) {
		use := darwin.Func("IOSurfaceIncrementUseCount")
		if use == 0 {
			t.Fatal("no IOSurfaceIncrementUseCount")
		}
		ffi.Call(use, s.Ref)
	}
	for i := range 3 {
		s, err := darwin.NewSurface(390+i, 290+i)
		if err != nil {
			t.Fatal(err)
		}
		cw.surfaces = append(cw.surfaces, s)
		hold(s)
	}
	// Three frames at the new size, all held too, are still the limit.
	seen := map[*darwin.Surface]bool{}
	for range 5 {
		fb, err := cw.framebuffer()
		if err != nil {
			t.Fatal(err)
		}
		if fb.W != 400 || fb.H != 300 || len(fb.Pix) < fb.Stride*fb.H {
			t.Fatalf("got a %dx%d buffer of %d bytes, want 400x300", fb.W, fb.H, len(fb.Pix))
		}
		s := cw.cur
		s.Unlock()
		cw.cur, cw.curView, cw.shown = nil, nil, s
		if !seen[s] {
			seen[s] = true
			hold(s)
		}
	}
	if len(seen) > 3 {
		t.Errorf("%d buffers of one size, want 3 at most", len(seen))
	}
}
