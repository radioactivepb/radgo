package widget

import (
	"image"
	"math"
	"strconv"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// DefaultZoomViewMax is the largest zoom of a ZoomView whose MaxZoom
// is 0: 64 view pixels per content unit.
const DefaultZoomViewMax = 64

const (
	zoomStep      = 1.25   // one key press, wheel notch or accessibility step
	zoomPerPixel  = 0.005  // Ctrl+touchpad scroll: e^(this) per pixel
	zoomPanStep   = 48.0   // one wheel notch or arrow key, logical pixels
	zoomNearestAt = 4.0    // device pixels per image pixel from which images are drawn unsmoothed
	zoomGridAt    = 8.0    // device pixels per content unit from which PixelGrid shows
	zoomMaxLines  = 1024.0 // the most grid lines drawn per axis
)

// ZoomView shows a picture or a canvas that the user can zoom, pan and
// (through the app) turn by quarter turns: an image viewer's view, a
// CAD drawing, a document preview, a map.
//
// The content is an image (SetImage) or an app-drawn canvas (SetCanvas)
// with a size in content units: one image pixel each, for an image.
// Zoom is view logical pixels per content unit, so 1 is "100%" (one
// image pixel per logical pixel; at a window scale of 2 that is two
// device pixels). ViewToContent and ContentToView convert between the
// widget's coordinates and content coordinates, for hit testing and
// overlays.
//
// The view starts fitted (FitContain) and keeps its fit while the widget
// is resized, until the view is zoomed or panned; SetFit fits it again.
// Where the zoomed content is larger than the widget it always covers
// it; where it is smaller it is centred.
//
// Input:
//   - Pinch (touchscreen or touchpad), and Ctrl with the wheel or a
//     touchpad scroll, zoom about the pointer. With WheelZooms set, the
//     plain mouse wheel does too.
//   - Otherwise the wheel and touchpad scroll pan (Shift turns the wheel
//     sideways), as does dragging with the left or middle button or a
//     finger, which keeps gliding when lifted. A scroll that cannot pan
//     any further goes to the parent, so a ZoomView inside a ScrollView
//     lets the page scroll.
//   - Double click zooms to 100% about the pointer (to twice the fit
//     when the fit is already 100% or more), or back to the fit (the
//     last SetFit, FitContain by default).
//   - With the keyboard focus: + and - zoom about the centre, 0 fits
//     (the same fit), 1 shows 100%, the arrow keys and Page Up/Down pan,
//     Home shows the top start corner and End the bottom end corner. Keys with Ctrl,
//     Alt or Super are left to the app (Ctrl++ may be its UI zoom).
//
// Content is not mirrored right to left (a picture or a map has no
// reading direction) and the arrow keys pan the way they point; Home
// and End follow the layout direction, so Home shows the top right
// corner in a right-to-left layout.
//
// For assistive technology it is an image (named by Base.Label) whose
// value is the zoom, from the lowest to the highest, read as a
// percentage; increment and decrement zoom in and out a step, and
// setting the value zooms about the centre.
//
// Make one with NewZoomView. Use it from the UI goroutine.
type ZoomView struct {
	Base
	// MinZoom and MaxZoom bound the zoom. A MinZoom of 0 means the zoom
	// that fits the content (FitContain), or 1 when that is larger; a
	// MaxZoom of 0 means DefaultZoomViewMax. The fitted zooms are always
	// allowed, so SetFit works whatever the bounds.
	MinZoom, MaxZoom float64
	// WheelZooms makes the plain mouse wheel (not a touchpad scroll)
	// zoom about the pointer, as image viewers do, instead of panning.
	WheelZooms bool
	// PixelGrid draws a thin grid between content units (image pixels)
	// once each is at least 8 device pixels wide.
	PixelGrid bool
	// OnChange, if set, is called after the user changes the zoom or
	// the pan: by pinch, wheel, scroll, drag, double click, keyboard
	// or an assistive technology request. Read Zoom, Center and Fitted
	// for the new view. It is not called for the app's own calls
	// (SetZoom, ZoomAt, SetCenter, SetFit, SetRotation, SetImage,
	// SetCanvas) or when a resize keeps the view fitted.
	OnChange func()

	img   *gfx.Surface
	paint func(p *Painter, visible gfx.Rect)
	size  Size // content size, in content units

	zoom   float64   // view logical pixels per content unit
	center gfx.Point // the content point at the widget's centre
	rot    int       // quarter turns clockwise, 0 to 3
	fit    Fit
	free   bool // zoomed or panned since the last fit

	dragging  bool
	dragFrom  gfx.Point
	pinchZoom float64 // the zoom when the pinch began, 0 outside a pinch
}

// NewZoomView returns an empty ZoomView. It takes the keyboard focus
// and clips its content.
func NewZoomView() *ZoomView {
	v := &ZoomView{zoom: 1}
	v.SetFocusable(true)
	v.SetClip(true)
	return v
}

// SetImage shows img, with one content unit per image pixel; nil shows
// nothing. A *gfx.Surface is used as it is, without a copy; other
// images are converted. A fitted view fits the new image; a view the
// user zoomed or panned keeps its zoom and centre (clamped), so call
// SetFit to show a new picture whole.
func (v *ZoomView) SetImage(img image.Image) {
	switch s := img.(type) {
	case nil:
		v.img = nil
	case *gfx.Surface:
		v.img = s
	default:
		v.img = gfx.FromImage(s)
	}
	v.paint = nil
	v.size = Size{}
	if v.img != nil {
		v.size = Size{float64(v.img.W), float64(v.img.H)}
	}
	v.contentChanged()
}

// SetCanvas shows content the app draws: paint is called from Paint
// with the painter's origin at the content's top left corner and its
// transform carrying the zoom, the rotation and the window scale, so it
// draws in content units. visible is the part of the content in view
// (content units), for skipping what cannot be seen. Content outside
// the size is clipped. Call Invalidate to have it drawn again. A nil
// paint or an empty size shows nothing. The view is kept as SetImage
// keeps it, so the app can grow a canvas without moving the user's
// view.
func (v *ZoomView) SetCanvas(size Size, paint func(p *Painter, visible gfx.Rect)) {
	if !zfinite(size.W) || !zfinite(size.H) || paint == nil {
		size = Size{}
	}
	v.img, v.paint, v.size = nil, paint, Size{W: max(0, size.W), H: max(0, size.H)}
	v.contentChanged()
}

// ContentSize returns the content's size in content units (image
// pixels), before rotation; zero when there is none.
func (v *ZoomView) ContentSize() Size { return v.size }

func (v *ZoomView) contentChanged() {
	if v.free {
		v.clamp()
	} else {
		v.applyFit()
	}
	v.Relayout()
	v.Invalidate()
	v.accessChanged()
}

// Zoom returns the zoom: view logical pixels per content unit.
func (v *ZoomView) Zoom() float64 { return v.zoom }

// Center returns the content point shown at the widget's centre.
func (v *ZoomView) Center() gfx.Point { return v.center }

// Rotation returns the content's turn, clockwise: 0, 90, 180 or 270
// degrees.
func (v *ZoomView) Rotation() int { return v.rot * 90 }

// Fitted returns the fit the view keeps as the widget is resized and
// true, or false once the view has been zoomed or panned away from it.
func (v *ZoomView) Fitted() (Fit, bool) { return v.fit, !v.free }

// SetFit fits the content into the widget and keeps it fitted while the
// widget is resized, until it is zoomed or panned: FitContain shows it
// whole, FitCover fills the widget with it, and FitNone shows it at
// zoom 1; each centres it. FitFill (which would stretch it) is taken as
// FitContain, as the content's aspect ratio is kept.
func (v *ZoomView) SetFit(f Fit) {
	if f == FitFill || f > FitNone {
		f = FitContain
	}
	v.fit, v.free = f, false
	v.applyFit()
}

// SetZoom zooms to z about the widget's centre, clamped to the zoom
// bounds. NaN and infinities are ignored.
func (v *ZoomView) SetZoom(z float64) {
	b := v.Bounds()
	v.ZoomAt(z, gfx.Point{X: b.W / 2, Y: b.H / 2})
}

// ZoomAt zooms to z, clamped to the zoom bounds, keeping the content
// point under at (widget coordinates) under it, as far as the content
// may move. NaN and infinities are ignored.
func (v *ZoomView) ZoomAt(z float64, at gfx.Point) {
	if !zfinite(z) || !zfinite(at.X) || !zfinite(at.Y) {
		return
	}
	p := v.ViewToContent(at)
	v.zoom = v.clampZoom(z)
	// Move the centre so that p lands on at again.
	q := v.ContentToView(p)
	v.center = v.center.Add(v.unturn(gfx.Point{X: q.X - at.X, Y: q.Y - at.Y}, v.zoom))
	v.free = true
	v.clamp()
	v.Invalidate()
	v.accessChanged()
}

// SetCenter pans so that the content point p (content units) is at the
// widget's centre, as far as the content may move. NaN and infinities
// are ignored.
func (v *ZoomView) SetCenter(p gfx.Point) {
	if !zfinite(p.X) || !zfinite(p.Y) {
		return
	}
	v.center, v.free = p, true
	v.clamp()
	v.Invalidate()
}

// SetRotation turns the content clockwise by deg degrees, rounded to
// the nearest quarter turn (negative turns anticlockwise), keeping the
// centre. A fitted view fits again.
func (v *ZoomView) SetRotation(deg int) {
	q := ((int(math.Round(float64(deg%360)/90)) % 4) + 4) % 4
	if q == v.rot {
		return
	}
	v.rot = q
	if v.free {
		v.zoom = v.clampZoom(v.zoom)
		v.clamp()
	} else {
		v.applyFit()
	}
	v.Relayout()
	v.Invalidate()
	v.accessChanged()
}

// ContentToView returns where the content point p (content units) is
// shown, in the widget's coordinates.
func (v *ZoomView) ContentToView(p gfx.Point) gfx.Point {
	b := v.Bounds()
	d := v.turn(gfx.Point{X: (p.X - v.center.X) * v.zoom, Y: (p.Y - v.center.Y) * v.zoom})
	return gfx.Point{X: b.W/2 + d.X, Y: b.H/2 + d.Y}
}

// ViewToContent returns the content point (content units) shown at p,
// in the widget's coordinates, such as a PointerEvent's Pos. It may be
// outside the content.
func (v *ZoomView) ViewToContent(p gfx.Point) gfx.Point {
	b := v.Bounds()
	return v.center.Add(v.unturn(gfx.Point{X: p.X - b.W/2, Y: p.Y - b.H/2}, v.zoom))
}

// turn rotates a view-space vector by the content's rotation.
func (v *ZoomView) turn(d gfx.Point) gfx.Point {
	switch v.rot {
	case 1:
		return gfx.Point{X: -d.Y, Y: d.X}
	case 2:
		return gfx.Point{X: -d.X, Y: -d.Y}
	case 3:
		return gfx.Point{X: d.Y, Y: -d.X}
	}
	return d
}

// unturn maps a view vector d back to content units at zoom z.
func (v *ZoomView) unturn(d gfx.Point, z float64) gfx.Point {
	if !(z > 0) {
		z = 1 // the zero ZoomView
	}
	d = gfx.Point{X: d.X / z, Y: d.Y / z}
	switch v.rot {
	case 1:
		return gfx.Point{X: d.Y, Y: -d.X}
	case 2:
		return gfx.Point{X: -d.X, Y: -d.Y}
	case 3:
		return gfx.Point{X: -d.Y, Y: d.X}
	}
	return d
}

// turnedSize is the content's size as shown, before zoom.
func (v *ZoomView) turnedSize() Size {
	if v.rot%2 == 1 {
		return Size{W: v.size.H, H: v.size.W}
	}
	return v.size
}

// fitZoom returns the zoom that fits the content into the widget by f,
// or 0 when there is no content or no room.
func (v *ZoomView) fitZoom(f Fit) float64 {
	s, b := v.turnedSize(), v.Bounds()
	if s.W <= 0 || s.H <= 0 || b.W <= 0 || b.H <= 0 {
		return 0
	}
	switch f {
	case FitNone:
		return 1
	case FitCover:
		return max(b.W/s.W, b.H/s.H)
	}
	return min(b.W/s.W, b.H/s.H)
}

// zoomUnsized is the least zoom while the widget or its content has no
// size.
const zoomUnsized = 1e-6

// zoomRange returns the zoom bounds in force.
func (v *ZoomView) zoomRange() (lo, hi float64) {
	lo, hi = v.MinZoom, v.MaxZoom
	fc, fv := v.fitZoom(FitContain), v.fitZoom(FitCover)
	if !(lo > 0) || math.IsInf(lo, 0) {
		switch {
		case fc > 0:
			lo = min(fc, 1)
		case v.rect.Empty() || v.size.W <= 0 || v.size.H <= 0:
			// The fit is not known yet: a zoom set now, to restore a
			// saved view, is kept for Arrange to clamp once it is.
			lo = zoomUnsized
		default:
			lo = 1
		}
	}
	if !(hi > 0) || math.IsInf(hi, 0) {
		hi = DefaultZoomViewMax
	}
	if fc > 0 {
		lo = min(lo, fc)
		hi = max(hi, fv, 1)
	}
	return lo, max(lo, hi)
}

func (v *ZoomView) clampZoom(z float64) float64 {
	lo, hi := v.zoomRange()
	return max(lo, min(hi, z))
}

// applyFit sets the zoom and centre of the fit.
func (v *ZoomView) applyFit() {
	z, c := v.zoom, gfx.Point{X: v.size.W / 2, Y: v.size.H / 2}
	if f := v.fitZoom(v.fit); f > 0 {
		z = f
	}
	if z != v.zoom || c != v.center {
		v.zoom, v.center = z, c
		v.Invalidate()
		v.accessChanged()
	}
}

// clamp moves the centre so that the content covers the widget along
// each axis where it is larger and is centred where it is not.
func (v *ZoomView) clamp() {
	b := v.Bounds()
	if v.size.W <= 0 || v.size.H <= 0 {
		v.center = gfx.Point{}
		return
	}
	// The content's box in view coordinates.
	a := v.ContentToView(gfx.Point{})
	c := v.ContentToView(gfx.Point{X: v.size.W, Y: v.size.H})
	x0, x1 := min(a.X, c.X), max(a.X, c.X)
	y0, y1 := min(a.Y, c.Y), max(a.Y, c.Y)
	shift := func(lo, hi, view float64) float64 {
		if hi-lo <= view {
			return (view-(hi-lo))/2 - lo // centre
		}
		if lo > 0 {
			return -lo
		}
		if hi < view {
			return view - hi
		}
		return 0
	}
	s := gfx.Point{X: shift(x0, x1, b.W), Y: shift(y0, y1, b.H)}
	if s.X != 0 || s.Y != 0 {
		// Moving the picture by s moves the centre the other way.
		v.center = v.center.Sub(v.unturn(s, v.zoom))
	}
}

// --- user edits ---

type zoomState struct {
	zoom   float64
	center gfx.Point
	free   bool
}

func (v *ZoomView) state() zoomState { return zoomState{v.zoom, v.center, v.free} }

// zoomSameEps is how far, in view logical pixels, the centre may move
// and still count as not moved: clamping leaves rounding error (~1e-14)
// on the centre, which must not count as a pan.
const zoomSameEps = 1e-6

// sameView reports whether the view shows what it showed at was: the
// same zoom, and the centre moved by less than zoomSameEps view pixels.
func (v *ZoomView) sameView(was zoomState) bool {
	if math.Abs(v.zoom-was.zoom) > 1e-12*math.Max(v.zoom, was.zoom) {
		return false
	}
	d := v.center.Sub(was.center)
	return math.Hypot(d.X, d.Y)*v.zoom < zoomSameEps
}

// settle puts back was's zoom and centre if the view did not really
// move, so rounding error neither drifts nor counts as an edit, and
// reports whether it did.
func (v *ZoomView) settle(was zoomState) bool {
	if !v.sameView(was) {
		return false
	}
	v.zoom, v.center = was.zoom, was.center
	return true
}

// edited calls OnChange if a user edit changed the view from was.
func (v *ZoomView) edited(was zoomState) bool {
	v.settle(was)
	if v.state() == was {
		return false
	}
	v.accessChanged()
	if v.OnChange != nil {
		v.OnChange()
	}
	return true
}

// panAxes: a finger pans a picture that reaches past the view (touch.go).
func (v *ZoomView) panAxes() (x, y bool) {
	if v.size.W <= 0 || v.size.H <= 0 {
		return false, false
	}
	a := v.ContentToView(gfx.Point{})
	c := v.ContentToView(gfx.Point{X: v.size.W, Y: v.size.H})
	b := v.Bounds()
	return math.Abs(c.X-a.X) > b.W+0.5, math.Abs(c.Y-a.Y) > b.H+0.5
}

// userZoom zooms by factor k about at and reports whether the view
// changed.
func (v *ZoomView) userZoom(k float64, at gfx.Point) bool {
	if v.size.W <= 0 || v.size.H <= 0 || !zfinite(k) || k <= 0 {
		return false
	}
	was := v.state()
	v.ZoomAt(v.zoom*k, at)
	if v.settle(was) {
		v.free = was.free // nothing moved: a fitted view stays fitted
	}
	return v.edited(was)
}

// userPan moves the picture by d (view logical pixels; positive moves
// the view right and down over the content) and reports whether it
// moved.
func (v *ZoomView) userPan(d gfx.Point) bool {
	if v.size.W <= 0 || v.size.H <= 0 || !zfinite(d.X) || !zfinite(d.Y) {
		return false
	}
	was := v.state()
	v.center = v.center.Add(v.unturn(d, v.zoom))
	v.clamp()
	if v.settle(was) {
		return false
	}
	v.free = true
	v.Invalidate()
	return v.edited(was)
}

// userFit fits by f, as a user edit.
func (v *ZoomView) userFit(f Fit) bool {
	was := v.state()
	v.SetFit(f)
	return v.edited(was)
}

// userCorner pans to the top start (end false) or bottom end corner.
func (v *ZoomView) userCorner(end bool) bool {
	if v.size.W <= 0 || v.size.H <= 0 {
		return false
	}
	right := end != v.rtl()
	// Farther than the content can go; clamp stops it at the edge.
	b := v.Bounds()
	far := v.zoom*(v.size.W+v.size.H) + b.W + b.H
	d := gfx.Point{X: -far, Y: -far}
	if right {
		d.X = far
	}
	if end {
		d.Y = far
	}
	was := v.state()
	v.center = v.center.Add(v.unturn(d, v.zoom))
	v.clamp()
	if v.settle(was) {
		return false
	}
	v.free = true
	v.Invalidate()
	return v.edited(was)
}

// Event handles zooming and panning input (Widget).
func (v *ZoomView) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		return v.pointer(e)
	case *GestureEvent:
		return v.gesture(e)
	case *KeyEvent:
		return v.key(e)
	}
	return false
}

