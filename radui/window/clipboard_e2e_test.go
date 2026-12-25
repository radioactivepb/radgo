//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestClipboardE2E needs a wlroots compositor with a seat and virtual
// pointers, such as sway's headless backend:
//
//	WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 WLR_RENDERER=pixman sway -c cfg
//
// and RADUI_E2E=1 with WAYLAND_DISPLAY pointing at it.
func TestClipboardE2E(t *testing.T) {
	needWaylandE2E(t, "a sway headless session")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "clip", Maximized: true}) // under the pointer on any screen
	if err != nil {
		t.Fatal(err)
	}
	present := func(w *Window) {
		w.Framebuffer().Clear(gfxWhite)
		w.Present()
	}
	present(w)
	ptr, err := wltest.NewPointer(1024, 768)
	if err != nil {
		t.Skip(err) // no virtual pointer, as on KWin
	}
	defer ptr.Close()
	pollFor := func(app *App, d time.Duration, done func(Event) bool) bool {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			for ev := range app.PollTimeout(50 * time.Millisecond) {
				if done(ev) {
					return true
				}
			}
		}
		return false
	}
	// Let the window map, then click it so the app has an input serial.
	pollFor(a, 300*time.Millisecond, func(Event) bool { return false })
	ptr.Click(512, 384)
	if !pollFor(a, 2*time.Second, func(e Event) bool { _, ok := e.(ButtonEvent); return ok }) {
		t.Fatal("no button event from the virtual pointer")
	}
	a.SetClipboard("hello ✓ clipboard")
	a.SetPrimarySelection("primary ✓")
	pollFor(a, 200*time.Millisecond, func(Event) bool { return false })

	// A second app in the same process reads it through the compositor
	// while the first serves it from its event loop on another goroutine.
	stop, stopped := make(chan bool), make(chan bool)
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
	}()
	b := NewApp()
	defer b.Close()
	wb, err := b.NewWindow(Options{Title: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	present(wb)
	pollFor(b, 200*time.Millisecond, func(Event) bool { return false })
	got, ok := b.Clipboard()
	pgot, pok := b.PrimarySelection()
	close(stop)
	<-stopped
	if !ok || got != "hello ✓ clipboard" {
		t.Errorf("clipboard = %q, %v", got, ok)
	}
	if !pok || pgot != "primary ✓" {
		t.Errorf("primary = %q, %v", pgot, pok)
	}
	// The owner reads its own clipboard without a round trip.
	if s, ok := a.Clipboard(); !ok || s != "hello ✓ clipboard" {
		t.Errorf("own clipboard = %q, %v", s, ok)
	}
}

var gfxWhite = gfx.RGB(255, 255, 255)
