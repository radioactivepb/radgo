//go:build linux

package window

import (
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
)

// TestX11MonitorE2E checks monitor tracking and frame pacing against
// Xvfb: the pacing follows the refresh rate of the CRTC's mode (60 Hz
// for Xvfb's own mode, which has no timings, then a 75 Hz mode the test
// sets), and with the screen split into two RandR 1.5 monitors
// (RRSetMonitor) the window's monitor follows it as it moves. It first
// removes what a killed run may have left on the server, and the mode it
// sets has the CRTC's size, so a leak changes only the refresh rate. It
// holds x11.LockE2E throughout, so it can run in parallel with
// internal/x11's TestRandRE2E on one server.
func TestX11MonitorE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	// Released last: internal/x11's TestRandRE2E changes the same CRTC.
	release, err := x11.LockE2E(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctl.Close() }) // after the cleanups below
	// Xwayland reports the compositor's outputs as modes with timings
	// (59.9 Hz, say) and lets no client change them.
	if x, err := ctl.QueryExtension("XWAYLAND"); err == nil && x.Present {
		t.Skip("Xwayland: the test needs modes it can set, as on Xvfb or Xephyr")
	}
	rr, err := ctl.NewRandR()
	if err != nil {
		t.Skipf("no RandR 1.2: %v", err)
	}
	if err := rr.RemoveE2ELeftovers(); err != nil {
		t.Fatalf("removing a killed run's leftovers: %v", err)
	}
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	if xb.rr == nil {
		t.Fatal("backend found no RandR")
	}
	w, err := a.NewWindow(Options{Title: "radui monitors", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*x11Window)
	pump := func() {
		for range a.PollTimeout(20 * time.Millisecond) {
		}
	}
	waitUntil := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); !ok(); pump() {
			if time.Now().After(end) {
				t.Fatalf("%s: monitors %+v, window on %+v at %d,%d", what, xb.monitors, ww.mon, ww.rootX, ww.rootY)
			}
		}
	}
	// pacing presents a frame and checks that the window is paced at
	// hz.
	pacing := func(hz float64) {
		t.Helper()
		want := time.Duration(math.Round(float64(time.Second) / hz))
		if got := ww.frameInterval(); got != want {
			t.Fatalf("frame interval %v, want %v (%v Hz)", got, want, hz)
		}
		waitUntil("frame ready", func() bool { return !w.FramePending() })
		w.Framebuffer().Clear(gfx.RGB(0, 128, 0))
		before := time.Now()
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
		after := time.Now()
		if ww.readyAt.Before(before.Add(want)) || ww.readyAt.After(after.Add(want)) {
			t.Fatalf("next frame %v after the present, want %v", ww.readyAt.Sub(before), want)
		}
		waitUntil("frame paced out", func() bool { return !w.FramePending() })
	}
	ms, err := rr.Monitors()
	if err != nil || len(ms) == 0 {
		t.Fatalf("monitors %+v %v", ms, err)
	}
	if len(xb.monitors) != len(ms) || ww.mon.W == 0 {
		t.Fatalf("backend monitors %+v, window on %+v; server has %+v", xb.monitors, ww.mon, ms)
	}
	start := len(ms)
	pacing(x11DefaultRefresh) // Xvfb's mode has no timings

	// A 75 Hz mode on the CRTC: RRNotify tells the backend.
	outs, hz75, restore, err := rr.SwapCrtcMode(x11.E2EModeWindow, 75)
	if err != nil {
		t.Fatalf("setting a mode with a refresh rate: %v", err)
	}
	t.Cleanup(func() {
		if err := restore(); err != nil {
			t.Errorf("restoring the mode: %v", err)
		}
	})
	waitUntil("75 Hz mode seen", func() bool { return ww.mon.Refresh == hz75 })
	pacing(hz75)

	if rr.Minor < 5 {
		t.Skip("RandR older than 1.5: no RRSetMonitor for a second monitor")
	}
	sw, sh := uint16(xb.rootW), uint16(xb.rootH)
	left, _ := ctl.InternAtom(x11.E2EMonitorLeft, false)
	right, _ := ctl.InternAtom(x11.E2EMonitorRight, false)
	// The left half takes the output, which replaces the automatic
	// monitor; the right half has none, so no refresh rate.
	if err := rr.SetMonitor(x11.Monitor{Name: left, W: sw / 2, H: sh, Outputs: outs}); err != nil {
		t.Skipf("RRSetMonitor: %v", err)
	}
	t.Cleanup(func() { rr.DeleteMonitor(left) })
	if err := rr.SetMonitor(x11.Monitor{Name: right, X: int16(sw / 2), W: sw - sw/2, H: sh}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rr.DeleteMonitor(right) })
	names := func() []uint32 {
		var n []uint32
		for _, m := range xb.monitors {
			n = append(n, m.Name)
		}
		return n
	}
	waitUntil("two monitors", func() bool { n := names(); return slices.Contains(n, left) && slices.Contains(n, right) })

	move := func(x, y int, name uint32, hz float64) {
		t.Helper()
		ctl.ConfigureWindow(ww.id, x11.Values{{Bit: x11.ConfigX, Val: uint32(x)}, {Bit: x11.ConfigY, Val: uint32(y)}})
		ctl.Sync()
		waitUntil("window on its monitor", func() bool { return ww.mon.Name == name && ww.rootX == x && ww.rootY == y })
		pacing(hz)
	}
	half := int(sw / 2)
	move(half+100, 100, right, x11DefaultRefresh)
	move(100, 100, left, hz75)
	move(half-80, 200, right, x11DefaultRefresh) // 80 px on the left, 120 on the right
	move(half-120, 200, left, hz75)
	if r := xb.monitorAt(half+5, 5); r.X != float64(half) || r.W != float64(sw-sw/2) {
		t.Errorf("popup monitor at %d,5: %v", half+5, r)
	}

	// Monitors going away move the window back to the automatic one.
	rr.DeleteMonitor(right)
	rr.DeleteMonitor(left)
	waitUntil("monitors removed", func() bool { return len(xb.monitors) == start && ww.mon.Name != left })
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("X errors: %d, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}
