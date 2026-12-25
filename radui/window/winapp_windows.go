//go:build windows

package window

import (
	"image"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// winApp and winWin are the App's and Window's handles on the Windows
// backend. They run on the app's goroutine and hand every call that
// touches Win32 or the backend's state to the UI thread (uiThread.call),
// which owns the windows. Methods that only read state the UI thread set
// earlier run directly: the hand-off already orders those reads.

type winApp struct{ b *winBackend }

func (a winApp) newWindow(w *Window, o Options) (windowBackend, error) {
	var ww *winWindow
	var err error
	a.b.ui.call(func() { ww, err = a.b.newWindow(w, o) })
	if err != nil {
		return nil, err
	}
	if ww == nil { // the UI thread has stopped and ran nothing (#161)
		return nil, errAppClosed
	}
	return winWin{ww}, nil
}

func (a winApp) newPopup(w, parent *Window, o PopupOptions) (windowBackend, error) {
	pw, ok := popupParent(parent)
	if !ok {
		return nil, ErrNoPopups
	}
	var ww *winWindow
	var err error
	a.b.ui.call(func() { ww, err = a.b.newPopup(w, pw, o) })
	if err != nil {
		return nil, err
	}
	if ww == nil { // the UI thread has stopped and ran nothing (#161)
		return nil, errAppClosed
	}
	return winWin{ww}, nil
}

func (a winApp) setClipboard(primary bool, text string) {
	a.b.ui.call(func() { a.b.setClipboard(primary, text) })
}

func (a winApp) clipboard(primary bool) (s string, ok bool) {
	a.b.ui.call(func() { s, ok = a.b.clipboard(primary) })
	return s, ok
}

func (a winApp) monitorList() (ms []Monitor) {
	a.b.ui.call(func() { ms = a.b.monitorList() })
	return ms
}

func (a winApp) setClipboardData(data map[string][]byte) (err error) {
	a.b.ui.call(func() { err = a.b.setClipboardData(data) })
	return err
}

func (a winApp) clipboardTypes() (ts []string) {
	a.b.ui.call(func() { ts = a.b.clipboardTypes() })
	return ts
}

func (a winApp) clipboardData(mime string) (d []byte, ok bool) {
	a.b.ui.call(func() { d, ok = a.b.clipboardData(mime) })
	return d, ok
}

func (a winApp) readClipboardData(mime string) (d []byte, err error) {
	a.b.ui.call(func() { d, err = a.b.readClipboardData(mime) })
	return d, err
}

var (
	_ clipboardBackend = winApp{}
	_ clipboardReader  = winApp{}
)

func (a winApp) wait(timeout time.Duration) error { return a.b.ui.waitEvents(timeout) }

// wake may be called from any goroutine; PostMessage is safe there.
func (a winApp) wake() { a.b.wake() }

func (a winApp) close() { a.b.ui.stop(a.b.close) }

type winWin struct{ ww *winWindow }

func (h winWin) call(f func()) { h.ww.b.ui.call(f) }

func (h winWin) framebuffer() (s *gfx.Surface, err error) {
	h.call(func() { s, err = h.ww.framebuffer() })
	return s, err
}

func (h winWin) framebufferAge() int         { return h.ww.framebufferAge() }
func (h winWin) previousFrame() *gfx.Surface { return h.ww.previousFrame() }

func (h winWin) present(damage []gfx.Rect) (err error) {
	h.call(func() { err = h.ww.present(damage) })
	return err
}

func (h winWin) setTitle(t string)    { h.call(func() { h.ww.setTitle(t) }) }
func (h winWin) setCursor(c Cursor)   { h.call(func() { h.ww.setCursor(c) }) }
func (h winWin) setMaximized(on bool) { h.call(func() { h.ww.setMaximized(on) }) }
func (h winWin) setFullscreen(on bool) {
	h.call(func() { h.ww.setFullscreen(on) })
}
func (h winWin) setSize(width, height int) (err error) {
	h.call(func() { err = h.ww.setSize(width, height) })
	return err
}
func (h winWin) setSizeLimits(minW, minH, maxW, maxH int) (err error) {
	h.call(func() { err = h.ww.setSizeLimits(minW, minH, maxW, maxH) })
	return err
}
func (h winWin) setIcon(icons []*image.NRGBA) (err error) {
	h.call(func() { err = h.ww.setIcon(icons) })
	return err
}
func (h winWin) monitor() (m Monitor, ok bool) {
	h.call(func() { m, ok = h.ww.monitor() })
	return m, ok
}

func (h winWin) minimize() { h.call(h.ww.minimize) }
func (h winWin) reposition(o PopupOptions) (ok bool) {
	h.call(func() { ok = h.ww.reposition(o) })
	return ok
}
func (h winWin) pending() (wait bool) {
	if h.ww.gpu.wanted && !h.ww.pace.waiting {
		h.call(func() { wait = h.ww.renderPending() })
	}
	return wait || h.ww.pending()
}
func (h winWin) beginFrame() (c FrameCanvas) {
	h.call(func() { c = h.ww.beginFrame() })
	return c
}
func (h winWin) rendererInfo() (i RendererInfo) {
	h.call(func() { i = h.ww.rendererInfo() })
	return i
}
func (h winWin) acceptDrop(mime string, _ bool) { h.call(func() { h.ww.acceptDrop(mime) }) }
func (h winWin) textInput(spec *TextInputSpec) {
	// Imm calls must run on the thread that owns the window, and every
	// caret move places the input method's windows (ime_windows.go).
	h.call(func() { h.ww.textInput(spec) })
}
func (h winWin) startDrag(d map[string][]byte) (ok bool) {
	h.call(func() { ok = h.ww.startDrag(d) })
	return ok
}
func (h winWin) exportHandle() string { return h.ww.exportHandle() }
func (h winWin) native() uintptr      { return h.ww.native() }
func (h winWin) close()               { h.call(h.ww.close) }
