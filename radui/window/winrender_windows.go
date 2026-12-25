package window

import (
	"image"
	"runtime"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Windows with a Renderer on Windows. All of it runs on the UI thread, but
// the app draws on the canvas from its own goroutine, while the UI thread
// waits for it.
//
// Popups are layered windows, for which the CPU renderer draws a picture in
// memory. The card couldn't show them without a copy back.

// winRender is the part of a window that its Renderer draws.
type winRender struct {
	windowRender
	alpha   bool        // its Renderer was told that the window is translucent
	shown   bool        // the Renderer drew the frame that the window shows
	shownAt image.Point // that frame's size
	edge    uint32      // the colour of its bottom right corner, while the user drags an edge
	hasEdge bool
	missed  bool // missedTimer runs

	live   <-chan struct{}   // of the Renderer's window, render.WindowsWindow.Gone
	gone   []<-chan struct{} // the same of those before it
	copied <-chan struct{}   // closed when another thread has copied a frame, see keep
	kept   bool              // the framebuffer has a frame that couldn't be shown yet
	aside  bool              // the last frame was for the other thread
}

// While the user drags an edge, the new frame must be in the window before
// Windows shows its new size. That is worth so long a wait.
const finishWait = 100 * time.Millisecond

// missedTimer runs while the window hasn't got its last frame.
const (
	missedTimer = 3
	missedPause = 1000 // ms
)

func (ww *winWindow) rendering() *windowRender { return &ww.gpu.windowRender }
func (ww *winWindow) troubles() *renderTrouble { return &ww.gpu.renderTrouble }

func (ww *winWindow) newRender() (render.Window, error) {
	ww.free()     // for live, which there will be another one of
	ww.showKept() // this Renderer may not have a frame to show for long
	if ww.copying() {
		return nil, nil // the frames mustn't overtake each other
	}
	b := ww.b
	ww.gpu.alpha = ww.gpu.alpha || ww.w.translucent
	d := b.renderers.get(ww.w.renderer, func(k *render.Renderer) render.Display {
		if k.Windows == nil {
			return nil
		}
		return k.Windows(b.wakeRender)
	})
	if d == nil {
		return nil, errRendererSystem
	}
	r, err := d.NewWindow(uintptr(ww.hwnd), render.WindowOptions{Translucent: ww.gpu.alpha})
	if r == nil {
		return nil, err // not a nil render.WindowsWindow
	}
	ww.gpu.live = r.Gone()
	return r, err
}

// free reports whether no graphics driver has its hands on the window any
// more, apart from the one that draws it now. One that hangs keeps them there until the system has ended the
// helper, which can take long, and as long GDI may wait for the driver, and
// the app with GDI: after a reset of the driver for ten seconds and more. So
// the frames of the CPU renderer are copied to the window by another thread
// until then, and one at a time. If the driver keeps that copy waiting, the
// app goes on all the same, and its last frame is shown when it is over.
func (ww *winWindow) free() bool {
	g := &ww.gpu
	if g.r == nil && g.live != nil {
		g.gone, g.live = append(g.gone, g.live), nil
	}
	g.gone = slices.DeleteFunc(g.gone, func(c <-chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	})
	return len(g.gone) == 0 && !ww.copying()
}

// copying reports whether another thread copies a frame to the window.
func (ww *winWindow) copying() bool {
	g := &ww.gpu
	if g.copied != nil {
		select {
		case <-g.copied:
			g.copied = nil
		default:
			return true
		}
	}
	return false
}

// keep has another thread show the framebuffer when that is possible.
func (ww *winWindow) keep() {
	g := &ww.gpu
	if g.kept = true; ww.copying() {
		return
	}
	g.kept, ww.drawn = false, true // a frame is on its way to the window
	pix, w, h, hwnd, wake := slices.Clone(ww.surf.Pix), ww.fbW, ww.fbH, ww.hwnd, ww.b.wakeRender
	done := make(chan struct{})
	g.copied = done
	go func() {
		copyFrame(hwnd, pix, w, h)
		close(done)
		wake()
	}()
}

// copyFrame copies a frame to the window from a thread of its own. It is a
// variable for the tests.
var copyFrame = func(hwnd win32.HWND, pix []byte, w, h int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mem, err := win32.CreateCompatibleDC(0)
	if err != nil {
		return
	}
	defer win32.DeleteDC(mem)
	dib, bits, err := newDIB(mem, w, h)
	if err != nil {
		return
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	copy(bits, pix)
	defer win32.SelectObject(mem, win32.SelectObject(mem, win32.HGDIOBJ(dib)))
	if dc := win32.GetDC(hwnd); dc != 0 {
		win32.BitBlt(dc, 0, 0, int32(w), int32(h), mem, 0, 0, win32.SRCCOPY)
		win32.GdiFlush()
		win32.ReleaseDC(hwnd, dc)
	}
}

// showKept shows the last frame if it had to wait for the copy of another
// one, or has to be drawn on the window by the UI thread again: with the
// window's effects, and if the window came to look otherwise meanwhile.
func (ww *winWindow) showKept() {
	g := &ww.gpu
	if g.r != nil || !g.kept && !g.aside || ww.copying() {
		return
	}
	free := ww.free()
	switch {
	case !g.kept && !free:
		return
	case ww.framebufferAge() != 1:
		g.kept, g.aside = false, false
		ww.redraw()
	case free:
		_ = ww.copyOut(nil)
	default:
		ww.keep()
	}
}

func (ww *winWindow) renderLayout() (size image.Point, content image.Rectangle) {
	fw, fh := ww.w.FramebufferSize()
	content.Max = image.Pt(max(fw, 1), max(fh, 1))
	// At a scale such as 1.5 the last column and row of the framebuffer may
	// not be in the window. A picture of another size than the window's
	// would be shown scaled, which blurs all of it.
	size = image.Pt(min(max(ww.client.X, 1), content.Max.X), min(max(ww.client.Y, 1), content.Max.Y))
	return size, content
}

// wakeRender is called from any goroutine when a Renderer may be ready.
func (b *winBackend) wakeRender() {
	select {
	case b.renderWake <- struct{}{}:
	default:
	}
	b.wake()
}

func (ww *winWindow) waitRender(timeout time.Duration) error {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-ww.b.renderWake:
	case <-t.C:
	}
	return nil
}

func (ww *winWindow) forgetFrames() { ww.presented = false }

func (ww *winWindow) redraw() {
	w := ww.w
	fw, fh := w.FramebufferSize()
	ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	w.wantFrame()
}

// canRender reports whether ww is a window that a Renderer may draw.
func (ww *winWindow) canRender() bool {
	return ww.w.renderer != nil && ww.popup == nil && !ww.destroyed
}

// renderKind drops a Renderer's window that was made for an opaque window if
// this one is translucent now: it would draw text in colours of the subpixels.
func (ww *winWindow) renderKind() {
	if g := &ww.gpu; g.r != nil && ww.w.translucent && !g.alpha {
		stopRender(ww)
	}
}

func (ww *winWindow) beginFrame() FrameCanvas {
	if !ww.canRender() {
		return nil
	}
	ww.renderKind()
	c, err := beginRender(ww)
	if err != nil {
		ww.b.app.fail(err)
	}
	return c
}

// renderPending is pending for a window whose app draws on canvases.
func (ww *winWindow) renderPending() bool {
	if !ww.canRender() || ww.gpu.canvas != nil {
		return false // a frame that was begun is left alone
	}
	ww.renderKind()
	return startRender(ww) && !renderReady(ww)
}

// pollRender makes the window ready for a frame that waited for the card, and
// has it drawn again if that was lost.
func (ww *winWindow) pollRender() {
	if ww.destroyed {
		return
	}
	if renderPoll(ww) && !ww.pace.waiting {
		ww.w.frameReady = true
	}
	ww.showKept()
	ww.checkMissed() // the Renderer may only have learnt now what became of the last frame
}

// presentRender is present for a frame of the Renderer.
func (ww *winWindow) presentRender(damage []gfx.Rect) {
	g := &ww.gpu
	if staleRender(ww) {
		return
	}
	if ww.applyEffects() {
		damage = nil // as for the CPU's frames
	}
	if !endRender(ww, damage, ww.w.scale, nil) {
		return
	}
	g.fresh, g.shown, g.shownAt = false, true, g.size
	g.kept, g.aside = false, false
	ww.drawn = true
	ww.freeDIB()
	if ww.sizeMove {
		if r, ok := g.r.(render.WindowsWindow); ok {
			_ = r.Finish(finishWait) // the next frame finds out what is wrong
		}
	}
	ww.checkMissed()
	ww.pace.wait(&ww.b.refreshes)
}

// checkMissed starts the timer that repeats the last frame if Windows has
// left it out, as it does while the screen is locked or off. Windows sends no
// WM_PAINT when that ends.
func (ww *winWindow) checkMissed() {
	g := &ww.gpu
	r, ok := g.r.(render.WindowsWindow)
	missed := ok && g.shown && r.Missed() && !win32.IsIconic(ww.hwnd) // a restored window gets a WM_PAINT
	if missed && !g.missed {
		g.missed = win32.SetTimer(ww.hwnd, missedTimer, missedPause) == nil
	} else if !missed && g.missed {
		_ = win32.KillTimer(ww.hwnd, missedTimer)
		g.missed = false
	}
}

func (ww *winWindow) repeatMissed() {
	if r, ok := ww.gpu.r.(render.WindowsWindow); ok && ww.gpu.shown && r.Missed() {
		if ok, _ := r.Repaint(); !ok {
			win32.InvalidateRect(ww.hwnd, nil, false) // the app has to draw it
		}
	}
	ww.checkMissed()
}

// repaint shows the Renderer's last frame, for WM_PAINT. It reports false if
// that isn't there and the app has to draw.
func (ww *winWindow) repaint(dc win32.HDC) bool {
	r, ok := ww.gpu.r.(render.WindowsWindow)
	if !ok || !ww.gpu.shown || r.Late() {
		return false
	}
	fw, fh := ww.gpu.shownAt.X, ww.gpu.shownAt.Y
	rc, err := win32.GetClientRect(ww.hwnd)
	if err != nil {
		return false
	}
	w, h := int(rc.Width()), int(rc.Height())
	if rs := uncovered(fw, fh, w, h); len(rs) > 0 {
		if !ww.free() {
			return false
		}
		// The window grew and the app hasn't drawn the new size yet. What
		// the window showed is still there; dc may be clipped to the rest.
		all := win32.GetDC(ww.hwnd)
		color, ok := ww.edgeColor(all, w, h)
		win32.ReleaseDC(ww.hwnd, all)
		if ok {
			fillRects(dc, rs, color)
		}
		return false
	}
	if w != fw || h != fh {
		return false
	}
	ok, err = r.Repaint()
	ww.checkMissed()
	return ok && err == nil
}

// cover fills what the window has grown by with the colour of its corner,
// as soon as it has grown: Windows shows it in black until something is
// drawn there, and the app's next frame takes some milliseconds.
func (ww *winWindow) cover() {
	if r, ok := ww.gpu.r.(render.WindowsWindow); !ok || !ww.gpu.shown || r.Late() || !ww.free() {
		return
	}
	rc, err := win32.GetClientRect(ww.hwnd)
	if err != nil {
		return
	}
	w, h := int(rc.Width()), int(rc.Height())
	rs := uncovered(ww.gpu.shownAt.X, ww.gpu.shownAt.Y, w, h)
	if len(rs) == 0 {
		return
	}
	dc := win32.GetDC(ww.hwnd)
	if color, ok := ww.edgeColor(dc, w, h); ok {
		fillRects(dc, rs, color)
		win32.GdiFlush()
	}
	win32.ReleaseDC(ww.hwnd, dc)
}

// edgeColor returns the colour of the bottom right corner of what the
// Renderer drew last, in a window of w x h pixels that dc is for. Reading it
// waits for the card, so during a drag that is done once.
func (ww *winWindow) edgeColor(dc win32.HDC, w, h int) (uint32, bool) {
	if ww.fx.translucent {
		return seeThrough, true
	}
	g := &ww.gpu
	if !g.hasEdge || !ww.sizeMove {
		g.edge, g.hasEdge = win32.GetPixel(dc, int32(min(g.shownAt.X, w)-1), int32(min(g.shownAt.Y, h)-1))
	}
	return g.edge, g.hasEdge
}

func (ww *winWindow) rendererInfo() RendererInfo {
	if ww.popup != nil {
		return RendererInfo{Err: errRendererPopup}
	}
	return renderInfo(ww, ww.b.renderers.card(ww.w.renderer), ww.presented || ww.gpu.shown)
}
