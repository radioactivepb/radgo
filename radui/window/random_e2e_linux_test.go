//go:build linux

package window

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"

	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// The parts of TestRandomE2E (random_e2e_test.go) for Wayland and X11.

const randomSettle = 700 // ms until all is quiet

// randomClipboard reports whether the test may use the clipboard.
func randomClipboard() bool { return true }

// randomGrabAll reports whether popups over others need a grab: a click
// outside the app ends it on Mutter otherwise (#577).
func randomGrabAll() bool { return os.Getenv(wltest.MutterBusEnv) != "" }

func onAppThread(f func()) { f() }

func newRandomUser(m *monkey) (e2eUser, error) {
	if _, ok := m.a.be.(*x11Backend); ok {
		return newX11User()
	}
	return wltest.NewPointer(1280, 800)
}

// traceClose describes the popups from w down.
func (m *monkey) traceClose(w *Window) (s string) {
	for x := w; x.parent != nil; x = x.parent {
		if ww, ok := x.be.(*wlWindow); ok {
			s += fmt.Sprintf(" <- %s grab %v dismissed %v kids %d", m.id(x), ww.grabbed, ww.dismissed, len(x.children))
		}
	}
	return s
}

// settledWindow compares what the backend and the app know of w.
func (m *monkey) settledWindow(w *Window) {
	if xw, ok := w.be.(*x11Window); ok {
		m.settledX11(w, xw)
		return
	}
	ww := w.be.(*wlWindow)
	if ww.grab != 0 || len(ww.held) > 0 {
		m.fail("%s: grab %d held %v with no button down", m.id(w), ww.grab, ww.held)
	}
	if w.focused != (ww.b.kbFocus == ww) {
		m.fail("%s focused %v, kbFocus not", m.id(w), w.focused)
	}
	if !w.hidden && !w.suspended && w.NeedsFrame() && !w.FramePending() && !ww.dismissed {
		m.fail("%s still needs a frame", m.id(w))
	}
	if ww.top != nil && w.state != (WindowState{Maximized: ww.maximized, Fullscreen: ww.fullscreen, Tiled: ww.tiled}) {
		m.fail("%s state %+v", m.id(w), w.state)
	}
	if ww.csd != (ww.b.decoMgr == nil) && ww.deco == nil && ww.top != nil {
		m.fail("%s csd %v", m.id(w), ww.csd)
	}
	if ww.b.decoMgr != nil && ww.top != nil && w.undecorated == ww.ownFrame() && ww.csd && !w.customOption {
		m.fail("%s undecorated %v own frame %v", m.id(w), w.undecorated, ww.ownFrame())
	}
	if c := w.appTitleBar(!ww.csd); ww.top != nil && c != w.customTitle {
		m.fail("%s custom title %v, want %v", m.id(w), w.customTitle, c)
	}
}

func (m *monkey) settledX11(w *Window, ww *x11Window) {
	b := ww.b
	c := b.c
	if len(b.popups) == 0 && (b.grabber != nil || b.ptrGrab || b.kbGrab) {
		m.fail("a grab without a popup")
	}
	if w.hidden || w.parent != nil {
		return
	}
	g, err := c.GetGeometry(ww.id)
	if err != nil {
		m.fail("%s: %v", m.id(w), err)
		return
	}
	if fw, fh := w.FramebufferSize(); int(g.W) != fw || int(g.H) != fh {
		m.fail("%s is %dx%d, X has %dx%d", m.id(w), fw, fh, g.W, g.H)
	}
	if w.NeedsFrame() && !w.FramePending() {
		m.fail("%s still needs a frame", m.id(w))
	}
}

type swayNode struct {
	Name       string
	Type       string
	PID        int
	Focused    bool
	Rect       struct{ Width, Height int } `json:"window_rect"`
	Fullscreen int                         `json:"fullscreen_mode"`
	Nodes      []swayNode
	Floating   []swayNode `json:"floating_nodes"`
}

// settledDesktop compares the app's windows with sway's tree.
func (m *monkey) settledDesktop() {
	if os.Getenv("SWAYSOCK") == "" {
		return
	}
	out, err := exec.Command("swaymsg", "-t", "get_tree", "-r").Output()
	var root swayNode
	if err != nil || json.Unmarshal(out, &root) != nil {
		m.t.Log("no tree", err)
		return
	}
	by := map[string]swayNode{}
	var walk func(n swayNode)
	walk = func(n swayNode) {
		if n.PID != 0 {
			by[n.Name] = n
		}
		for _, x := range append(append([]swayNode(nil), n.Nodes...), n.Floating...) {
			walk(x)
		}
	}
	walk(root)
	for _, w := range m.a.windows {
		if w.parent != nil {
			continue
		}
		n, ok := by[w.title]
		if ok == w.hidden {
			m.fail("%s hidden %v, in the tree %v", m.id(w), w.hidden, ok)
		}
		if !ok {
			continue
		}
		if n.Rect.Width > 0 && abs64(float64(n.Rect.Width-w.width)) != 4 && !w.be.pending() && (n.Rect.Width != w.width || n.Rect.Height != w.height) {
			m.fail("%s is %dx%d, sway has %+v", m.id(w), w.width, w.height, n)
		}
		if (n.Fullscreen > 0) != w.state.Fullscreen {
			m.fail("%s fullscreen %v, sway has %+v", m.id(w), w.state, n)
		}
		if m.a.be.(*wlBackend).keyboard != nil && n.Focused != w.focused && len(w.children) == 0 && !w.Toplevel().popupHasFocus() {
			m.fail("%s focused %v, sway has %+v", m.id(w), w.focused, n)
		}
	}
}

func (w *Window) popupHasFocus() bool {
	for _, c := range w.children {
		if c.focused || c.popupHasFocus() {
			return true
		}
	}
	return false
}
