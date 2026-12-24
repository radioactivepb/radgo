package widget

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Menus, dropdown lists and tooltips are shown in popup windows when the
// host is a window.Window, so they can extend past the window's edges.
// Their widgets stay in the root's tree, in window coordinates that may
// lie outside the window; only painting and input go through the popup.

// popupWindow is what a root needs from a popup; *window.Window has it.
type popupWindow interface {
	Host
	Position() (x, y int)
	Margin() int
	Reposition(anchor gfx.Rect, side window.PopupSide, width, height int) bool
	Close()
	Closed() bool
}

// popupFactory opens a popup over parent.
type popupFactory func(parent popupWindow, o window.PopupOptions) (popupWindow, error)

func windowPopups(parent popupWindow, o window.PopupOptions) (popupWindow, error) {
	w, ok := parent.(*window.Window)
	if !ok {
		return nil, window.ErrNoPopups
	}
	p, err := w.NewPopup(o)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// popupMargin is the transparent border of a popup that its shadow
// draws into (a menu's: blur 10, dropped by 3).
const popupMargin = 20

// maxPopup bounds a popup's size when the window is smaller.
const maxPopup = 2048

// anchor returns the rectangle a layer attaches to.
func (l *Layer) anchor() gfx.Rect {
	if l.Anchor != (gfx.Rect{}) {
		return l.Anchor
	}
	return gfx.Rect{X: l.Pos.X, Y: l.Pos.Y}
}

// side returns the side the layer goes on: Side, mirrored in a
// right-to-left layer.
func (l *Layer) side() window.PopupSide {
	if l.Widget != nil && l.Widget.WidgetBase().rtl() {
		return l.Side.Mirror()
	}
	return l.Side
}

// wantsPopup reports whether a layer should get its own window.
func (r *Root) wantsPopup(l *Layer) bool {
	return r.NativePopups && r.newPopup != nil && !l.Modal && !l.Center && l.Place == nil && !l.Overlay
}

// nativeLayer returns the layer shown in its own window whose widget is
// top, or nil.
func (r *Root) nativeLayer(top Widget) *Layer {
	for _, l := range r.layers {
		if l.Widget == top && l.native {
			return l
		}
	}
	return nil
}

// layerOfWindow returns the layer shown in w, or nil.
func (r *Root) layerOfWindow(w *window.Window) *Layer {
	for _, l := range r.layers {
		if l.win != nil && l.win == popupWindow(w) {
			return l
		}
	}
	return nil
}

// popupParent picks the window a new popup belongs to: that of the
// topmost popup holding the anchor (a submenu's parent menu), else the
// root's own window.
func (r *Root) popupParent(l *Layer) (parent popupWindow, topGrab bool) {
	a := l.anchor()
	c := gfx.Point{X: a.X + a.W/2, Y: a.Y + a.H/2}
	host, _ := r.host.(popupWindow)
	parent = host
	var grabber popupWindow
	for i := len(r.layers) - 1; i >= 0; i-- {
		x := r.layers[i]
		if x == l || x.win == nil {
			continue
		}
		if x.grab && grabber == nil {
			grabber = x.win
		}
		if parent == host && contains(x.Widget.WidgetBase().WindowRect(), c) {
			parent = x.win
		}
	}
	// A grabbing popup must belong to the topmost grabbing one.
	return parent, grabber == nil || grabber == parent
}

// layoutPopup opens or updates l's popup for content size s and places
// the layer's widget where the popup ended up. It returns false when
// the layer has to be drawn inside the window instead.
//
// The popup window's sizes and places are in the host's logical pixels,
// the Root's times the UI scale.
func (r *Root) layoutPopup(l *Layer, s Size) bool {
	z := r.zoom()
	w, h := int(math.Ceil(s.W*z)), int(math.Ceil(s.H*z))
	anchor := r.toHost(l.anchor())
	if l.win != nil && l.win.Closed() {
		r.popupClosed(l.win)
		l.win = nil
	}
	side := l.side()
	if l.win != nil && (w != l.pw || h != l.ph || side != l.pside) {
		if !l.win.Reposition(anchor, side, w, h) {
			l.win.Close()
			r.popupClosed(l.win)
			l.win = nil
		}
		l.pw, l.ph, l.pside = w, h, side
	}
	if l.win == nil {
		parent, canGrab := r.popupParent(l)
		grab := canGrab && !l.passive && l.Dismiss != nil
		win, err := r.newPopup(parent, window.PopupOptions{
			Anchor: anchor, Side: side, Width: w, Height: h,
			Margin: int(math.Ceil(popupMargin * z)), Grab: grab, Passive: l.passive,
		})
		if err != nil {
			l.native = false
			return false
		}
		l.win, l.grab, l.pw, l.ph, l.pside, l.pdirty = win, grab, w, h, side, true
	}
	x, y := l.win.Position()
	m := float64(l.win.Margin()) / z
	l.origin = gfx.Point{X: float64(x) / z, Y: float64(y) / z}
	// The desktop may make the popup smaller than asked, to fit it on
	// the screen (Wayland's resize constraint adjustment, the screen cap
	// on macOS). The widget then gets the smaller size; a menu scrolls
	// (issue #56).
	if pw, ph := l.win.Size(); pw > 0 && ph > 0 {
		s.W = min(s.W, max(1, float64(pw)/z-2*m))
		s.H = min(s.H, max(1, float64(ph)/z-2*m))
	}
	l.Widget.WidgetBase().SetRect(gfx.Rect{X: l.origin.X + m, Y: l.origin.Y + m, W: s.W, H: s.H})
	return true
}

// closePopup closes l's popup window and those of layers above it that
// belong to it, which the window system needs closed first.
func (r *Root) closePopup(l *Layer) {
	if l.win == nil {
		return
	}
	// popupClosed can run a handler that pops layers, l included: work on
	// a copy, and look at each window again.
	win := l.win
	for _, x := range slices.Backward(slices.Clone(r.layers)) {
		if x == l {
			break
		}
		if w := x.win; w != nil && !w.Closed() && isChildWindow(w, win) {
			w.Close()
			r.popupClosed(w)
		}
	}
	if l.win != win {
		return // closed from inside
	}
	l.win, l.focused = nil, false
	win.Close()
	r.popupClosed(win)
}

// isChildWindow reports whether popup c belongs, through any number of
// popups, to p.
func isChildWindow(c, p popupWindow) bool {
	cw, ok := c.(*window.Window)
	pw, ok2 := p.(*window.Window)
	if !ok || !ok2 {
		return true // test popups: close everything above
	}
	for w := cw.Parent(); w != nil; w = w.Parent() {
		if w == pw {
			return true
		}
	}
	return false
}

// popupWork reports whether a popup needs painting now.
func (r *Root) popupWork() bool {
	for _, l := range r.layers {
		if l.win != nil && l.pdirty && !l.win.FramePending() {
			return true
		}
	}
	return false
}

// framePopups repaints the popups whose content changed. Popups are
// small, so they are always painted whole.
func (r *Root) framePopups() error {
	for _, l := range r.layers {
		if l.win == nil || !l.pdirty || l.win.FramePending() {
			continue
		}
		var c gfx.Canvas
		if fc := beginFrame(l.win); fc != nil {
			c = fc
		} else if fb := l.win.Framebuffer(); fb != nil {
			c = fb
		} else {
			continue
		}
		r.onScreen(c, func() { r.paintPopup(l, c) })
		l.pdirty = false
		r.paints++
		if err := l.win.Present(); err != nil {
			return err
		}
	}
	return nil
}

// popupFocused reports whether one of the root's popups has the keyboard.
func (r *Root) popupFocused() bool {
	for _, l := range r.layers {
		if l.win != nil && l.focused {
			return true
		}
	}
	return false
}

// popupView is the area of native layer l's popup window, shadow
// margin included, in Root coordinates.
func (r *Root) popupView(l *Layer) gfx.Rect {
	z := r.zoom()
	pw, ph := l.win.Size()
	return gfx.Rect{X: l.origin.X, Y: l.origin.Y, W: float64(pw) / z, H: float64(ph) / z}
}

// paintPopup paints layer l's popup onto c, which is the popup's size
// times its scale.
func (r *Root) paintPopup(l *Layer, c gfx.Canvas) {
	z := r.zoom()
	s := l.win.Scale() * z
	view := r.popupView(l)
	p := &Painter{Canvas: c, Text: r.textRenderer(c, l.textLook), Theme: r.theme, Scale: s, shadows: &r.shadows}
	c.Save()
	c.ResetClip()
	c.SetTransform(gfx.Identity)
	c.Clear(gfx.Color{})
	c.SetTransform(gfx.Translate(-l.origin.X, -l.origin.Y).Then(gfx.Scale(s, s)))
	paintTree(p, l.Widget, view)
	c.Restore()
}
