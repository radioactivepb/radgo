package window

import (
	"image"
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
	shown   bool        // the Renderer drew the frame that the window shows
	shownAt image.Point // that frame's size
}

// While the user drags an edge, the new frame must be in the window before
// Windows shows its new size. That is worth so long a wait.
const finishWait = 100 * time.Millisecond

func (ww *winWindow) rendering() *windowRender { return &ww.gpu.windowRender }
func (ww *winWindow) troubles() *renderTrouble { return &ww.gpu.renderTrouble }

func (ww *winWindow) newRender() (render.Window, error) {
	b := ww.b
	d := b.renderers.get(ww.w.renderer, func(k *render.Renderer) render.Display {
		if k.Windows == nil {
			return nil
		}
		return k.Windows(b.wakeRender)
	})
	if d == nil {
		return nil, errRendererSystem
	}
	r, err := d.NewWindow(uintptr(ww.hwnd), render.WindowOptions{})
	if r == nil {
		return nil, err // not a nil render.WindowsWindow
	}
	return r, err
}

func (ww *winWindow) renderLayout() (size image.Point, content image.Rectangle) {
	fw, fh := ww.w.FramebufferSize()
	size = image.Pt(max(fw, 1), max(fh, 1))
	return size, image.Rectangle{Max: size}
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

func (ww *winWindow) beginFrame() FrameCanvas {
	if !ww.canRender() {
		return nil
	}
	c, err := beginRender(ww)
	if err != nil {
		ww.b.app.fail(err)
	}
	return c
}

// renderPending is pending for a window whose app draws on canvases.
func (ww *winWindow) renderPending() bool {
	return ww.canRender() && startRender(ww) && !renderReady(ww)
}

// pollRender makes the window ready for a frame that waited for the card.
func (ww *winWindow) pollRender() {
	if ww.gpu.waiting && !ww.destroyed && renderReady(ww) && !ww.frameWait {
		ww.w.frameReady = true
	}
}

// presentRender is present for a frame of the Renderer.
func (ww *winWindow) presentRender(damage []gfx.Rect) {
	g := &ww.gpu
	if staleRender(ww) || !endRender(ww, damage, ww.w.scale, nil) {
		return
	}
	g.fresh, g.shown, g.shownAt = false, true, g.size
	ww.freeDIB()
	if ww.sizeMove {
		if r, ok := g.r.(render.WindowsWindow); ok {
			_ = r.Finish(finishWait) // the next frame finds out what is wrong
		}
	}
	ww.wait()
}

// repaint shows the Renderer's last frame, for WM_PAINT. It reports false if
// that isn't there and the app has to draw.
func (ww *winWindow) repaint(dc win32.HDC) bool {
	r, ok := ww.gpu.r.(render.WindowsWindow)
	if !ok || !ww.gpu.shown {
		return false
	}
	fw, fh := ww.gpu.shownAt.X, ww.gpu.shownAt.Y
	rc, err := win32.GetClientRect(ww.hwnd)
	if err != nil {
		return false
	}
	w, h := int(rc.Width()), int(rc.Height())
	if rs := uncovered(fw, fh, w, h); len(rs) > 0 {
		// The window grew and the app hasn't drawn the new size yet. What
		// the window showed is still there; dc may be clipped to the rest.
		all := win32.GetDC(ww.hwnd)
		color, ok := win32.GetPixel(all, int32(min(fw, w)-1), int32(min(fh, h)-1))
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
	return ok && err == nil
}

func (ww *winWindow) rendererInfo() RendererInfo {
	if ww.popup != nil {
		return RendererInfo{Err: errRendererPopup}
	}
	return renderInfo(ww, ww.b.renderers.card(ww.w.renderer), ww.presented || ww.gpu.shown)
}