func (v *ZoomView) pointer(e *PointerEvent) bool {
	switch e.Kind {
	case PointerScroll:
		if e.Mods.Has(window.ModCtrl) || (v.WheelZooms && !e.Precise && !e.Mods.Has(window.ModShift)) {
			k := math.Pow(zoomStep, -e.Scroll.Y)
			if e.Precise {
				k = math.Exp(-e.Scroll.Y * 10 * zoomPerPixel) // Scroll is pixels / 10
			}
			v.userZoom(k, e.Pos)
			return true // a zoom gesture never scrolls the page
		}
		d := e.Scroll
		if e.Mods.Has(window.ModShift) && d.X == 0 {
			d.X, d.Y = d.Y, 0
		}
		step := zoomPanStep
		if e.Precise {
			step = 10
		}
		return v.userPan(gfx.Point{X: d.X * step, Y: d.Y * step})
	case PointerDown:
		if e.Button != window.ButtonLeft && e.Button != window.ButtonMiddle {
			return false
		}
		if e.Clicks == 2 && e.Button == window.ButtonLeft {
			v.doubleClick(e.Pos)
		}
		v.setDragging(true)
		v.dragFrom = e.Pos
		return true
	case PointerMove:
		if !v.dragging {
			return false
		}
		d := gfx.Point{X: v.dragFrom.X - e.Pos.X, Y: v.dragFrom.Y - e.Pos.Y}
		v.dragFrom = e.Pos
		v.userPan(d)
		return true
	case PointerUp:
		if v.dragging {
			v.setDragging(false)
			return true
		}
	case PointerCancel:
		v.setDragging(false)
	}
	return false
}

