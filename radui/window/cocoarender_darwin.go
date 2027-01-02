//go:build darwin

package window

import (
	"image"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Windows with a Renderer on macOS. Its frames come in IOSurfaces, as those
// of the CPU renderer do, and are shown the same way. All of it runs on the
// main thread.

// cocoaRender is the part of a window that its Renderer draws.
type cocoaRender struct {
	windowRender
	alpha bool // r's content can be see-through; it stays so

	bright     bool      // the layer wants to show what is brighter than white
	rangeWas   darwin.ID // its preferredDynamicRange before, a constant
	toneMapWas darwin.ID // and its toneMapMode
}

func (cw *cocoaWindow) rendering() *windowRender { return &cw.gpu.windowRender }

func (cw *cocoaWindow) troubles() *renderTrouble {
	if cw.parent == nil {
		return &cw.gpu.renderTrouble
	}
	top := cw.parent
	for top.parent != nil {
		top = top.parent
	}
	return &top.gpu.popups
}

func (cw *cocoaWindow) newRender() (render.Window, error) {
	b := cw.b
	d := b.renderers.get(cw.w.renderer, func(k *render.Renderer) render.Display {
		if k.Cocoa == nil {
			return nil
		}
		return k.Cocoa(b.wakeRender)
	})
	if d == nil {
		return nil, errRendererSystem
	}
	g := &cw.gpu
	g.alpha = g.alpha || cw.w.translucent
	return d.NewWindow(cocoaLayer{cw}, render.WindowOptions{Translucent: g.alpha})
}

func (cw *cocoaWindow) renderLayout() (size image.Point, content image.Rectangle) {
	fw, fh := cw.w.FramebufferSize()
	size = image.Pt(max(fw, 1), max(fh, 1))
	return size, image.Rectangle{Max: size}
}

// wakeRender is called from any goroutine when a Renderer may be ready.
func (b *cocoaBackend) wakeRender() {
	select {
	case b.renderWake <- struct{}{}:
	default:
	}
	b.wake()
}

func (cw *cocoaWindow) waitRender(timeout time.Duration) error {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-cw.b.renderWake:
	case <-t.C:
	}
	return nil
}

func (cw *cocoaWindow) forgetFrames() {
	clear(cw.frames)
	cw.unlockLast()
	if cw.cur != nil { // asked for and not presented
		cw.cur.Unlock()
		cw.releaseView(cw.cur)
		cw.cur, cw.curView = nil, nil
	}
}

func (cw *cocoaWindow) redraw() {
	w := cw.w
	fw, fh := w.FramebufferSize()
	cw.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	w.wantFrame()
}

// startRender changes cw to its Renderer if that is ready.
func (cw *cocoaWindow) startRender() bool {
	if g := &cw.gpu; g.r != nil && cw.w.translucent && !g.alpha {
		stopRender(cw) // its pictures are of the wrong kind
	}
	return cw.w.renderer != nil && startRender(cw)
}

func (cw *cocoaWindow) beginFrame() FrameCanvas {
	defer darwin.PoolPop(darwin.PoolPush())
	if !cw.startRender() {
		cw.gpu.wanted, cw.gpu.asked = true, true
		return nil
	}
	c, err := beginRender(cw)
	if err != nil {
		cw.b.app.fail(err)
	}
	return c
}

// waitsForFrame reports whether the next frame can't begin yet: it isn't
// time for it, or the card isn't done with those before.
func (cw *cocoaWindow) waitsForFrame() bool { return cw.pace.waiting || cw.gpu.waiting }

// pollRender makes the window ready for a frame that waited for the card, and
// has it drawn again if that was lost.
func (cw *cocoaWindow) pollRender() {
	if renderPoll(cw) && !cw.pace.waiting {
		cw.w.frameReady = true
	}
}

