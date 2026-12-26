//go:build linux

package window

import (
	"os/exec"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestLayerE2E puts a panel and a launcher on a real compositor: headless sway
// or KWin, with RADUI_E2E=1.
func TestLayerE2E(t *testing.T) {
	needWaylandE2E(t, "headless sway or KWin")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	if !a.be.(*wlBackend).hasLayers() {
		t.Skip("the compositor has no layer-shell")
	}
	ms, err := a.Monitors()
	if err != nil || len(ms) == 0 {
		t.Fatalf("monitors: %v, %v", ms, err)
	}
	sw, sh := int(ms[0].Bounds.W), int(ms[0].Bounds.H)
	// Headless sway has a keyboard only when a test plugs one in.
	keyboard := a.be.(*wlBackend).keyboard != nil
	t.Logf("screen %dx%d, keyboard %v", sw, sh, keyboard)
	is := func(img *gfx.Surface, x, y int, r, g, b uint32) bool {
		pr, pg, pb, _ := img.At(x, y).RGBA()
		return pr>>8 == r && pg>>8 == g && pb>>8 == b
	}
	var evs []Event
	settle := func(ws ...*Window) {
		for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				evs = append(evs, e)
			}
			for _, w := range ws {
				if w.NeedsFrame() && !w.FramePending() {
					c := gfx.RGBA(0, 0, 255, 255)
					if w.Parent() != nil {
						c = gfx.RGBA(0, 255, 0, 255)
					} else if w.layer != nil && w.layer.Layer == LayerOverlay {
						c = gfx.RGBA(0, 0, 0, 0)
					}
					w.Framebuffer().Clear(c)
					w.Present()
				}
			}
		}
		if a.Err() != nil {
			t.Fatal(a.Err())
		}
	}
	panel, err := a.NewWindow(Options{Height: 30, Layer: &LayerOptions{Anchor: LayerEdgeTop | LayerEdgeLeft | LayerEdgeRight, ExclusiveZone: 30, Namespace: "panel"}})
	if err != nil {
		t.Fatal(err)
	}
	settle(panel)
	if w, h := panel.Size(); w != sw || h != 30 {
		t.Errorf("panel %dx%d on a screen of %dx%d", w, h, sw, sh)
	}
	if panel.Focused() {
		t.Error("the panel has the focus")
	}
	// Zone 0 keeps clear of the panel, -1 does not.
	for _, c := range []struct{ zone, h int }{{0, sh - 30}, {-1, sh}} {
		l, err := a.NewWindow(Options{Layer: &LayerOptions{Layer: LayerOverlay, Anchor: layerAll, ExclusiveZone: c.zone, Keyboard: LayerKeyboardExclusive}, Translucent: true})
		if err != nil {
			t.Fatal(err)
		}
		settle(panel, l)
		if w, h := l.Size(); w != sw || h != c.h {
			t.Errorf("zone %d: %dx%d, want %dx%d", c.zone, w, h, sw, c.h)
		}
		if l.Focused() != keyboard {
			t.Errorf("zone %d: focus %v", c.zone, l.Focused())
		}
		p, err := l.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 100, Y: 100, W: 10, H: 10}, Width: 60, Height: 40})
		if err != nil {
			t.Fatal(err)
		}
		settle(panel, l, p)
		if x, y := p.Position(); x != 100 || y != 110 {
			t.Errorf("popup at %d,%d, want 100,110", x, y)
		}
		if s, err := wltest.NewScreen(); err == nil {
			img, err := s.Capture()
			s.Close()
			if err != nil {
				t.Fatal(err)
			}
			// The panel shows through the clear overlay.
			if !is(img, 5, 5, 0, 0, 255) {
				t.Errorf("the panel's pixel is %v", img.At(5, 5))
			}
			s := ms[0].Scale
			if x, y := int(110*s), int(float64(sh-c.h+120)*s); !is(img, x, y, 0, 255, 0) {
				t.Errorf("the popup's pixel is %v", img.At(x, y))
			}
		} else {
			t.Logf("no screen capture: %v", err)
		}
		// A submenu, with the menu under it drawn again.
		sub, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 130, Y: 115, W: 30, H: 10}, Side: PopupRight, Width: 60, Height: 40})
		if err != nil {
			t.Fatal(err)
		}
		settle(panel, l, p, sub)
		p.wantFrame()
		settle(panel, l, p, sub)
		if x, y := sub.Position(); x != 160 || y != 115 || len(closes(evs)) != 0 {
			t.Errorf("submenu at %d,%d, want 160,115; %d CloseEvents", x, y, len(closes(evs)))
		}
		sub.Close()
		p.Close()
		l.Hide()
		settle(panel, l)
		// With no other window to focus, sway says so only on Show, also for
		// an ordinary window.
		if l.Focused() && !wltest.IsSway() {
			t.Error("focused while hidden")
		}
		l.Show()
		settle(panel, l)
		if l.Focused() != keyboard {
			t.Errorf("focus %v after Show", l.Focused())
		}
		l.Close()
		settle(panel)
	}
	l, err := a.NewWindow(Options{Layer: &LayerOptions{Layer: LayerOverlay, Anchor: layerAll, ExclusiveZone: -1, Keyboard: LayerKeyboardExclusive}, Translucent: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		l.Hide()
		l.Show()
		if i%5 == 0 { // the others are hidden before their first frame
			settle(panel, l)
		}
	}
	settle(panel, l)
	if w, h := l.Size(); w != sw || h != sh || l.Focused() != keyboard {
		t.Errorf("after 50 times Hide and Show: %dx%d, focus %v", w, h, l.Focused())
	}
	if n := len(closes(evs)); n != 0 {
		t.Errorf("%d CloseEvents", n)
	}

	// Without a monitor. Only sway can turn it off from here.
	sock, err := wltest.SwaySocket()
	if err != nil {
		t.Logf("not tried without a monitor: %v", err)
		return
	}
	output := func(to string) {
		if out, err := exec.Command("swaymsg", "-s", sock, "output * "+to).CombinedOutput(); err != nil {
			t.Fatalf("swaymsg: %v: %s", err, out)
		}
	}
	t.Cleanup(func() { exec.Command("swaymsg", "-s", sock, "output * enable").Run() })
	output("disable")
	settle(panel, l)
	if l.Visible() || panel.Visible() || len(closes(evs)) != 2 {
		t.Errorf("without a monitor: visible %v and %v, %d CloseEvents", l.Visible(), panel.Visible(), len(closes(evs)))
	}
	l.Show()
	settle(panel, l)
	if l.Visible() || len(closes(evs)) != 3 {
		t.Errorf("Show without a monitor: visible %v, %d CloseEvents", l.Visible(), len(closes(evs)))
	}
	output("enable")
	settle()
	l.Show()
	settle(l)
	if w, h := l.Size(); !l.Visible() || w != sw || h != sh {
		t.Errorf("Show with the monitor back: visible %v, %dx%d", l.Visible(), w, h)
	}
}
