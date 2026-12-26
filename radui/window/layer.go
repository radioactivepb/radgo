package window

import "errors"

// ErrNoLayerShell is returned by NewWindow for Options.Layer where the desktop
// has no layer surfaces: GNOME and other Wayland compositors without
// zwlr_layer_shell_v1, X11, Windows and macOS. It matches
// errors.ErrUnsupported under errors.Is.
//
// Experimental: new in 1.1.
var ErrNoLayerShell error = unsupportedError("window: the desktop has no layer surfaces")

// errLayerClosed is NewWindow's error when the compositor closes the new
// surface before it was on the screen.
var errLayerClosed = errors.New("window: the desktop closed the new layer surface, as it does without a monitor")

// errLayerNamespace is NewWindow's error for a LayerOptions.Namespace that
// no request can carry.
var errLayerNamespace = errors.New("window: LayerOptions.Namespace is too long")

// maxLayerNamespace bounds LayerOptions.Namespace, in bytes.
const maxLayerNamespace = 1024

// Layer is where a layer surface is in the stack of the desktop
// (LayerOptions.Layer).
//
// Experimental: new in 1.1.
type Layer uint8

const (
	// LayerTop is over the windows, usually under a fullscreen one: panels
	// and docks.
	//
	// Experimental: new in 1.1.
	LayerTop Layer = iota
	// LayerOverlay is over everything, fullscreen windows too: launchers,
	// notifications, on-screen displays.
	//
	// Experimental: new in 1.1.
	LayerOverlay
	// LayerBottom is under the windows and over the background: desktop
	// widgets.
	//
	// Experimental: new in 1.1.
	LayerBottom
	// LayerBackground is the lowest layer: wallpapers.
	//
	// Experimental: new in 1.1.
	LayerBackground
)

// LayerEdges is a set of screen edges (LayerOptions.Anchor), such as
// LayerEdgeTop | LayerEdgeLeft | LayerEdgeRight.
//
// Experimental: new in 1.1.
type LayerEdges uint8

const (
	// LayerEdgeTop is the top edge.
	//
	// Experimental: new in 1.1.
	LayerEdgeTop LayerEdges = 1 << iota
	// LayerEdgeBottom is the bottom edge.
	//
	// Experimental: new in 1.1.
	LayerEdgeBottom
	// LayerEdgeLeft is the left edge.
	//
	// Experimental: new in 1.1.
	LayerEdgeLeft
	// LayerEdgeRight is the right edge.
	//
	// Experimental: new in 1.1.
	LayerEdgeRight
)

// LayerKeyboard says how a layer surface gets the keyboard focus
// (LayerOptions.Keyboard).
//
// Experimental: new in 1.1.
type LayerKeyboard uint8

const (
	// LayerKeyboardNone never gets the focus.
	//
	// Experimental: new in 1.1.
	LayerKeyboardNone LayerKeyboard = iota
	// LayerKeyboardExclusive has the focus for as long as the surface is
	// shown, on LayerTop and LayerOverlay. Give the user a way out, such as
	// Escape.
	//
	// Experimental: new in 1.1.
	LayerKeyboardExclusive
	// LayerKeyboardOnDemand gets it as an ordinary window does, such as
	// with a click. A compositor with a layer-shell older than version 4
	// doesn't know it, and the surface never gets the focus there, as with
	// LayerKeyboardNone.
	//
	// Experimental: new in 1.1.
	LayerKeyboardOnDemand
)

// LayerOptions make a window a layer surface (Options.Layer): a part of the
// desktop itself, such as a launcher, a panel or a wallpaper, that the app
// places on the screen, instead of a window that the window manager does.
// See "Layer surfaces" in the package doc. The zero value is a surface in
// the middle of the screen, on LayerTop, without the keyboard focus.
//
// Experimental: new in 1.1.
type LayerOptions struct {
	// Layer is what the surface is above and below.
	//
	// Experimental: new in 1.1.
	Layer Layer
	// Anchor are the edges of the screen that the surface sticks to. Along
	// a side with neither or both of its edges it is centered. With both
	// edges and an Options.Width or Height of 0 it fills that side.
	//
	// Experimental: new in 1.1.
	Anchor LayerEdges
	// ExclusiveZone is how many logical units from the anchored edge other
	// windows keep clear, for a panel. With 0 the surface keeps clear of
	// what panels have reserved; with -1 it ignores them and goes up to the
	// edge of the screen.
	//
	// Experimental: new in 1.1.
	ExclusiveZone int
	// Keyboard is how the surface gets the keyboard focus.
	//
	// Experimental: new in 1.1.
	Keyboard LayerKeyboard
	// Namespace tells the compositor what the surface is for, such as
	// "launcher"; users write rules for it. It is Options.AppID when empty,
	// and at most 1024 bytes.
	//
	// Experimental: new in 1.1.
	Namespace string
}

// size is the size to ask the compositor for: 0 along a side that the surface
// fills, and dw or dh for a 0 along any other, where the protocol has none.
func (l *LayerOptions) size(w, h, dw, dh int) (int, int) {
	w, h = max(min(w, maxWindowSide), 0), max(min(h, maxWindowSide), 0)
	if w == 0 && !l.anchored(LayerEdgeLeft|LayerEdgeRight) {
		w = dw
	}
	if h == 0 && !l.anchored(LayerEdgeTop|LayerEdgeBottom) {
		h = dh
	}
	return w, h
}

func (l *LayerOptions) anchored(e LayerEdges) bool { return l.Anchor&e == e }

// layerBackend is a backend that has layer surfaces on some desktops.
type layerBackend interface{ hasLayers() bool }

// layerOptions checks o.Layer and returns o with a copy of it, and without
// what doesn't apply to a layer surface.
func (a *App) layerOptions(o Options) (Options, error) {
	if b, ok := a.be.(layerBackend); !ok || !b.hasLayers() {
		return o, ErrNoLayerShell
	}
	if o.Owner != nil {
		return o, ErrBadOwner
	}
	l := *o.Layer
	if l.Namespace == "" {
		l.Namespace = o.AppID
	}
	if len(l.Namespace) > maxLayerNamespace {
		return o, errLayerNamespace
	}
	l.ExclusiveZone = max(min(l.ExclusiveZone, maxWindowSide), -1)
	o.Layer = &l
	o.Width, o.Height = l.size(o.Width, o.Height, defaultWidth, defaultHeight)
	o.CustomTitleBar, o.Undecorated = false, true
	o.Positioned, o.Maximized, o.SessionName, o.SessionOwnSize = false, false, "", false
	o.MinWidth, o.MinHeight, o.MaxWidth, o.MaxHeight = 0, 0, 0, 0
	return o, nil
}
