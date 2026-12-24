//go:build windows

package window

import (
	"image"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// DWM shows a plain colour in place of acrylic behind an inactive window.
const fxBlurNeedsFocus = true

func fxContentOnScreen(w *Window) image.Rectangle {
	h := w.be.(winWin).ww.hwnd
	p := win32.ClientToScreen(h, win32.Point{})
	fw, fh := w.FramebufferSize()
	return image.Rect(int(p.X), int(p.Y), int(p.X)+fw, int(p.Y)+fh)
}

// fxExtra shows a blurred window with a custom title bar in another way: with
// the frame over the whole client area, DWM may draw its own caption buttons
// at the top right, under the app's. With a frame that comes only from
// below it may not. It is a look, for the picture; nothing depends on it.
func fxExtra(t *testing.T, w *Window, look func(string)) {
	h := w.be.(winWin).ww.hwnd
	if err := win32.DwmExtendFrameIntoClientArea(h, win32.Margins{Bottom: 1 << 13}); err != nil {
		t.Log(err)
		return
	}
	look("blurred, frame from below only")
	_ = win32.DwmExtendFrameIntoClientArea(h, allClient)
}

func fxCheckSettings(t *testing.T, w *Window, translucent, blur bool) {
	t.Helper()
	if got := w.be.(winWin).ww.fx; got.translucent != translucent || blur && !got.blur {
		t.Errorf("the window has %+v, want translucent %v, blur %v", got, translucent, blur)
	}
}

// The effects follow the frames: Options.Translucent with the first one, a
// change with the next, and each change asks for just one.
func TestEffectsWindowsApplied(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 200, Height: 100, Translucent: true})
	if err != nil {
		t.Fatal(err)
	}
	fxDrawFront(w, 0)
	h := w.be.(winWin)
	if !h.ww.fx.translucent || h.ww.fx.blur {
		t.Fatalf("a window opened Translucent has %+v", h.ww.fx)
	}
	if n := w.NeedsFrame(); n {
		t.Error("the frame that applied it asks for another")
	}
	w.SetBlur(true)
	if !w.NeedsFrame() {
		t.Error("SetBlur asks for no frame")
	}
	fxDrawFront(w, 0)
	if !h.ww.fx.blur {
		t.Error("the frame did not take the blur along")
	}
	w.SetTranslucent(false)
	fxDrawFront(w, 255)
	if h.ww.fx != (winEffects{}) {
		t.Errorf("after SetTranslucent(false): %+v", h.ww.fx)
	}
}