func (v *ZoomView) doubleClick(at gfx.Point) {
	if v.free {
		v.userFit(v.fit)
		return
	}
	z := 1.0
	if f := v.fitZoom(v.fit); f >= 1 {
		z = 2 * f
	}
	v.userZoom(z/v.zoom, at)
}

func (v *ZoomView) gesture(g *GestureEvent) bool {
	switch g.Kind {
	case window.GesturePinchBegin:
		if v.size.W <= 0 || v.size.H <= 0 {
			return false
		}
		v.pinchZoom = v.zoom
		v.setDragging(false)
	case window.GesturePinchUpdate:
		if v.pinchZoom == 0 {
			return false
		}
		s := g.Scale
		if !(s > 0) || math.IsInf(s, 0) {
			s = 1
		}
		was := v.state()
		// The content follows the pinch's centre, then zooms about it.
		v.center = v.center.Sub(v.unturn(g.Delta, v.zoom))
		v.ZoomAt(v.pinchZoom*s, g.Pos)
		if v.settle(was) {
			v.free = was.free
		}
		v.edited(was)
	case window.GesturePinchEnd:
		v.pinchZoom = 0
	default:
		return false
	}
	return true
}

func (v *ZoomView) key(e *KeyEvent) bool {
	if !e.Pressed || commandMods(e) {
		return false
	}
	b := v.Bounds()
	mid := gfx.Point{X: b.W / 2, Y: b.H / 2}
	if (e.Key == window.KeyKP0 || e.Key == window.KeyKP1) && e.NavKey() != e.Key {
		return false // Insert and End: the Root sends the key again as that
	}
	switch e.Key {
	case window.KeyEqual, window.KeyKPAdd:
		v.userZoom(zoomStep, mid)
	case window.KeyMinus, window.KeyKPSubtract:
		v.userZoom(1/zoomStep, mid)
	case window.Key0, window.KeyKP0:
		v.userFit(v.fit)
	case window.Key1, window.KeyKP1:
		if v.size.W > 0 && v.size.H > 0 {
			v.userZoom(1/v.zoom, mid)
		}
	case window.KeyLeft:
		v.userPan(gfx.Point{X: -zoomPanStep})
	case window.KeyRight:
		v.userPan(gfx.Point{X: zoomPanStep})
	case window.KeyUp:
		v.userPan(gfx.Point{Y: -zoomPanStep})
	case window.KeyDown:
		v.userPan(gfx.Point{Y: zoomPanStep})
	case window.KeyPageUp:
		v.userPan(gfx.Point{Y: -b.H * 0.9})
	case window.KeyPageDown:
		v.userPan(gfx.Point{Y: b.H * 0.9})
	case window.KeyHome:
		v.userCorner(false)
	case window.KeyEnd:
		v.userCorner(true)
	default:
		return false
	}
	return true
}

