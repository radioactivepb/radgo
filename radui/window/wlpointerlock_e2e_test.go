//go:build linux

package window

import (
	"image"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestWaylandPointerLockE2E locks the pointer under a wlroots compositor
// with virtual pointers (sway's headless backend; see TestClipboardE2E),
// moves the virtual pointer in relative steps and checks the relative
// motion and the lock's events, then shows a custom cursor. Sway 1.9
// locks only with a seat configured, so its config needs
//
//	seat * pointer_constraint enable
func TestWaylandPointerLockE2E(t *testing.T) {
	needWaylandE2E(t, "a sway headless session")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "lock", Maximized: true}) // under the pointer on any screen
	if err != nil {
		t.Fatal(err)
	}
	if ww := w.be.(*wlWindow); ww.b.plock.constraints == nil {
		t.Skip("the compositor has no pointer-constraints-unstable-v1")
	}
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	ptr, err := wltest.NewPointer(1024, 768)
	if err != nil {
		t.Skip(err) // no virtual pointer, as on KWin
	}
	defer ptr.Close()
	var evs []Event
	pump := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				evs = append(evs, e)
			}
			if !w.FramePending() {
				w.Framebuffer().Clear(gfxWhite)
				w.Present()
			}
		}
	}
	// Mutter opens the window with an animation, which can begin late, and
	// corrects the place of a locked pointer when it is over. Until then the
	// window is scaled, and the pointer is not at whole pixels in it.
	for i, still := uint32(0), false; !still && i < 50; i++ {
		evs = evs[:0]
		ptr.MoveTo(512+i%2, 384)
		pump(100 * time.Millisecond)
		for _, e := range evs {
			if e, ok := e.(PointerEvent); ok {
				still = e.X == math.Trunc(e.X) && e.Y == math.Trunc(e.Y)
			}
		}
	}
	ptr.Click(512, 384) // focus it
	pump(200 * time.Millisecond)
	if !w.LockPointer() {
		t.Fatal("LockPointer = false")
	}
	pump(300 * time.Millisecond)
	if !w.PointerLocked() || !pointerLockHasEvent(evs, PointerLockEvent{w, true}) {
		t.Fatalf("the compositor did not lock: %#v", evs)
	}
	evs = evs[:0]
	for range 5 {
		ptr.Move(10, -4)
	}
	pump(200 * time.Millisecond)
	var dx, dy float64
	var moved []PointerEvent
	for _, e := range evs {
		switch e := e.(type) {
		case RelativeMotionEvent:
			dx, dy = dx+e.DX, dy+e.DY
		case PointerEvent:
			moved = append(moved, e)
		}
	}
	// One can be Mutter's correction (see above) on a busy machine. A pointer
	// that moves gives one for each step.
	if len(moved) > 1 {
		t.Errorf("pointer events while locked: %+v", moved)
	}
	if dx <= 0 || dy >= 0 {
		t.Errorf("relative motion adds up to %v,%v, want right and up (50,-20 without acceleration)", dx, dy)
	}
	t.Logf("relative motion %v,%v for 50,-20", dx, dy)
	w.UnlockPointer()
	pump(100 * time.Millisecond)
	if w.PointerLocked() || !pointerLockHasEvent(evs, PointerLockEvent{w, false}) {
		t.Errorf("UnlockPointer: %#v", evs)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	c, err := a.NewCursor(img, image.Pt(8, 8))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCursor(c)
	ptr.Move(1, 1)
	pump(100 * time.Millisecond)
	a.ReleaseCursor(c)
	pump(50 * time.Millisecond)
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
}
