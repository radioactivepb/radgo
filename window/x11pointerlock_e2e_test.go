//go:build linux

package window

import (
	"image"
	"image/color"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/internal/x11"
)

// TestX11PointerLockE2E locks the pointer against a real X server
// (Xvfb, RADUI_E2E=1 and DISPLAY set), with XInput 2 and with core
// events, moves it with XTEST in relative steps that run past the
// window's edge, and checks that the RelativeMotionEvents add up to the
// motion, that a click is reported where the lock began, and that the
// pointer is put back there when the lock ends.
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11PointerLock ./window
func TestX11PointerLockE2E(t *testing.T) {
	for _, mode := range []string{"xi2", "core"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("RADUI_X11_NOXI2", "")
			if mode == "core" {
				t.Setenv("RADUI_X11_NOXI2", "1")
			}
			pointerLockX11E2E(t)
		})
	}
}

func pointerLockX11E2E(t *testing.T) {
	a, w, ctl, poll := x11E2EWindow(t)
	if x, err := ctl.QueryExtension("XTEST"); err != nil || !x.Present {
		t.Skip("the X server has no XTEST extension to play the user")
	}
	id := uint32(w.Native())
	ctl.FakeInput(x11.EvMotionNotify, 0, 150, 140) // (50, 40) in the window
	ctl.SetInputFocus(id)
	ctl.Sync()
	poll(200 * time.Millisecond)
	if !w.Focused() {
		t.Fatal("the window did not get the focus")
	}
	if !w.LockPointer() {
		t.Fatal("LockPointer = false")
	}
	if !w.PointerLocked() {
		t.Error("PointerLocked = false after LockPointer")
	}
	evs := poll(100 * time.Millisecond)
	if !pointerLockHasEvent(evs, PointerLockEvent{w, true}) {
		t.Errorf("no PointerLockEvent{Locked: true}: %#v", evs)
	}
	// 30 steps of (+12, -7): 360 by -210 pixels, more than the 300 by
	// 200 window, so the pointer would leave it without the warps.
	evs = nil
	for range 30 {
		ctl.FakeInput(x11.EvMotionNotify, 1, 12, -7)
		ctl.Sync()
		evs = append(evs, poll(5*time.Millisecond)...)
	}
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.Sync()
	evs = append(evs, poll(300*time.Millisecond)...)
	var dx, dy float64
	clicks := 0
	for _, e := range evs {
		switch e := e.(type) {
		case RelativeMotionEvent:
			dx, dy = dx+e.DX, dy+e.DY
		case PointerEvent:
			t.Errorf("pointer event while locked: %+v", e)
		case ButtonEvent:
			if e.X != 50 || e.Y != 40 {
				t.Errorf("button at %v,%v while locked, want 50,40 (where the lock began)", e.X, e.Y)
			}
			clicks++
		}
	}
	if dx != 360 || dy != -210 {
		t.Errorf("relative motion adds up to %v,%v, want 360,-210", dx, dy)
	}
	if clicks != 2 {
		t.Errorf("%d button events, want 2", clicks)
	}
	// The same in one burst: the server moves the pointer on while the
	// app's warps are on their way, and nothing may be lost or counted
	// twice. (Motion that would carry the pointer past the screen's
	// edge before a warp is lost: the burst stays on the screen.)
	for range 20 {
		ctl.FakeInput(x11.EvMotionNotify, 1, -9, 11)
	}
	ctl.Sync()
	dx, dy = 0, 0
	for _, e := range poll(300 * time.Millisecond) {
		if r, ok := e.(RelativeMotionEvent); ok {
			dx, dy = dx+r.DX, dy+r.DY
		}
	}
	if dx != -180 || dy != 220 {
		t.Errorf("burst: relative motion adds up to %v,%v, want -180,220", dx, dy)
	}
	w.UnlockPointer()
	evs = poll(100 * time.Millisecond)
	if !pointerLockHasEvent(evs, PointerLockEvent{w, false}) || w.PointerLocked() {
		t.Errorf("no PointerLockEvent{Locked: false} after UnlockPointer: %#v", evs)
	}
	if x, y, _, err := ctl.QueryPointerIn(id); err != nil || x != 50 || y != 40 {
		t.Errorf("pointer at %d,%d after the lock (%v), want 50,40", x, y, err)
	}
	// Motion is ordinary again.
	ctl.FakeInput(x11.EvMotionNotify, 1, 5, 5)
	ctl.Sync()
	evs = poll(100 * time.Millisecond)
	if !pointerLockHasEvent(evs, PointerEvent{w, PointerMove, 55, 45, 0}) {
		t.Errorf("no PointerMove to 55,45 after the lock: %#v", evs)
	}

	// Losing the focus ends the lock.
	if !w.LockPointer() {
		t.Fatal("second LockPointer = false")
	}
	ctl.SetInputFocus(ctl.Screen().Root)
	ctl.Sync()
	evs = poll(200 * time.Millisecond)
	if !pointerLockHasEvent(evs, PointerLockEvent{w, false}) || w.PointerLocked() {
		t.Errorf("the lock did not end with the focus: %#v", evs)
	}
	if w.LockPointer() {
		t.Error("LockPointer = true without the focus")
	}
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}

func pointerLockHasEvent(evs []Event, want Event) bool {
	for _, e := range evs {
		if e == want {
			return true
		}
	}
	return false
}

// TestX11CustomCursorE2E makes a custom cursor against Xvfb and shows
// it, at scale 1 and 2, then releases it; the server must take every
// request.
func TestX11CustomCursorE2E(t *testing.T) {
	a, w, _, poll := x11E2EWindow(t)
	img := image.NewNRGBA(image.Rect(0, 0, 9, 7))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.SetNRGBA(4, 3, color.NRGBA{255, 0, 0, 255})
	c, err := a.NewCursor(img, image.Pt(4, 3))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCursor(c)
	b := a.be.(*x11Backend)
	if err := b.c.Sync(); err != nil {
		t.Fatal(err)
	}
	if b.plock.custom[c].id == 0 {
		t.Fatal("no X cursor made")
	}
	b.setScale(2)
	w.SetCursor(c)
	if err := b.c.Sync(); err != nil {
		t.Fatal(err)
	}
	if cc := b.plock.custom[c]; cc.scale != 2 {
		t.Errorf("cursor scale %v after the scale change, want 2", cc.scale)
	}
	a.ReleaseCursor(c)
	if err := b.c.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.plock.custom[c]; ok {
		t.Error("released cursor still kept")
	}
	poll(50 * time.Millisecond)
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}
