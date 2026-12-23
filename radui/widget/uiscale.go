package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// The UI scale zooms the whole interface, as a browser's zoom does:
// text, controls, icons, images, borders and the gaps between them grow
// or shrink together, and less or more fits in the window. It is a
// factor on top of the window's own scale (its monitor's HiDPI factor):
// the Root lays its tree out in a window of the host's logical size
// divided by the UI scale, and paints it at the host's scale times the
// UI scale. Coordinates the Root and its widgets use ("window
// coordinates": Base.WindowRect, PointerEvent.Pos, Layer.Anchor) are
// these zoomed logical pixels; the Root converts at the host boundary
// (pointer, scroll and drop positions, popup windows, the input
// method's caret, accessibility bounds, damage given to the host).

// Limits of the UI scale: SetUIScale clamps to them, and so does the
// product of the user's and the desktop's scale.
const (
	MinUIScale = 0.5
	MaxUIScale = 3.0
)

// zoomSteps are the scales ZoomIn and ZoomOut step through, the ladder
// browsers use.
var zoomSteps = [...]float64{0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3}

// The shortcuts ZoomKeys answers.
var (
	zoomInKey  = window.MustParseShortcut("Primary++")
	zoomOutKey = window.MustParseShortcut("Primary+-")
	zoomOutKP  = window.MustParseShortcut("Primary+KP-")
	resetKey   = window.MustParseShortcut("Primary+0")
	resetKP    = window.MustParseShortcut("Primary+KP0")
)

// SetUIScale sets the user's UI scale (zoom): 1 is the normal size, 1.25
// is a quarter larger. It composes with the window's HiDPI scale and,
// while FollowSystem and FollowTextScale are on, with the desktop's
// text size setting (window.AppearanceEvent.TextScale), so the UI
// shown is the product of the two, limited to MinUIScale..MaxUIScale.
// f is clamped to MinUIScale..MaxUIScale; NaN, infinite, zero and
// negative f mean 1. The Root lays out again at once and repaints at
// the next Frame; OnUIScaleChange is called when the value changed.
//
// The scale applies to the Root's window and its popups (menus,
// dropdown lists, tooltips) alike. The Root does not remember it: save
// it from OnUIScaleChange and set it again on the next start.
func (r *Root) SetUIScale(f float64) {
	if !(f > 0) || math.IsInf(f, 0) {
		f = 1
	}
	f = clampRange(f, MinUIScale, MaxUIScale)
	if f == r.UIScale() {
		return
	}
	r.uiScale = f
	r.zoomChanged()
	if r.OnUIScaleChange != nil {
		r.OnUIScaleChange(f)
	}
}

// UIScale returns the user's UI scale set with SetUIScale (1 when none
// was), without the desktop's text size.
func (r *Root) UIScale() float64 {
	if r.uiScale > 0 {
		return r.uiScale
	}
	return 1
}

// ZoomIn sets the UI scale to the next step up of 50, 67, 75, 80, 90,
// 100, 110, 125, 150, 175, 200, 250 and 300 percent, as browsers do.
// At MaxUIScale it does nothing.
func (r *Root) ZoomIn() {
	cur := r.UIScale()
	for _, s := range zoomSteps {
		if s > cur+1e-9 {
			r.SetUIScale(s)
			return
		}
	}
}

// ZoomOut sets the UI scale to the next step down (see ZoomIn). At
// MinUIScale it does nothing.
func (r *Root) ZoomOut() {
	cur := r.UIScale()
	for i := len(zoomSteps) - 1; i >= 0; i-- {
		if s := zoomSteps[i]; s < cur-1e-9 {
			r.SetUIScale(s)
			return
		}
	}
}

// ResetZoom sets the UI scale back to 1. The desktop's text size, if
// followed, still applies.
func (r *Root) ResetZoom() { r.SetUIScale(1) }

