//go:build windows

package window

import (
	"image"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// DWM shows a plain colour in place of acrylic behind an inactive window.
const fxBlurNeedsFocus = true

// fxActive reports whether w is the active window of the desktop, not just of
// this process.
func fxActive(w *Window) bool { return win32.GetForegroundWindow() == w.be.(winWin).ww.hwnd }

// fxClick clicks on the panel of w: Windows lets a program that is in the
// background not activate its own windows, but the user can.
func fxClick(t *testing.T, w *Window) {
	testutil.NeedMouse(t)
	r := fxContentOnScreen(w)
	x, y := float64(r.Min.X+r.Dx()/10), float64(r.Min.Y+r.Dy()/2)
	for _, typ := range []testutil.MouseType{testutil.MouseMove, testutil.MouseDown, testutil.MouseUp} {
		testutil.PostMouse(typ, x, y)
	}
}

func fxContentOnScreen(w *Window) image.Rectangle {
	h := w.be.(winWin).ww.hwnd
	p := win32.ClientToScreen(h, win32.Point{})
	fw, fh := w.FramebufferSize()
	return image.Rect(int(p.X), int(p.Y), int(p.X)+fw, int(p.Y)+fh)
}

func fxCheckSettings(t *testing.T, w *Window, translucent, blur bool) {
	t.Helper()
	if got := w.be.(winWin).ww.fx; got.translucent != translucent || blur && !got.blur {
		t.Errorf("the window has %+v, want translucent %v, blur %v", got, translucent, blur)
	}
}

// Options.Translucent is in effect before the first frame (#507). Later
// effects follow the frames: a change with the next, and each change asks
// for just one.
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
	h := w.be.(winWin)
	if !h.ww.fx.translucent {
		t.Errorf("before its first frame a window opened Translucent has %+v", h.ww.fx)
	}
	fxDrawFront(w, 0)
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
	// Without a title bar DWM must not draw its caption buttons.
	for _, on := range []bool{false, true} {
		w.SetDecorated(on)
		fxDrawFront(w, 0)
		if h.ww.fx.noTitle == on || h.ww.fx.blurMargins().Top == 0 == on {
			t.Errorf("decorations %v: %+v, margins %+v", on, h.ww.fx, h.ww.fx.blurMargins())
		}
	}
	w.SetTranslucent(false)
	fxDrawFront(w, 255)
	if h.ww.fx != (winEffects{}) {
		t.Errorf("after SetTranslucent(false): %+v", h.ww.fx)
	}
}
