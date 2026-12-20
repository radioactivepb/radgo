//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A popup asked for larger than the monitor is cut to it, as on macOS
// and Wayland, so a long menu scrolls instead of running off screen
// (#160, #56).
func TestX11PopupLargerThanMonitorE2E(t *testing.T) {
	needX11E2E(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(50 * time.Millisecond) {
	}
	mon := monitorRect(xb.monitors[0])
	const margin = 4
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 50, H: 20}, Side: PopupBelow,
		Width: 20000, Height: 30000, Margin: margin})
	if err != nil {
		t.Fatal(err)
	}
	pw, ph := p.Size()
	cw, ch := pw-2*margin, ph-2*margin
	if float64(cw) > mon.W/xb.scale || float64(ch) > mon.H/xb.scale {
		t.Errorf("popup content %dx%d is larger than the %vx%v monitor", cw, ch, mon.W, mon.H)
	}
	if cw < 1 || ch < 1 {
		t.Errorf("popup content %dx%d is empty", cw, ch)
	}
	// A popup that fits keeps its size.
	p2, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 50, H: 20}, Side: PopupBelow,
		Width: 120, Height: 90, Margin: margin})
	if err != nil {
		t.Fatal(err)
	}
	if pw, ph := p2.Size(); pw != 120+2*margin || ph != 90+2*margin {
		t.Errorf("a popup that fits was resized to %dx%d", pw, ph)
	}
}