func (v *ZoomView) setDragging(on bool) {
	if v.dragging == on {
		return
	}
	v.dragging = on
	if r := v.Root(); r != nil {
		r.CursorChanged()
	}
}

// Cursor shows a move cursor while the view is dragged (Cursorer).
func (v *ZoomView) Cursor() window.Cursor {
	if v.dragging {
		return window.CursorMove
	}
	return window.CursorDefault
}

// --- layout and paint ---

// Measure asks for the content's size at zoom 1, shrunk to fit within
// c with its aspect ratio kept (Widget). Give the ZoomView Grow, or a
// size, to make it fill a pane.
func (v *ZoomView) Measure(c Constraints) Size {
	s := v.turnedSize()
	if s.W <= 0 || s.H <= 0 {
		return c.Clamp(Size{})
	}
	k := min(1, c.MaxW/s.W, c.MaxH/s.H)
	return c.Clamp(Size{s.W * k, s.H * k})
}

// Arrange keeps a fitted view fitted, and the content placed, at the
// widget's new size (Widget).
func (v *ZoomView) Arrange() {
	if v.free {
		v.zoom = v.clampZoom(v.zoom)
		v.clamp()
	} else {
		v.applyFit()
	}
	v.Base.Arrange()
}

// Paint draws the content (Widget).
func (v *ZoomView) Paint(p *Painter) {
	b := v.Bounds()
	if v.size.W > 0 && v.size.H > 0 && (v.img != nil || v.paint != nil) {
		p.Save()
		p.Clip(b)
		p.Canvas.Concat(v.contentTransform())
		content := gfx.Rect{W: v.size.W, H: v.size.H}
		p.Clip(content)
		dev := v.zoom * p.Scale // device pixels per content unit
		if v.img != nil {
			if dev >= zoomNearestAt {
				p.Canvas.FillRect(content, gfx.Pattern{Image: v.img, Nearest: true})
			} else {
				p.Canvas.DrawImage(v.img, content)
			}
		} else {
			v.paint(p, v.visible())
		}
		p.Restore()
		if v.PixelGrid && dev >= zoomGridAt {
			v.paintGrid(p, dev)
		}
	}
	if v.focused && v.Root() != nil && v.Root().WindowFocused() {
		t := p.Theme
		p.StrokeRound(b, 0, t.FocusWidth, t.Accent.WithAlpha(170))
	}
}

