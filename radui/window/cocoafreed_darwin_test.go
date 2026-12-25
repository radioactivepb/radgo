//go:build darwin

package window

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// weakRef refers to an Objective-C object without keeping it alive.
type weakRef struct{ slot *uintptr }

func newWeakRef(id darwin.ID) weakRef {
	r := weakRef{new(uintptr)}
	ffi.Call(darwin.Func("objc_initWeak"), uintptr(unsafe.Pointer(r.slot)), uintptr(id))
	return r
}

func (r weakRef) alive() bool {
	id := darwin.ID(ffi.Call(darwin.Func("objc_loadWeakRetained"), uintptr(unsafe.Pointer(r.slot))))
	runtime.KeepAlive(r.slot)
	id.Release()
	return id != 0
}

func (r weakRef) close() {
	ffi.Call(darwin.Func("objc_destroyWeak"), uintptr(unsafe.Pointer(r.slot)))
	runtime.KeepAlive(r.slot)
}

// windowUses are what an app may do with a window between two polls. None of
// it may keep the window.
var windowUses = []struct {
	name string
	use  func(a *App, w *Window)
}{
	{"nothing", func(*App, *Window) {}},
	{"paint", func(a *App, w *Window) {
		for range 3 {
			paintOnce(w)
			pump(a, 30*time.Millisecond)
		}
	}},
	{"popup", func(a *App, w *Window) {
		p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 20}, Width: 80, Height: 60})
		if err != nil {
			return
		}
		paintOnce(p)
		pump(a, 50*time.Millisecond)
		p.Close()
	}},
}

func paintOnce(w *Window) {
	if w.Framebuffer() != nil {
		w.Present()
	}
}

// TestClosedWindowsFreedE2E checks that AppKit frees a window that the app
// has closed: a program that opens windows all day would grow, and run out of
// Mach ports, of which each window has several.
func TestClosedWindowsFreedE2E(t *testing.T) {
	needE2E(t)
	for _, tt := range windowUses {
		t.Run(tt.name, func(t *testing.T) {
			onMain(func() {
				a := NewApp()
				if a.Err() != nil {
					t.Error(a.Err())
					return
				}
				defer a.Close()
				if _, err := a.NewWindow(Options{Title: "stays", Width: 200, Height: 100}); err != nil {
					t.Error(err)
					return
				}
				w, err := a.NewWindow(Options{Title: "closes", Width: 300, Height: 200})
				if err != nil {
					t.Error(err)
					return
				}
				cw := w.be.(*cocoaWindow)
				win, view := newWeakRef(cw.win), newWeakRef(cw.view)
				defer win.close()
				defer view.close()
				pump(a, 100*time.Millisecond)
				tt.use(a, w)
				w.Close()
				// AppKit lets go of it after its animations.
				for end := time.Now().Add(5 * time.Second); (win.alive() || view.alive()) && time.Now().Before(end); {
					pump(a, 50*time.Millisecond)
				}
				if win.alive() || view.alive() {
					t.Errorf("after the window was closed its NSWindow is there: %v, its NSView: %v", win.alive(), view.alive())
				}
			})
		})
	}
}
