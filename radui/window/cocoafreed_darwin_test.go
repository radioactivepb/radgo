//go:build darwin

package window

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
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
// it may keep the window, or leave an object to a pool that is never emptied.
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
	{"title", func(a *App, w *Window) { w.SetTitle("another") }},
	{"cursor", func(a *App, w *Window) { w.SetCursor(CursorText) }},
	{"text", func(a *App, w *Window) {
		w.EnableTextInput(TextInputSpec{})
		pump(a, 30*time.Millisecond)
		w.DisableTextInput()
	}},
	{"size", func(a *App, w *Window) {
		w.SetMinSize(100, 80)
		w.SetMaxSize(900, 700)
		w.SetSize(320, 240)
		pump(a, 50*time.Millisecond)
		paintOnce(w)
	}},
	{"above", func(a *App, w *Window) { w.SetKeepAbove(true); w.SetKeepAbove(false) }},
	{"translucent", func(a *App, w *Window) {
		w.SetTranslucent(true)
		paintOnce(w)
		pump(a, 50*time.Millisecond)
	}},
	{"blur", func(a *App, w *Window) {
		w.SetTranslucent(true)
		w.SetBlur(true)
		paintOnce(w)
		pump(a, 50*time.Millisecond)
	}},
	{"decorations", func(a *App, w *Window) {
		w.SetDecorated(false)
		pump(a, 50*time.Millisecond)
		w.SetDecorated(true)
	}},
	{"place", func(a *App, w *Window) {
		w.Monitor()
		w.ScreenPosition()
		w.SetScreenPosition(120, 140)
		w.SystemButtons()
	}},
	{"attention", func(a *App, w *Window) { w.RequestAttention() }},
	{"maximize", func(a *App, w *Window) {
		w.SetMaximized(true)
		pump(a, 50*time.Millisecond)
		w.SetMaximized(false)
		pump(a, 50*time.Millisecond)
	}},
	{"hide", func(a *App, w *Window) {
		w.Hide()
		pump(a, 50*time.Millisecond)
		w.Show()
	}},
	{"hide and show at once", func(a *App, w *Window) { w.Hide(); w.Show() }},
	{"activate", func(a *App, w *Window) { w.Activate("") }},
	{"minimize", func(a *App, w *Window) {
		w.Minimize()
		pump(a, 50*time.Millisecond)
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

const poolsEnv = "RADUI_E2E_POOLS_CHILD"

// TestAutoreleasePoolsE2E runs a window through its methods in a process in
// which the Objective-C runtime reports every object that is autoreleased
// with no pool in place, and so stays as long as the program.
func TestAutoreleasePoolsE2E(t *testing.T) {
	needE2E(t)
	if os.Getenv(poolsEnv) != "" {
		onMain(func() {
			a := NewApp()
			if a.Err() != nil {
				t.Error(a.Err())
				return
			}
			fmt.Printf("main thread (%#x)\n", ffi.Call(darwin.Func("pthread_self")))
			for _, u := range windowUses {
				w, err := a.NewWindow(Options{Title: "pools", Width: 300, Height: 200})
				if err != nil {
					t.Error(err)
					return
				}
				pump(a, 50*time.Millisecond)
				fmt.Println("use:", u.name)
				u.use(a, w)
				w.Close()
				pump(a, 50*time.Millisecond)
			}
			a.Close()
		})
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAutoreleasePoolsE2E$", "-test.v", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), poolsEnv+"=1", "OBJC_DEBUG_MISSING_POOLS=YES")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// Other threads are the system's own, which empties their pools when they
	// end, and the one that loaded AppKit.
	_, main, ok := strings.Cut(string(out), "main thread ")
	if main, _, _ = strings.Cut(main, "\n"); !ok {
		t.Fatalf("the child didn't name its main thread:\n%s", out)
	}
	use, n := "opening the app", 0
	for l := range strings.Lines(string(out)) {
		if u, ok := strings.CutPrefix(l, "use: "); ok {
			use = strings.TrimSpace(u)
		}
		if strings.Contains(l, "MISSING POOLS: "+main) {
			if n++; n <= 40 {
				t.Errorf("%s: %s", use, strings.TrimSpace(l))
			}
		}
	}
	if n > 0 {
		t.Errorf("%d objects autoreleased with no pool", n)
	}
}
