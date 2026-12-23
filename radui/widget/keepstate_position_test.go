package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// keepStatePosMonitors are two monitors side by side: DP-1 with a 30
// pixel panel on top, HDMI-1 to its right.
func keepStatePosMonitors() []window.Monitor {
	return []window.Monitor{
		{Name: "DP-1", Bounds: gfx.Rect{W: 1920, H: 1080}, WorkArea: gfx.Rect{Y: 30, W: 1920, H: 1050}, Scale: 1, Primary: true},
		{Name: "HDMI-1", Bounds: gfx.Rect{X: 1920, W: 1280, H: 1024}, WorkArea: gfx.Rect{X: 1920, W: 1280, H: 1024}, Scale: 1},
	}
}

// keepStatePosAttach attaches a keeper of saved to fw with the monitors ms.
func keepStatePosAttach(t *testing.T, saved SavedWindow, fw *keepFakeWindow, ms []window.Monitor) (*StateKeeper, *Root) {
	t.Helper()
	r, _ := newTestRoot(t, 200, 100, nil)
	k := NewStateKeeper(SavedState{Window: saved})
	k.monitors = func() []window.Monitor { return ms }
	k.attachWindow(r, fw)
	return k, r
}

func TestKeepStatePositionRestore(t *testing.T) {
	ms := keepStatePosMonitors()
	fw := &keepFakeWindow{w: 640, h: 480, posOK: true, x: 50, y: 50, mon: ms[0], monOK: true}
	saved := SavedWindow{Width: 800, Height: 600, Positioned: true, X: 2000, Y: 100, Monitor: "HDMI-1"}
	k, _ := keepStatePosAttach(t, saved, fw, ms)
	if fw.x != 2000 || fw.y != 100 || fw.sets != 1 {
		t.Fatalf("moved to %d, %d (%d sets), want 2000, 100", fw.x, fw.y, fw.sets)
	}
	if fw.setOn.Name != "HDMI-1" {
		t.Errorf("moved on monitor %q, want HDMI-1", fw.setOn.Name)
	}
	fw.mon = ms[1]
	if got := k.State().Window; got != saved {
		t.Errorf("State %+v, want %+v", got, saved)
	}
	// A move sends no event; State reads the position it finds.
	fw.x, fw.y = 2100, 200
	if got := k.State().Window; got.X != 2100 || got.Y != 200 || got.Monitor != "HDMI-1" {
		t.Errorf("after a move: %+v", got)
	}
}

func TestKeepStatePositionClamped(t *testing.T) {
	ms := keepStatePosMonitors()
	// HDMI-1 has since become a smaller monitor at the same place.
	ms[1].Bounds.W, ms[1].Bounds.H = 800, 600
	ms[1].WorkArea = ms[1].Bounds
	for _, c := range []struct {
		name   string
		saved  SavedWindow
		wx, wy int
	}{
		{"named monitor shrank", SavedWindow{Width: 640, Height: 480, Positioned: true, X: 2500, Y: 500, Monitor: "HDMI-1"}, 1920 + 800 - 640, 600 - 480},
		{"under the panel", SavedWindow{Width: 640, Height: 480, Positioned: true, X: 100, Y: 0, Monitor: "DP-1"}, 100, 30},
		{"unknown name, on DP-1", SavedWindow{Width: 640, Height: 480, Positioned: true, X: -100, Y: 200, Monitor: "gone"}, 0, 200},
		{"no name, mostly on HDMI-1", SavedWindow{Width: 640, Height: 480, Positioned: true, X: 1800, Y: 50}, 1920, 50},
		{"larger than the monitor", SavedWindow{Width: 1000, Height: 700, Positioned: true, X: 2000, Y: 10, Monitor: "HDMI-1"}, 1920, 0},
	} {
		fw := &keepFakeWindow{w: 640, h: 480, posOK: true}
		keepStatePosAttach(t, c.saved, fw, ms)
		if fw.sets != 1 || fw.x != c.wx || fw.y != c.wy {
			t.Errorf("%s: moved to %d, %d (%d sets), want %d, %d", c.name, fw.x, fw.y, fw.sets, c.wx, c.wy)
		}
	}
}

func TestKeepStatePositionDropped(t *testing.T) {
	ms := keepStatePosMonitors()
	for _, c := range []struct {
		name  string
		saved SavedWindow
		ms    []window.Monitor
	}{
		{"not positioned", SavedWindow{X: 100, Y: 100}, ms},
		{"monitor gone, off every monitor", SavedWindow{Positioned: true, X: 5000, Y: 100, Monitor: "HDMI-2"}, ms},
		{"no monitors known", SavedWindow{Positioned: true, X: 100, Y: 100}, nil},
		{"x too large", SavedWindow{Positioned: true, X: MaxSavedWindowPos + 1, Monitor: "DP-1"}, ms},
		{"y too small", SavedWindow{Positioned: true, Y: -MaxSavedWindowPos - 1, Monitor: "DP-1"}, ms},
		{"monitor name too long", SavedWindow{Positioned: true, X: 100, Y: 100, Monitor: strings.Repeat("x", MaxSavedMonitorName+1)}, ms},
	} {
		fw := &keepFakeWindow{w: 640, h: 480, posOK: true, x: 7, y: 8}
		keepStatePosAttach(t, c.saved, fw, c.ms)
		if fw.sets != 0 {
			t.Errorf("%s: moved to %d, %d", c.name, fw.x, fw.y)
		}
	}
}

