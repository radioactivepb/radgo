//go:build darwin

package window

import (
	"errors"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The parts of TestRandomE2E (random_e2e_test.go) for macOS.

const randomSettle = 2500 // ms until all is quiet: fullscreen has an animation

// randomClipboard reports whether the test may use the clipboard: it is the
// user's own.
func randomClipboard() bool { return false }

func randomGrabAll() bool { return false }

func onAppThread(f func()) { onMain(f) }

// macUser uses the real mouse, on the app's windows only. AppKit keeps the
// thread of the App, and so of the test, from a press on an edge or a title
// bar, or a drag, until the release: let goes of the button then.
type macUser struct {
	m    *monkey
	quit chan bool

	mu   sync.Mutex
	x, y float64
	home [2]float64 // where the button went down
	down bool
}

func newRandomUser(m *monkey) (e2eUser, error) {
	if ffi.Call(darwin.Func("CGPreflightPostEventAccess"))&0xff == 0 {
		return nil, errors.New("this process may not post mouse events (Accessibility)")
	}
	u := &macUser{m: m, x: 640, y: 400, quit: make(chan bool)}
	go u.watch()
	return u, nil
}

func (u *macUser) watch() {
	for {
		select {
		case <-u.quit:
			return
		case <-time.After(50 * time.Millisecond):
		}
		if time.Since(time.Unix(0, u.m.beat.Load())) < 500*time.Millisecond {
			continue
		}
		u.mu.Lock()
		if u.down {
			testutil.PostMouse(testutil.MouseDrag, u.home[0]+3, u.home[1]+3)
			time.Sleep(50 * time.Millisecond)
			u.x, u.y = u.home[0], u.home[1]
			testutil.PostMouse(testutil.MouseUp, u.x, u.y)
			u.down = false
		}
		u.mu.Unlock()
	}
}

// ours reports whether the pointer is over a window of the app.
func (u *macUser) ours() bool {
	b := u.m.a.be.(*cocoaBackend)
	n := windowNumberAt(darwin.Class("NSEvent").SendPoint("mouseLocation"))
	return slices.ContainsFunc(b.windows, func(cw *cocoaWindow) bool { return int(cw.win.SendUint("windowNumber")) == n })
}

func (u *macUser) moveTo(x, y float64) {
	u.x, u.y = x, y
	if u.down {
		testutil.PostMouse(testutil.MouseDrag, x, y)
	} else {
		testutil.PostMouse(testutil.MouseMove, x, y)
	}
}

func (u *macUser) MoveTo(x, y uint32) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.moveTo(float64(x), max(float64(y), 40)) // not over the menu bar
	return nil
}

func (u *macUser) Button(b uint32, pressed bool) error {
	time.Sleep(20 * time.Millisecond) // the window server has to know where the pointer is
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case pressed == u.down || pressed && !u.ours():
		return nil
	case !pressed && !u.ours():
		u.moveTo(u.home[0], u.home[1])
		time.Sleep(50 * time.Millisecond)
	}
	if u.down = pressed; pressed {
		u.home = [2]float64{u.x, u.y}
		testutil.PostMouse(testutil.MouseDown, u.x, u.y)
	} else {
		testutil.PostMouse(testutil.MouseUp, u.x, u.y)
	}
	return nil
}

func (u *macUser) Key(uint32, bool) error { return nil } // it may go to another app

func (u *macUser) Close() {
	u.Button(0, false)
	close(u.quit)
}

func (m *monkey) traceClose(*Window) string { return "" }

// settledWindow compares what AppKit, the backend and the app know of w.
func (m *monkey) settledWindow(w *Window) {
	cw := w.be.(*cocoaWindow)
	if len(cw.held) > 0 {
		m.fail("%s: held %v with no button down", m.id(w), cw.held)
	}
	if w.parent != nil {
		return
	}
	if key := cw.win.SendUint("isKeyWindow")&0xff != 0; key != w.focused {
		m.fail("%s focused %v, AppKit says %v", m.id(w), w.focused, key)
	}
	vis, mini := cw.win.SendUint("isVisible")&0xff != 0, cw.win.SendUint("isMiniaturized")&0xff != 0
	if vis == w.hidden && !mini && !cw.toolsDown {
		m.fail("%s hidden %v, visible %v", m.id(w), w.hidden, vis)
	}
	if mini != w.state.Minimized && !w.hidden {
		m.fail("%s state %+v, miniaturized %v", m.id(w), w.state, mini)
	}
	const fullScreen = 1 << 14 // NSWindowStyleMaskFullScreen
	if full := cw.win.SendUint("styleMask")&fullScreen != 0; full != w.state.Fullscreen {
		m.fail("%s state %+v, fullscreen %v", m.id(w), w.state, full)
	}
	if r := cw.view.SendRect("frame"); !mini && (int(r.Size.W+0.5) != w.width || int(r.Size.H+0.5) != w.height) {
		m.fail("%s is %dx%d, its view %+v", m.id(w), w.width, w.height, r)
	}
	if !w.hidden && !w.suspended && w.NeedsFrame() && !w.FramePending() {
		m.fail("%s still needs a frame", m.id(w))
	}
}

func (m *monkey) settledDesktop() {}
