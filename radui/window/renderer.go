package window

import (
	"errors"
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Renderer draws windows in place of the CPU renderer. Package gfx/gpu
// makes one that uses the graphics card. There can be no others: the method
// is between it and this package.
//
// Experimental: new in 0.5.
type Renderer interface {
	WindowRenderer() *render.Renderer
}

// FrameCanvas is what Window.BeginFrame returns to draw a frame on.
//
// Experimental: new in 0.5.
type FrameCanvas interface {
	gfx.Canvas
	// Kept reports whether the canvas began with the pixels of the frame
	// presented last, so that only what changed needs to be drawn.
	// Otherwise the whole frame must be.
	Kept() bool
	// CopyArea copies the pixels in r so that r.Min comes to the place to,
	// in device pixels, whatever the transform and the clip: for
	// scrolling.
	CopyArea(r image.Rectangle, to image.Point)
	// LCDText reports whether masks for subpixel antialiased text (see
	// gfx.Mask) can be shown in colour.
	LCDText() bool
}

// RendererInfo says how a window is drawn (Window.RendererInfo).
//
// Experimental: new in 0.5.
type RendererInfo struct {
	// GPU reports whether the window's Renderer draws it now. Otherwise
	// the CPU renderer does.
	GPU bool
	// Card is the name of the graphics card, once it is known.
	Card string
	// Err says why the window's Renderer doesn't draw it. It is nil when it
	// does, when it hasn't been asked yet or is still being readied, and
	// for a window without a Renderer.
	Err error
}

// canvasBackend is a windowBackend that can draw with a Renderer.
type canvasBackend interface {
	// beginFrame returns nil if the next frame is for the framebuffer.
	beginFrame() FrameCanvas
	rendererInfo() RendererInfo
}

// BeginFrame returns the canvas to draw the next frame on, of the size of
// FramebufferSize, if the window's Renderer draws it, and nil otherwise:
// then draw on Framebuffer. Which one it is can change from frame to frame,
// so ask before each. Present or PresentDamage shows the frame, and the
// canvas isn't valid after that. Package widget does all this by itself.
//
// Only an app that calls BeginFrame has its frames drawn by the Renderer.
//
// Experimental: new in 0.5.
func (w *Window) BeginFrame() FrameCanvas {
	if b, ok := w.be.(canvasBackend); ok && !w.closed && w.renderer != nil {
		return b.beginFrame()
	}
	return nil
}

// RendererInfo says whether the window's Renderer draws it, and why not.
//
// Experimental: new in 0.5.
func (w *Window) RendererInfo() RendererInfo {
	if w.renderer == nil || w.closed {
		return RendererInfo{}
	}
	if b, ok := w.be.(canvasBackend); ok {
		return b.rendererInfo()
	}
	return RendererInfo{Err: errNoRenderer}
}

var errNoRenderer = errors.New("window: only windows on Wayland can have a Renderer")
