//go:build unix && !darwin

package screenshot

import (
	"context"
	"image"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// TestXvfbE2E draws a pattern into a window on a real X server and reads
// it back with Area, Window and Screen. Run it against Xvfb with
// RADLIB_SCREENSHOT_X11 set to the display, for example ":99".
func TestXvfbE2E(t *testing.T) {
	disp := os.Getenv("RADLIB_SCREENSHOT_X11")
	if disp == "" {
		t.Skip("set RADLIB_SCREENSHOT_X11 to an Xvfb display")
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", disp)
	c, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := c.Screen()
	if s.RootDepth != 24 {
		t.Skipf("root depth %d", s.RootDepth)
	}
	const wx, wy, ww, wh = 40, 30, 20, 10
	win, _ := c.NewID()
	if err := c.CreateWindow(win, s.Root, wx, wy, ww, wh, 0, 0, x11.Values{{Bit: x11.CWOverrideRedirect, Val: 1}}); err != nil {
		t.Fatal(err)
	}
	defer c.DestroyWindow(win)
	if err := c.MapWindow(win); err != nil {
		t.Fatal(err)
	}
	gc, _ := c.NewID()
	if err := c.CreateGC(gc, win); err != nil {
		t.Fatal(err)
	}
	defer c.FreeGC(gc)
	stride, _, ok := c.ImageStride(24, ww)
	if !ok {
		t.Skip("no depth-24 pixmap format")
	}
	// Pixel x, y is red x*10, green y*20, blue 0x55.
	px := make([]byte, stride*wh)
	for y := range wh {
		for x := range ww {
			o := y*stride + 4*x
			px[o], px[o+1], px[o+2] = 0x55, byte(y*20), byte(x*10)
		}
	}
	check := func(what string, img *image.RGBA, dx, dy int) bool {
		for y := range wh {
			for x := range ww {
				c := img.RGBAAt(x+dx, y+dy)
				if c.R != byte(x*10) || c.G != byte(y*20) || c.B != 0x55 || c.A != 255 {
					t.Logf("%s: pixel %d,%d = %v", what, x, y, c)
					return false
				}
			}
		}
		return true
	}
	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := c.PutImage(win, gc, ww, wh, 0, 0, 24, px); err != nil {
			t.Fatal(err)
		}
		if err := c.Sync(); err != nil {
			t.Fatal(err)
		}
		shot, err := Window(ctx, uintptr(win), nil)
		if err == nil && check("Window", shot.Image, 0, 0) {
			if shot.Bounds != image.Rect(wx, wy, wx+ww, wy+wh) {
				t.Errorf("Window Bounds = %v", shot.Bounds)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the window never showed its pixels: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	shot, err := Area(ctx, image.Rect(wx-5, wy-5, wx+ww+5, wy+wh+5), nil)
	if err != nil || !check("Area", shot.Image, 5, 5) {
		t.Errorf("Area: %v", err)
	}
	shot, err = Screen(ctx, nil)
	if err != nil || !check("Screen", shot.Image, wx, wy) {
		t.Errorf("Screen: %v", err)
	}
	ms, err := Monitors(ctx)
	if err != nil || len(ms) == 0 {
		t.Errorf("Monitors = %v, %v", ms, err)
	}
	t.Logf("monitors: %+v", ms)
	if err := c.UnmapWindow(win); err == nil {
		c.Sync()
		if _, err := Window(ctx, uintptr(win), nil); err == nil {
			t.Error("unmapped window captured")
		}
	}
}