// zoomKey handles the ZoomKeys shortcuts.
func (r *Root) zoomKey(e *KeyEvent) bool {
	if !r.ZoomKeys {
		return false
	}
	ev := window.KeyEvent{Key: e.Key, Pressed: e.Pressed, Mods: e.Mods}
	switch {
	case zoomInKey.Match(ev):
		r.ZoomIn()
	case zoomOutKey.Match(ev), zoomOutKP.Match(ev):
		r.ZoomOut()
	case resetKey.Match(ev), resetKP.Match(ev):
		r.ResetZoom()
	default:
		return false
	}
	return true
}

// setDeskScale applies the desktop's text scale (0 for none).
func (r *Root) setDeskScale(f float64) {
	if !(f > 0) || math.IsInf(f, 0) {
		f = 0
	}
	if f == r.deskScale {
		return
	}
	r.deskScale = f
	r.zoomChanged()
}

// seedDeskScale takes the desktop's text scale from the window's App
// before the first layout, so an app following it does not start at 1
// and jump when the first AppearanceEvent arrives.
func (r *Root) seedDeskScale() {
	if r.hasLook || r.deskScale > 0 {
		return
	}
	if w, ok := r.host.(*window.Window); ok && w.App() != nil {
		if f := w.App().Appearance().TextScale; f > 0 && !math.IsInf(f, 0) {
			r.deskScale = f
		}
	}
}

// zoomChanged lays out again at the new scale.
func (r *Root) zoomChanged() {
	r.needLayout, r.dirty = true, true
	r.Layout()
}

// zoom is the UI scale in effect: the user's times the desktop's text
// scale where followed (FollowSystem, as last acted on, and
// FollowTextScale), within MinUIScale..MaxUIScale.
func (r *Root) zoom() float64 {
	z := r.UIScale()
	if r.deskScale > 0 && r.FollowTextScale && r.following {
		z *= r.deskScale
	}
	return clampRange(z, MinUIScale, MaxUIScale)
}

// scale is the device pixels per logical pixel of the Root's tree: the
// host's scale times the UI scale.
func (r *Root) scale() float64 { return r.host.Scale() * r.zoom() }

// fromHost turns a point in the host's logical pixels into the Root's,
// then moves it by off (a popup's origin, in the Root's pixels).
func (r *Root) fromHost(x, y float64, off gfx.Point) gfx.Point {
	z := r.zoom()
	return gfx.Point{X: x/z + off.X, Y: y/z + off.Y}
}

// toHost turns a rectangle in the Root's logical pixels into the
// host's.
func (r *Root) toHost(rc gfx.Rect) gfx.Rect {
	z := r.zoom()
	return gfx.Rect{X: rc.X * z, Y: rc.Y * z, W: rc.W * z, H: rc.H * z}
}

// zoomAccess scales the geometry of the nodes this build made (listed in
// accChanged) into the host's logical pixels. Shared slices (a text's
// lines and their positions, which widgets may cache) are copied, not
// scaled in place.
func (r *Root) zoomAccess(t *a11y.Tree) {
	z := r.zoom()
	if z == 1 {
		return
	}
	done := make(map[*a11y.Node]bool, len(r.accChanged))
	for _, id := range r.accChanged {
		n := t.Nodes[id]
		if n == nil || done[n] {
			continue
		}
		done[n] = true
		n.Bounds = r.toHost(n.Bounds)
		if s := n.Scroll; s != nil {
			// Made anew by every build, so scaled in place.
			s.X, s.Y, s.Step = s.X*z, s.Y*z, s.Step*z
			s.ViewW, s.ViewH = s.ViewW*z, s.ViewH*z
			s.ContentW, s.ContentH = s.ContentW*z, s.ContentH*z
		}
		if n.Text != nil && len(n.Text.Lines) > 0 {
			tx := *n.Text
			tx.Lines = make([]a11y.TextLine, len(n.Text.Lines))
			for i, ln := range n.Text.Lines {
				ln.Bounds = r.toHost(ln.Bounds)
				xs := make([]float64, len(ln.X))
				for j, x := range ln.X {
					xs[j] = x * z // NaN stays NaN
				}
				ln.X = xs
				tx.Lines[i] = ln
			}
			n.Text = &tx
		}
	}
}
