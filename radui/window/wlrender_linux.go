package window

import (
	"errors"
	"image"
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Windows with a Renderer on Wayland. The buffers of a surface come either
// from ww.buffers or from the Renderer, never from both: the change is made
// between two frames.

const (
	// A Renderer that failed on a window gets it back after a while, but
	// not for ever.
	renderPause = 5 * time.Second
	renderFails = 3
	// Failures count only if they come this soon after each other. A card
	// that is lost whenever a laptop sleeps comes back every time.
	renderForgive = 5 * time.Minute
	// Without an answer from the compositor for so long, the frame is
	// drawn by the CPU.
	renderWait = time.Second
)

// wlRender is the part of a window that its Renderer draws.
type wlRender struct {
	r render.Window // nil while the CPU renderer draws
	renderTrouble
	// Popups come and go, so what went wrong with the last ones is noted
	// at the window that they belong to.
	popups renderTrouble
	// wanted means that the app draws on canvases: it asked for one before
	// the last frame. asked is the same for the current frame.
	wanted, asked bool
	waiting       bool        // for a buffer; frameReady is set when it is there
	decorated     bool        // what r was made for
	alpha         bool        // r's content can be see-through; it stays so
	canvas        FrameCanvas // of the frame that was begun
	size          image.Point // of that frame's buffer
	content       image.Rectangle
	fresh         bool // another renderer drew the last frame, or it failed
	border        *gfx.Surface
	deco          decoKey // what border shows
}

type renderTrouble struct {
	err   error // of the last failure, until the Renderer is back
	never bool  // don't try it again
	fails int
	after time.Time // of the last failure, when to try again
}

// renderTrouble returns where the failures of ww's Renderer are noted.
func (ww *wlWindow) renderTrouble() *renderTrouble {
	if ww.parent == nil {
		return &ww.gpu.renderTrouble
	}
	top := ww.parent
	for top.parent != nil {
		top = top.parent
	}
	return &top.gpu.popups
}

// renderDisplay returns the Renderer's side of the connection, or nil without
// one for Wayland.
func (b *wlBackend) renderDisplay(r Renderer) render.Display {
	k := r.WindowRenderer()
	if d, ok := b.renderers[k]; ok {
		return d
	}
	var d render.Display
	if k.Wayland != nil {
		d = k.Wayland(b.reg)
	}
	if b.renderers == nil {
		b.renderers = map[*render.Renderer]render.Display{}
	}
	b.renderers[k] = d
	return d
}

// dropRenderer closes r's side of the connection when no window uses it any
// more: the graphics card and what runs its driver aren't kept for nothing.
func (b *wlBackend) dropRenderer(r Renderer) {
	k := r.WindowRenderer()
	for _, ww := range b.windows {
		if o := ww.w.renderer; o != nil && o.WindowRenderer() == k {
			return
		}
	}
	if d := b.renderers[k]; d != nil {
		d.Close()
	}
	delete(b.renderers, k)
}

// startRender changes ww to its Renderer if that is ready.
func (ww *wlWindow) startRender() bool {
	g := &ww.gpu
	decorated := ww.ownFrame() && ww.popup == nil
	if g.r != nil {
		if g.decorated == decorated && (g.alpha || !ww.w.translucent) {
			return true
		}
		ww.stopRender() // its pictures are of the wrong kind
	}
	z := ww.renderTrouble()
	if ww.w.renderer == nil || z.never || ww.roleless() || time.Now().Before(z.after) {
		return false
	}
	d := ww.b.renderDisplay(ww.w.renderer)
	if d == nil {
		z.err = errors.New("window: the Renderer doesn't work on this system")
		z.never = true
		return false
	}
	g.alpha = g.alpha || ww.w.translucent
	r, err := d.NewWindow(ww.surface, render.WindowOptions{
		Translucent: g.alpha, Decorated: decorated,
	})
	if err != nil {
		ww.renderFailed(err)
		return false
	}
	g.r, g.decorated, g.fresh, z.err = r, decorated, true, nil // nil and nil while it is being readied
	return r != nil
}

// stopRender goes back to the CPU renderer.
func (ww *wlWindow) stopRender() {
	g := &ww.gpu
	if g.r != nil {
		g.r.Close()
	}
	g.r, g.canvas, g.waiting, g.border, g.fresh = nil, nil, false, nil, g.fresh || g.r != nil
}

// renderFailed has the CPU renderer draw the window for now, or for good.
func (ww *wlWindow) renderFailed(err error) {
	g := &ww.gpu
	had := g.r != nil
	ww.stopRender()
	z, now := ww.renderTrouble(), time.Now()
	if now.Sub(z.after) > renderForgive {
		z.fails = 0
	}
	if !errors.Is(err, render.ErrBusy) {
		z.fails++
	}
	z.err, z.never = err, z.fails > renderFails || errors.Is(err, render.ErrUnsupported)
	z.after = now.Add(renderPause)
	if had {
		// What was drawn last may never have been shown.
		ww.redraw()
	}
}

// redraw asks the app for a new frame.
func (ww *wlWindow) redraw() {
	w := ww.w
	fw, fh := w.FramebufferSize()
	ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	w.wantFrame()
}

// renderLayout returns the size of the buffer and the place of the content
// in it, as a Renderer takes them.
func (ww *wlWindow) renderLayout() (size image.Point, content image.Rectangle) {
	fw, fh, m, t, bw, bh := ww.bufferLayout()
	return image.Pt(bw, bh), image.Rect(m, m+t, m+fw, m+t+fh)
}

// renderReady reports whether ww's Renderer has a buffer for the next
// frame, or it failed and the CPU renderer draws.
func (ww *wlWindow) renderReady() bool {
	g := &ww.gpu
	if g.r == nil || g.canvas != nil {
		return true
	}
	size, _ := ww.renderLayout()
	ok, err := g.r.Ready(size)
	if err != nil {
		ww.renderFailed(err)
		return true
	}
	g.waiting = !ok
	return ok
}

// pollRender makes windows ready for a frame that waited for a buffer.
func (b *wlBackend) pollRender() {
	for _, ww := range b.windows {
		if ww.gpu.waiting && ww.renderReady() {
			ww.w.frameReady = true
		}
	}
}

func (ww *wlWindow) beginFrame() FrameCanvas {
	g := &ww.gpu
	g.wanted, g.asked = true, true
	if g.canvas != nil {
		if size, at := ww.renderLayout(); size == g.size && at == g.content {
			return g.canvas
		}
		g.r.Drop() // the window has changed; begin again
		g.canvas = nil
	}
	if !ww.startRender() {
		return nil
	}
	// The buffer is there if the app has asked FramePending before.
	for until := time.Now().Add(renderWait); !ww.renderReady(); {
		left := time.Until(until)
		if left <= 0 {
			ww.renderFailed(errors.New("window: the compositor gives no buffer back"))
			break
		}
		if _, err := ww.b.conn.DispatchTimeout(left); err != nil {
			ww.b.app.fail(err)
			return nil
		}
	}
	if g.r == nil {
		return nil
	}
	size, at := ww.renderLayout()
	c, err := g.r.Begin(size, at)
	if err != nil {
		ww.renderFailed(err)
		return nil
	}
	g.canvas, g.size, g.content = c, size, at
	// What the app draws on the canvas doesn't reach the CPU renderer's
	// buffers, whether it is shown or lost: their age says nothing now.
	// A framebuffer that was asked for and not presented is given up too;
	// its buffer may be freed once a frame of the Renderer is shown.
	for _, sb := range ww.buffers {
		sb.frame = 0
	}
	ww.cur = nil
	return c
}

// presentRender is present for a frame of the Renderer.
func (ww *wlWindow) presentRender(damage []gfx.Rect) error {
	g := &ww.gpu
	g.canvas = nil
	if ww.roleless() {
		g.r.Drop()
		return nil
	}
	size, at := ww.renderLayout()
	if size != g.size || at != g.content {
		// The window changed while the frame was drawn, which has the old
		// size: it can't be shown with a border of the new one.
		g.r.Drop()
		ww.redraw()
		return nil
	}
	bw, bh := size.X, size.Y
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
	var pixels []image.Rectangle
	if damage != nil {
		pixels = deviceRects(damage, ww.w.scale, image.Rectangle{Max: at.Size()})
	}
	if err := g.r.End(pixels, border); err != nil {
		ww.renderFailed(err)
		return nil // the next frame is the CPU's
	}
	if ww.remapped || border != nil || g.fresh {
		damage = nil // what the other renderer drew can differ everywhere
	}
	g.fresh = false
	ww.judge(nil, nil)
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
	return nil
}

// deviceRects returns rs in device pixels, rounded outwards and cut to
// bounds. It isn't nil.
func deviceRects(rs []gfx.Rect, scale float64, bounds image.Rectangle) []image.Rectangle {
	out := make([]image.Rectangle, 0, len(rs))
	for _, d := range rs {
		r := image.Rect(int(math.Floor(d.X*scale)), int(math.Floor(d.Y*scale)),
			int(math.Ceil((d.X+d.W)*scale)), int(math.Ceil((d.Y+d.H)*scale))).Intersect(bounds)
		if !r.Empty() {
			out = append(out, r)
		}
	}
	return out
}

func (ww *wlWindow) rendererInfo() RendererInfo {
	g := &ww.gpu
	i := RendererInfo{GPU: g.r != nil, Err: ww.renderTrouble().err}
	if g.r != nil {
		i.Err = nil
	} else if i.Err == nil && !g.wanted && !g.asked && ww.presents > 0 {
		i.Err = ErrNoBeginFrame
	}
	if d := ww.b.renderers[ww.w.renderer.WindowRenderer()]; d != nil {
		i.Card = d.Card()
	}
	return i
}
