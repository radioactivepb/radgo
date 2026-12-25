package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// A translucent window shows what is behind it before its first frame,
// not the white Windows starts a window with (#507). It reads the screen,
// over a window of its own.
func TestTranslucentBeforeFirstFrameWindows(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to cover the screen and read it")
	}
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	poll := func() {
		for end := time.Now().Add(time.Second); time.Now().Before(end); {
			for range a.PollTimeout(50 * time.Millisecond) {
			}
		}
	}
	open := func(translucent bool) *Window {
		w, err := a.NewWindow(Options{Title: t.Name(), Maximized: true, Translucent: translucent})
		if err != nil {
			t.Fatal(err)
		}
		w.SetKeepAbove(true)
		poll()
		return w
	}
	present := func(w *Window, c gfx.Color) {
		w.Framebuffer().Clear(c)
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
		poll()
	}
	getPixel := win32.NewDLL("gdi32.dll").Proc("GetPixel")
	var at win32.Point
	screen := func() uint32 { // 0x00BBGGRR
		dc := win32.GetDC(0)
		defer win32.ReleaseDC(0, dc)
		c, _, _ := getPixel.Call(uintptr(dc), uintptr(at.X), uintptr(at.Y))
		return uint32(c)
	}

	const magenta = 0xff00ff
	back := open(false)
	bw, bh := back.FramebufferSize()
	at = win32.ClientToScreen(back.be.(winWin).ww.hwnd, win32.Point{X: int32(bw / 2), Y: int32(bh / 2)})
	present(back, gfx.RGB(255, 0, 255))
	if c := screen(); c != magenta {
		t.Skipf("the screen cannot be read: %06x where a magenta window is", c)
	}
	w := open(true)
	before := screen()
	present(w, gfx.Transparent)
	if c := screen(); c != magenta {
		t.Skipf("this desktop shows no see-through windows: %06x", c)
	}
	if before != magenta {
		t.Errorf("before its first frame the window shows %06x, not what is behind it", before)
	}
}
