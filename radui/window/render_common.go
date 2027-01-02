package window

import (
	"errors"
	"image"
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Windows with a Renderer: what is the same on every system. A window is
// drawn either by its Renderer or by the CPU renderer, never by both: the
// change is made between two frames.

const (
	// A Renderer that failed on a window gets it back after a while, which
	// doubles each time. Windows can need a minute after it has reset a
	// graphics driver until that works again.
	renderPause = 5 * time.Second
	renderFails = 4
	// After more failures than that it is hardly worth trying, but a window
	// can stay open for weeks, and what was wrong may be over.
	renderRest = 10 * time.Minute
	// A card that has too much to do is tried again for ever, but not more
	// often than that in the end.
	renderLongest = time.Minute
	// Failures count only if they come this soon after each other, which is
	// after the pause. A card that is lost whenever a laptop sleeps comes back
	// every time.
	renderForgive = 5 * time.Minute
	// Without an answer from the compositor for so long, the frame is
	// drawn by the CPU.
	renderWait = time.Second
)

// windowRender is the part of a window that its Renderer draws.
type windowRender struct {
	r render.Window // nil while the CPU renderer draws
	renderTrouble
	// Popups come and go, so what went wrong with the last ones is noted
	// at the window that they belong to.
	popups renderTrouble
	// wanted means that the app draws on canvases: it asked for one before
	// the last frame. asked is the same for the current frame.
	wanted, asked bool
	waiting       bool        // for a picture; frameReady is set when it is there
	canvas        FrameCanvas // of the frame that was begun
	size          image.Point // of that frame's picture
	content       image.Rectangle
	fresh         bool // another renderer drew the last frame, or it failed
}

// renderTrouble is what went wrong with a Renderer.
type renderTrouble struct {
	err   error // of the last failure, until the Renderer is back
	never bool  // don't try it again
	fails int
	busy  int       // failures that don't count, but cost time too
	after time.Time // of the last failure, when to try again
}

// renderHost is a window that can have a Renderer, on any system.
type renderHost interface {
	rendering() *windowRender
	// troubles returns where the failures of the window's Renderer are
	// noted.
	troubles() *renderTrouble
	// newRender asks the Renderer for what draws the window. Nil and nil
	// means that it is being readied.
	newRender() (render.Window, error)
	// renderLayout returns the size of the picture and the place of the
	// content in it.
	renderLayout() (size image.Point, content image.Rectangle)
	// waitRender lets things happen that may make a picture free, for as
	// long as timeout.
	waitRender(timeout time.Duration) error
	// forgetFrames is called when a frame of the Renderer begins: the
	// pictures of the CPU renderer say nothing about later frames.
	forgetFrames()
	// redraw asks the app for a new frame.
	redraw()
}

// startRender changes the window to its Renderer if that is ready.
func startRender(h renderHost) bool {
	g, z := h.rendering(), h.troubles()
	if g.r != nil {
		return true
	}
	if z.never || time.Now().Before(z.after) {
		return false
	}
	r, err := h.newRender()
	if err != nil {
		renderFailed(h, err)
		return false
	}
	g.r, g.fresh, z.err = r, true, nil // nil and nil while it is being readied
	return r != nil
}

// stopRender goes back to the CPU renderer.
func stopRender(h renderHost) {
	g := h.rendering()
	if g.r != nil {
		g.r.Close()
	}
	g.r, g.canvas, g.waiting, g.fresh = nil, nil, false, g.fresh || g.r != nil
}

// renderFailed has the CPU renderer draw the window for now, or for good.
func renderFailed(h renderHost, err error) {
	had := h.rendering().r != nil
	stopRender(h)
	z, now := h.troubles(), time.Now()
	if now.Sub(z.after) > renderForgive {
		z.fails, z.busy = 0, 0
	}
	pause := renderPause
	if !errors.Is(err, render.ErrBusy) {
		if z.fails++; z.fails > renderFails {
			pause = renderRest
		} else {
			pause <<= z.fails - 1
		}
	} else if had {
		// It took so long that the window stood still.
		z.busy++
		pause = min(pause<<min(z.busy-1, 10), renderLongest)
	}
	z.err, z.never = err, errors.Is(err, render.ErrUnsupported)
	z.after = now.Add(pause)
	if had {
		// What was drawn last may never have been shown.
		h.redraw()
	}
}

// renderReady reports whether the Renderer has a picture for the next
// frame, or it failed and the CPU renderer draws.
func renderReady(h renderHost) bool {
	g := h.rendering()
	if g.r == nil || g.canvas != nil {
		return true
	}
	size, _ := h.renderLayout()
	ok, err := g.r.Ready(size)
	if err != nil {
		renderFailed(h, err)
		return true
	}
	g.waiting = !ok
	return ok
}

// renderPoll looks after the Renderer between frames. It reports whether a
// picture is there now that the window has waited for.
func renderPoll(h renderHost) bool {
	g := h.rendering()
	if g.waiting {
		return renderReady(h)
	}
	if g.r != nil && g.canvas == nil {
		if err := g.r.Err(); err != nil {
			renderFailed(h, err)
		} else if c, ok := g.r.(render.ChangingWindow); ok && c.Again() {
			h.redraw()
		}
	}
	return false
}

// beginRender begins a frame of the Renderer. It returns nil if the next one
// is the CPU renderer's. An error is waitRender's.
func beginRender(h renderHost) (FrameCanvas, error) {
	g := h.rendering()
	g.wanted, g.asked = true, true
	if g.canvas != nil {
		if size, at := h.renderLayout(); size == g.size && at == g.content {
			return g.canvas, nil
		}
		g.r.Drop() // the window has changed; begin again
		g.canvas = nil
	}
	if !startRender(h) {
		return nil, nil
	}
	// The picture is there if the app has asked FramePending before.
	for until := time.Now().Add(renderWait); !renderReady(h); {
		left := time.Until(until)
		if left <= 0 {
			renderFailed(h, errors.New("window: the screen gives no picture back"))
			break
		}
		if err := h.waitRender(left); err != nil {
			return nil, err
		}
	}
	if g.r == nil {
		return nil, nil
	}
	size, at := h.renderLayout()
	c, err := g.r.Begin(size, at)
	if err != nil {
		renderFailed(h, err)
		return nil, nil
	}
	g.canvas, g.size, g.content = c, size, at
	h.forgetFrames()
	return c, nil
}

// endRender sends the frame off that the canvas has, in a window with the
// scale. It reports false if there is nothing to show: the window changed or
// the Renderer failed, and the app has been asked for another frame.
func endRender(h renderHost, damage []gfx.Rect, scale float64, border *gfx.Surface) bool {
	g := h.rendering()
	g.canvas = nil
	var pixels []image.Rectangle
	if damage != nil {
		pixels = deviceRects(damage, scale, image.Rectangle{Max: g.content.Size()})
	}
	if err := g.r.End(pixels, border); err != nil {
		renderFailed(h, err)
		return false // the next frame is the CPU's
	}
	return true
}

// staleRender drops the frame that was begun if the window has changed since:
// it has the old size, and can't be shown in the new one.
func staleRender(h renderHost) bool {
	g := h.rendering()
	size, at := h.renderLayout()
	if size == g.size && at == g.content {
		return false
	}
	g.canvas = nil
	g.r.Drop()
	h.redraw()
	return true
}

// renderInfo is Window.RendererInfo. presents says whether the window has
// shown a frame.
func renderInfo(h renderHost, card render.Card, presents bool) RendererInfo {
	g := h.rendering()
	i := RendererInfo{GPU: g.r != nil, Err: h.troubles().err, Card: card.Name, NoHelper: card.NoHelper}
	if g.r != nil {
		if c, ok := g.r.(render.ChangingWindow); ok {
			i.HDR = c.HDR()
		}
		i.Err = nil
	} else if i.Err == nil && !g.wanted && !g.asked && presents {
		i.Err = ErrNoBeginFrame
	}
	return i
}

// renderDisplay is what a Renderer's display has on every system.
type renderDisplay interface {
	Card() render.Card
	Close()
}

// renderDisplays are the displays that a backend's windows have with their
// Renderers. A nil one means that the Renderer doesn't work here.
type renderDisplays[D renderDisplay] map[*render.Renderer]D

// get returns r's display, which open makes the first time.
func (m *renderDisplays[D]) get(r Renderer, open func(*render.Renderer) D) D {
	k := r.WindowRenderer()
	if d, ok := (*m)[k]; ok {
		return d
	}
	if *m == nil {
		*m = renderDisplays[D]{}
	}
	d := open(k)
	(*m)[k] = d
	return d
}

// drop closes r's display unless one of the windows left uses it: the
// graphics card and what runs its driver aren't kept for nothing.
func (m renderDisplays[D]) drop(r Renderer, left []*Window) {
	k := r.WindowRenderer()
	for _, w := range left {
		if w.renderer != nil && w.renderer.WindowRenderer() == k {
			return
		}
	}
	if d, ok := m[k]; ok && any(d) != nil {
		d.Close()
	}
	delete(m, k)
}

func (m renderDisplays[D]) close() {
	for _, d := range m {
		if any(d) != nil {
			d.Close()
		}
	}
}

// card returns what is known of r's graphics card.
func (m renderDisplays[D]) card(r Renderer) render.Card {
	if d, ok := m[r.WindowRenderer()]; ok && any(d) != nil {
		return d.Card()
	}
	return render.Card{}
}

// errRendererSystem is for a Renderer that has no way in for this system.
var errRendererSystem = &rendererSystemError{}

type rendererSystemError struct{}

func (*rendererSystemError) Error() string { return "window: the Renderer doesn't work on this system" }
func (*rendererSystemError) Unwrap() error { return render.ErrUnsupported }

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
