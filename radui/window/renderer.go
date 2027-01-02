package window

import (
	"errors"
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// Renderer draws windows in place of the CPU renderer. Package gfx/gpu
// makes one that uses the graphics card. An app only passes it on: it can't
// implement it, as the method is between this module's packages, and
// nothing else should call it. It may get more methods.
type Renderer interface {
	WindowRenderer() *render.Renderer // nil for the CPU renderer
}

// CPURenderer returns a Renderer that stands for the CPU renderer, for a
// window that has an Owner and shall not use the owner's Renderer.
func CPURenderer() Renderer { return cpuRenderer{} }

type cpuRenderer struct{}

func (cpuRenderer) WindowRenderer() *render.Renderer { return nil }

// FrameCanvas is what Window.BeginFrame returns to draw a frame on.
//
// Apps receive one and never implement it: unlike gfx.Canvas, it may get
// more methods in a minor release. A type that wraps one, such as to count
// calls, embeds the FrameCanvas, so that it has those too.
type FrameCanvas interface {
	gfx.Canvas
	// Kept reports whether the canvas began with the pixels of the frame
	// presented last, so that only what changed needs to be drawn.
	// Otherwise the whole frame must be.
	Kept() bool
	// CopyArea copies the pixels in r so that r.Min comes to the place to,
	// in device pixels, whatever the transform and the clip: for
	// scrolling. The two places may overlap. It does nothing inside a
	// layer (SaveLayer).
	CopyArea(r image.Rectangle, to image.Point)
	// LCDText reports whether masks for subpixel antialiased text (see
	// gfx.Mask) can be shown in colour.
	LCDText() bool
}

// RendererInfo says how a window is drawn (Window.RendererInfo).
type RendererInfo struct {
	// GPU reports whether the window's Renderer draws it now. Otherwise
	// the CPU renderer does.
	GPU bool
	// Card is the name of the graphics card, once it is known.
	Card string
	// NoHelper says why the card's driver runs inside the app, once the
	// card is known. It is nil when it runs in a process of its own, as it
	// should: then a driver that crashes or hangs doesn't harm the app. An
	// app may want to log it.
	//
	// Experimental: new in 0.7.
	NoHelper error
	// HDR reports whether the window shows HDR video with more light than the
	// screen's white, which needs a Renderer and a screen that can. Package
	// gfx/gpu says when that is.
	//
	// Experimental: new in 1.5.
	HDR bool
	// Err says why the window's Renderer doesn't draw it. It is nil when it
	// does, while it is being readied, and for a window without a Renderer.
	// It is ErrNoBeginFrame if the app doesn't ask for canvases.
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
// canvas isn't valid after that. Calling Framebuffer in between gives the
// canvas up, with all that was drawn on it: the CPU then draws the frame.
// Package widget does all this by itself.
//
// Only an app that calls BeginFrame has its frames drawn by the Renderer.
func (w *Window) BeginFrame() FrameCanvas {
	if b, ok := w.be.(canvasBackend); ok && !w.closed && w.renderer != nil {
		return b.beginFrame()
	}
	return nil
}

// RendererInfo says whether the window's Renderer draws it, and why not.
func (w *Window) RendererInfo() RendererInfo {
	if w.renderer == nil || w.closed {
		return RendererInfo{}
	}
	if b, ok := w.be.(canvasBackend); ok {
		return b.rendererInfo()
	}
	return RendererInfo{Err: errNoRenderer}
}

// ErrNoBeginFrame is RendererInfo's error for a window whose app draws on
// Framebuffer and doesn't call BeginFrame.
var ErrNoBeginFrame = errors.New("window: the app doesn't call BeginFrame, so the CPU draws")

var (
	errNoRenderer    = errors.New("window: windows on X11 can't have a Renderer")
	errRendererPopup = errors.New("window: the CPU draws popups on this system")
)