// TestKeepStatePositionWayland: the window cannot be placed or tell its
// position, so nothing is moved and nothing about the position saved.
func TestKeepStatePositionWayland(t *testing.T) {
	ms := keepStatePosMonitors()
	fw := &keepFakeWindow{w: 640, h: 480, mon: ms[0], monOK: true}
	k, _ := keepStatePosAttach(t, SavedWindow{Width: 640, Height: 480, Positioned: true, X: 100, Y: 100, Monitor: "DP-1"}, fw, ms)
	if got := k.State().Window; got != (SavedWindow{Width: 640, Height: 480}) {
		t.Errorf("State %+v", got)
	}
}

// TestKeepStatePositionMaximized: the saved position is restored before
// maximizing, and the window keeps its normal position while maximized,
// also when the resize comes before the state.
func TestKeepStatePositionMaximized(t *testing.T) {
	ms := keepStatePosMonitors()
	fw := &keepFakeWindow{w: 800, h: 600, posOK: true, mon: ms[1], monOK: true}
	saved := SavedWindow{Width: 800, Height: 600, Maximized: true, Positioned: true, X: 2000, Y: 100, Monitor: "HDMI-1"}
	k, r := keepStatePosAttach(t, saved, fw, ms)
	if fw.x != 2000 || !fw.state.Maximized {
		t.Fatalf("at %d, %d, state %+v", fw.x, fw.y, fw.state)
	}
	// While maximized the window sits at the monitor's corner.
	fw.x, fw.y, fw.w, fw.h = 1920, 0, 1280, 1024
	r.Handle(window.ResizeEvent{Width: 1280, Height: 1024})
	if got := k.State().Window; got != saved {
		t.Errorf("maximized: %+v, want %+v", got, saved)
	}

	// Restored, moved, then maximized with the resize first.
	fw.state = window.WindowState{}
	fw.x, fw.y, fw.w, fw.h = 2100, 150, 800, 600
	r.Handle(window.StateEvent{State: fw.state})
	r.Handle(window.ResizeEvent{Width: 800, Height: 600})
	fw.x, fw.y, fw.w, fw.h = 1920, 0, 1280, 1024
	r.Handle(window.ResizeEvent{Width: 1280, Height: 1024})
	fw.state.Maximized = true
	r.Handle(window.StateEvent{State: fw.state})
	want := SavedWindow{Width: 800, Height: 600, Maximized: true, Positioned: true, X: 2100, Y: 150, Monitor: "HDMI-1"}
	if got := k.State().Window; got != want {
		t.Errorf("resize before state: %+v, want %+v", got, want)
	}
}

// On Windows the logical rectangles of monitors with different scales
// can overlap: here HDMI-1 (scale 2, from device pixel 1920) starts at
// logical x 960, inside DP-1. The keeper names the saved monitor when it
// moves the window, so the backend converts with that monitor's scale.
func TestKeepStatePositionMixedScaleNamesMonitor(t *testing.T) {
	ms := []window.Monitor{
		{Name: "DP-1", Bounds: gfx.Rect{W: 1920, H: 1080}, WorkArea: gfx.Rect{W: 1920, H: 1040}, Scale: 1, Primary: true},
		{Name: "HDMI-1", Bounds: gfx.Rect{X: 960, W: 1280, H: 720}, WorkArea: gfx.Rect{X: 960, W: 1280, H: 700}, Scale: 2},
	}
	fw := &keepFakeWindow{w: 640, h: 480, posOK: true, mon: ms[0], monOK: true}
	keepStatePosAttach(t, SavedWindow{Width: 640, Height: 480, Positioned: true, X: 1000, Y: 100, Monitor: "HDMI-1"}, fw, ms)
	if fw.x != 1000 || fw.y != 100 || fw.setOn.Name != "HDMI-1" || fw.setOn.Scale != 2 {
		t.Errorf("moved to %d, %d on %q (scale %v), want 1000, 100 on HDMI-1 (scale 2)", fw.x, fw.y, fw.setOn.Name, fw.setOn.Scale)
	}
}

// A frame whose top left lies just outside the work area, as Windows'
// invisible resize border puts a window snapped to the edge, is restored
// where it was rather than shifted by the border; further out it is
// clamped.
func TestKeepStatePositionFrameBorderKept(t *testing.T) {
	ms := keepStatePosMonitors()
	for _, c := range []struct {
		x, y, wx, wy int
	}{
		{-7, 23, -7, 23},
		{-8, 22, -8, 22},
		{-40, 0, 0, 30},
		{-9, 21, 0, 30},
	} {
		fw := &keepFakeWindow{w: 640, h: 480, posOK: true}
		keepStatePosAttach(t, SavedWindow{Width: 640, Height: 480, Positioned: true, X: c.x, Y: c.y, Monitor: "DP-1"}, fw, ms)
		if fw.x != c.wx || fw.y != c.wy {
			t.Errorf("saved %d, %d: moved to %d, %d, want %d, %d", c.x, c.y, fw.x, fw.y, c.wx, c.wy)
		}
	}
}
