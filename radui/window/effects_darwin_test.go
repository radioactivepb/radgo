//go:build darwin

package window

import (
	"image"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

const (
	fxBlurNeedsFocus = false // NSVisualEffectStateActive
	fxPause          = 300 * time.Millisecond
)

func fxActive(w *Window) bool { return w.Focused() }

func fxClick(*testing.T, *Window) {}

// fxContentOnScreen is the content in points, from the top left of the
// primary screen.
func fxContentOnScreen(w *Window) image.Rectangle {
	cw := w.be.(*cocoaWindow)
	r := cw.win.SendRect("convertRectToScreen:", cw.view.SendRect("convertRect:toView:", cw.view.SendRect("bounds"), darwin.ID(0)))
	first := darwin.Class("NSScreen").Send("screens").Send("firstObject").SendRect("frame")
	x, y := int(math.Round(r.Origin.X)), int(math.Round(first.Size.H-r.Origin.Y-r.Size.H))
	return image.Rect(x, y, x+int(r.Size.W), y+int(r.Size.H))
}

// fxCheckSettings checks what can be seen without looking at the screen.
func fxCheckSettings(t *testing.T, w *Window, translucent, blur bool) {
	t.Helper()
	// With Reduce transparency on, as on GitHub's Macs, SetBlur returns
	// false, but the effect is there and macOS draws it as a plain colour.
	blur = blur || w.translucent && w.blur
	cw := w.be.(*cocoaWindow)
	if cw.win.SendBool("isOpaque") == translucent {
		t.Errorf("isOpaque is %v", translucent)
	}
	if got, want := cw.win.SendBool("hasShadow"), !translucent || blur; got != want {
		t.Errorf("hasShadow is %v, want %v", got, want)
	}
	if cw.win.Send("firstResponder") != cw.view {
		t.Error("the app's view is not the first responder")
	}
	if cw.win.Send("contentView").SendRect("bounds").Size != cw.view.SendRect("frame").Size {
		t.Error("the app's view does not fill the content")
	}
	if cw.view.Send("layer") != cw.layer || cw.layer.Send("contents") == 0 {
		t.Error("the layer that is shown is not the view's, or is empty")
	}
	e := cw.fx.effect
	if e == 0 {
		if blur {
			t.Error("no effect view")
		}
		return
	}
	if e.SendBool("isHidden") == blur {
		t.Errorf("the effect view's isHidden is %v", blur)
	}
	subs := cw.win.Send("contentView").Send("subviews")
	if subs.Send("firstObject") != e || subs.Send("lastObject") != cw.view {
		t.Error("the effect view is not under the app's view")
	}
}

// After the first blur a click in the middle still comes to the app, and a
// new size still reaches its view.
func TestEffectsCocoaViewE2E(t *testing.T) {
	needE2E(t)
	onMain(func() { effectsCocoaView(t) })
}

func effectsCocoaView(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 300, Height: 200, Translucent: true})
	if err != nil {
		t.Error(err)
		return
	}
	w.SetBlur(true)
	fxDrawFront(w, 0)
	pump(a, fxPause)
	fxCheckSettings(t, w, true, true)
	cw := w.be.(*cocoaWindow)
	p := cw.view.SendPoint("convertPoint:toView:", darwin.Point{X: 150, Y: 100}, darwin.ID(0))
	frame := cw.win.Send("contentView").Send("superview")
	if hit := frame.Send("hitTest:", p); hit != cw.view {
		t.Errorf("a click in the middle goes to a %s", hit.Send("className").GoString())
	}
	if err := w.SetSize(420, 260); err != nil {
		t.Error(err)
		return
	}
	fxDrawFront(w, 0)
	pump(a, fxPause)
	if x, y := w.Size(); x != 420 || y != 260 {
		t.Errorf("after SetSize the content is %dx%d", x, y)
	}
	fxCheckSettings(t, w, true, true)
}
