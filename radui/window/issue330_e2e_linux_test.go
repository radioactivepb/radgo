//go:build linux

package window

import (
	"math"
	"testing"
	"time"
)

// #330 under a real compositor, without drawing: a window asked for
// 32768 by 32768 (the size a saved StateKeeper state allowed) with
// limits past int32 is capped, and the compositor keeps the connection.
// It does not call Framebuffer, so it never allocates the 1 GiB buffer
// the capped size would take (the issue's probe was OOM-killed).
//
// RADUI_E2E=1 WAYLAND_DISPLAY=... go test -run Issue330 ./window/
func TestIssue330BigOptionsWayland(t *testing.T) {
	needWaylandE2E(t, "weston headless or sway")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "big", Width: 32768, Height: 32768,
		MinWidth: 100, MinHeight: 100, MaxWidth: math.MaxInt32, MaxHeight: math.MaxInt32})
	if err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(300 * time.Millisecond) {
	}
	if a.Err() != nil {
		t.Fatalf("the connection died: %v", a.Err())
	}
	fw, fh := w.FramebufferSize()
	t.Logf("size %dx%d, framebuffer %dx%d, scale %v", w.width, w.height, fw, fh, w.scale)
	if fw > maxDeviceSide || fh > maxDeviceSide {
		t.Errorf("framebuffer %dx%d is over %d", fw, fh, maxDeviceSide)
	}
	ww := w.be.(*wlWindow)
	_, _, _, _, bw, bh := ww.bufferLayout()
	if _, err := shmSize(bw, bh); err != nil {
		t.Errorf("buffer %dx%d: %v", bw, bh, err)
	}
}