// presentRender is present for a frame of the Renderer.
func (cw *cocoaWindow) presentRender(damage []gfx.Rect) {
	if staleRender(cw) || !endRender(cw, damage, cw.w.scale, nil) {
		return
	}
	cw.presents++
	cw.unlockLast()
	// The CPU renderer's surfaces aren't needed any more.
	for _, s := range cw.surfaces {
		cw.releaseView(s)
		s.Release()
	}
	cw.surfaces, cw.shown = nil, nil
	cw.wait()
}

// showContents makes the IOSurface s what the window shows. again says that
// it already is, and has new pixels. The layer always composites its whole
// contents, so what changed makes no difference.
func (cw *cocoaWindow) showContents(s uintptr, again bool) {
	tx := darwin.Class("CATransaction")
	tx.Send("begin")
	tx.Send("setDisableActions:", true) // no cross-fade between frames
	changed := cw.applyEffects()
	cw.layer.Send("setContentsScale:", cw.w.scale)
	cw.layer.Send("setContents:", darwin.ID(s))
	if again && cw.layer.SendBool("respondsToSelector:", darwin.Sel("setContentsChanged")) {
		cw.layer.Send("setContentsChanged")
	}
	tx.Send("commit")
	if changed {
		cw.win.Send("invalidateShadow") // it follows the pixels of a window that isn't opaque
	}
}

// cocoaLayer is a window's layer for its Renderer.
type cocoaLayer struct{ cw *cocoaWindow }

func (l cocoaLayer) Show(s uintptr) { l.cw.showContents(s, false) }

func (l cocoaLayer) Headroom() (now, most float64) {
	defer darwin.PoolPop(darwin.PoolPush())
	can := func(o darwin.ID, name string) bool { return o.SendBool("respondsToSelector:", darwin.Sel(name)) }
	if !can(l.cw.layer, "setPreferredDynamicRange:") && !can(l.cw.layer, "setWantsExtendedDynamicRangeContent:") {
		return 0, 0 // before macOS 14
	}
	s := l.cw.win.Send("screen")
	if s == 0 {
		return 1, 1
	}
	return s.SendFloat("maximumExtendedDynamicRangeColorComponentValue"), s.SendFloat("maximumPotentialExtendedDynamicRangeColorComponentValue")
}

func (l cocoaLayer) SetBright(on bool) {
	if g := &l.cw.gpu; g.bright != on {
		g.bright = on
		l.cw.applyBright()
	}
}

// applyBright has the layer be as SetBright said.
func (cw *cocoaWindow) applyBright() {
	defer darwin.PoolPop(darwin.PoolPush())
	l, g := cw.layer, &cw.gpu
	can := func(name string) bool { return l.SendBool("respondsToSelector:", darwin.Sel(name)) }
	tx := darwin.Class("CATransaction")
	tx.Send("begin")
	tx.Send("setDisableActions:", true)
	defer tx.Send("commit")
	// swap gives a property another value while g.bright is set.
	swap := func(name, setter, value string, was *darwin.ID) bool {
		v := darwin.Global(value)
		if v == 0 || !can(setter) {
			return false
		}
		if *was == 0 {
			*was = l.Send(name)
		}
		if !g.bright {
			v = *was
		}
		l.Send(setter, v)
		return true
	}
	// macOS 26 has preferredDynamicRange in place of this one, but for a layer
	// with an IOSurface the screen gets no brighter for that alone (a MacBook
	// Air M5 with macOS 27.3). First this one, which may change the other.
	if can("setWantsExtendedDynamicRangeContent:") {
		l.Send("setWantsExtendedDynamicRangeContent:", g.bright)
	}
	swap("preferredDynamicRange", "setPreferredDynamicRange:", "CADynamicRangeHigh", &g.rangeWas)
	// The Renderer has made the picture fit for the screen. From macOS 15 on.
	swap("toneMapMode", "setToneMapMode:", "CAToneMapModeNever", &g.toneMapWas)
}

func (cw *cocoaWindow) rendererInfo() RendererInfo {
	return renderInfo(cw, cw.b.renderers.card(cw.w.renderer), cw.presents > 0)
}
