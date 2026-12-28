package window

import (
	"image"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Windows with a Renderer on Wayland. The buffers of a surface come either
// from ww.buffers or from the Renderer, never from both.

// wlRender is the part of a window that its Renderer draws.
type wlRender struct {
	windowRender
	decorated bool        // what r was made for: seeThrough
	corners   wlCornerKey // that the last frame had
	alpha     bool        // r's content can be see-through; it stays so
	border    *gfx.Surface
	deco      decoKey // what border shows
}

func (ww *wlWindow) rendering() *windowRender { return &ww.gpu.windowRender }

func (ww *wlWindow) troubles() *renderTrouble {
	if ww.parent == nil {
		return &ww.gpu.renderTrouble
	}
	top := ww.parent
	for top.parent != nil {
		top = top.parent
	}
	return &top.gpu.popups
}

func (ww *wlWindow) newRender() (render.Window, error) {
	b := ww.b
	d := b.renderers.get(ww.w.renderer, func(k *render.Renderer) render.Display {
		if k.Wayland == nil {
			return nil
		}
		return k.Wayland(b.reg)
	})
	if d == nil {
		return nil, errRendererSystem
	}
	g := &ww.gpu
	g.decorated, g.border = ww.seeThrough(), nil // it has no border yet
	g.alpha = g.alpha || ww.w.translucent
	return d.NewWindow(ww.surface, render.WindowOptions{Translucent: g.alpha, Decorated: g.decorated})
}

// startRender changes ww to its Renderer if that is ready.
func (ww *wlWindow) startRender() bool {
	if g := &ww.gpu; g.r != nil && (g.decorated != ww.seeThrough() || ww.w.translucent && !g.alpha) {
		ww.stopRender() // its pictures are of the wrong kind
	}
	return ww.gpu.r != nil || ww.w.renderer != nil && !ww.roleless() && startRender(ww)
}

// stopRender goes back to the CPU renderer.
func (ww *wlWindow) stopRender() { stopRender(ww) }

func (ww *wlWindow) redraw() {
	w := ww.w
	fw, fh := w.FramebufferSize()
	ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	w.wantFrame()
}

func (ww *wlWindow) renderLayout() (size image.Point, content image.Rectangle) {
	fw, fh, m, t, bw, bh := ww.bufferLayout()
	return image.Pt(bw, bh), image.Rect(m, m+t, m+fw, m+t+fh)
}

func (ww *wlWindow) waitRender(timeout time.Duration) error {
	_, err := ww.b.conn.DispatchTimeout(timeout)
	return err
}

// pollRender makes windows ready for a frame that waited for a buffer, and
// has them drawn again if the card was lost.
func (b *wlBackend) pollRender() {
	for _, ww := range b.windows {
		if renderPoll(ww) {
			ww.w.frameReady = true
		}
	}
}

func (ww *wlWindow) forgetFrames() {
	// A framebuffer that was asked for and not presented is given up too;
	// its buffer may be freed once a frame of the Renderer is shown.
	for _, sb := range ww.buffers {
		sb.frame = 0
	}
	ww.cur = nil
	ww.back.shown = false
}

func (ww *wlWindow) beginFrame() FrameCanvas {
	if !ww.startRender() {
		ww.gpu.wanted, ww.gpu.asked = true, true
		return nil
	}
	c, err := beginRender(ww)
	if err != nil {
		ww.b.app.fail(err)
	}
	return c
}

// presentRender is present for a frame of the Renderer.
func (ww *wlWindow) presentRender(damage []gfx.Rect) error {
	g := &ww.gpu
	ww.leaveOutside()
	if ww.roleless() {
		g.canvas = nil
		g.r.Drop()
		return nil
	}
	if staleRender(ww) {
		return nil
	}
	at, bw, bh := g.content, g.size.X, g.size.Y
	var border *gfx.Surface
	if ww.ownFrame() && ww.popup == nil {
		if k := ww.decoState(); g.border == nil || g.border.W != bw || g.border.H != bh || g.deco != k {
			if g.border == nil || g.border.W != bw || g.border.H != bh {
				g.border = gfx.NewSurface(bw, bh)
			}
			ww.drawDecorations(g.border)
			g.deco, border = k, g.border
		}
	}
	if ww.giveCorners() {
		damage = nil
	}
	if !endRender(ww, damage, ww.w.scale, border) {
		return nil
	}
	if ww.remapped || border != nil || g.fresh {
		damage = nil // what the other renderer drew can differ everywhere
	}
	g.fresh = false
	ww.judge(nil, nil)
	if ww.w.translucent && !g.alpha {
		// SetTranslucent came while this frame was drawn: it is opaque,
		// and only the next one can show what is behind.
		ww.w.wantFrame()
	}
	if err := ww.commitFrame(damage, at, bw, bh); err != nil {
		return err
	}
	// The CPU renderer's buffers aren't needed any more.
	keep := ww.buffers[:0]
	for _, sb := range ww.buffers {
		if sb.busy {
			keep = append(keep, sb)
		} else {
			sb.destroy()
		}
	}
	ww.buffers = keep
	ww.dropBack()
	return nil
}

func (ww *wlWindow) rendererInfo() RendererInfo {
	return renderInfo(ww, ww.b.renderers.card(ww.w.renderer), ww.presents > 0)
}