// contentTransform maps content units to the widget's coordinates.
func (v *ZoomView) contentTransform() gfx.Affine {
	b := v.Bounds()
	return gfx.Translate(-v.center.X, -v.center.Y).
		Then(gfx.Scale(v.zoom, v.zoom)).
		Then(gfx.Rotate(float64(v.rot) * math.Pi / 2)).
		Then(gfx.Translate(b.W/2, b.H/2))
}

// visible returns the part of the content in view, in content units.
func (v *ZoomView) visible() gfx.Rect {
	b := v.Bounds()
	a := v.ViewToContent(gfx.Point{})
	c := v.ViewToContent(gfx.Point{X: b.W, Y: b.H})
	x0, y0 := max(0, min(a.X, c.X)), max(0, min(a.Y, c.Y))
	x1, y1 := min(v.size.W, max(a.X, c.X)), min(v.size.H, max(a.Y, c.Y))
	if x1 <= x0 || y1 <= y0 {
		return gfx.Rect{}
	}
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// paintGrid draws a line of one device pixel between the content units
// in view.
func (v *ZoomView) paintGrid(p *Painter, dev float64) {
	vis := v.visible()
	if vis.Empty() {
		return
	}
	b := v.Bounds()
	// Snap each hairline to a device pixel through the painter's own
	// transform: the widget's origin need not be on a device pixel at a
	// fractional scale, so rounding widget coordinates is not enough.
	sx, ex, sy, ey := p.Scale, 0.0, p.Scale, 0.0
	if m := p.Canvas.Transform(); m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 {
		sx, ex, sy, ey = m.A, m.E, m.D, m.F
	}
	col := p.Theme.Border.WithAlpha(110)
	p.Save()
	p.Clip(b)
	draw := func(a, c gfx.Point) {
		pa, pc := v.ContentToView(a), v.ContentToView(c)
		r := gfx.Rect{X: min(pa.X, pc.X), Y: min(pa.Y, pc.Y), W: math.Abs(pc.X - pa.X), H: math.Abs(pc.Y - pa.Y)}
		if r.W < 1/sx {
			r.X, r.W = (math.Round(r.X*sx+ex)-ex)/sx, 1/sx
		}
		if r.H < 1/sy {
			r.Y, r.H = (math.Round(r.Y*sy+ey)-ey)/sy, 1/sy
		}
		p.Fill(r, col)
	}
	if (vis.W+vis.H)*dev > 0 && vis.W <= zoomMaxLines && vis.H <= zoomMaxLines {
		for x := math.Ceil(vis.X); x <= vis.X+vis.W; x++ {
			draw(gfx.Point{X: x, Y: vis.Y}, gfx.Point{X: x, Y: vis.Y + vis.H})
		}
		for y := math.Ceil(vis.Y); y <= vis.Y+vis.H; y++ {
			draw(gfx.Point{X: vis.X, Y: y}, gfx.Point{X: vis.X + vis.W, Y: y})
		}
	}
	p.Restore()
}

// --- accessibility ---

// Access describes the ZoomView as an image whose value is the zoom
// (Accessible).
func (v *ZoomView) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleImage
	lo, hi := v.zoomRange()
	c.Node.Value = &a11y.Value{Min: lo, Max: hi, Now: v.zoom,
		Text: strconv.FormatFloat(math.Round(v.zoom*100), 'f', -1, 64) + "%"}
	c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest zooms on a value or increment/decrement request, as a
// user edit (AccessActor). A value that is NaN or infinite is refused.
func (v *ZoomView) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || v.Disabled() || v.size.W <= 0 || v.size.H <= 0 {
		return false
	}
	b := v.Bounds()
	mid := gfx.Point{X: b.W / 2, Y: b.H / 2}
	switch {
	case r.Kind == a11y.SetValue:
		if !zfinite(r.Number) || r.Number <= 0 {
			return false
		}
		v.userZoom(r.Number/v.zoom, mid)
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		v.userZoom(zoomStep, mid)
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		v.userZoom(1/zoomStep, mid)
	default:
		return false
	}
	return true
}

func zfinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
