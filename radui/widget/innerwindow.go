package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Desk is an area with windows of its own inside it, for tools that
// keep several views open side by side within one window: instruments,
// palettes, a document's parts. Each InnerWindow can be moved by its
// title, resized by its edges, maximized and closed, and the one last
// used is on top. Use App.OpenWindow for windows of the desktop, and
// package widget/dock for panels that dock and float.
//
// Ctrl+F6 and Ctrl+Shift+F6 go to the next and previous window. With a
// window's frame focused (Tab reaches it), the arrows move it, Shift
// and the arrows resize it, Enter maximizes or restores it and Ctrl+W
// closes it. Each window keeps which of its widgets had the focus last,
// and gets it back there, also by a press on its title.
//
// Make one with NewDesk; the zero Desk is not usable. It takes the free
// space of a Row or Column (Grow is 1).
//
// Experimental: new in 1.5, may change in a minor release.
type Desk struct {
	Base
	// opened counts the windows opened, to place each a step further.
	opened int
	// order is the windows as they were opened, for Ctrl+F6.
	order []*InnerWindow
}

// NewDesk returns an empty desk.
//
// Experimental: new in 1.5, may change in a minor release.
func NewDesk() *Desk {
	d := &Desk{}
	d.Grow = 1
	d.clip = true
	return d
}

// Open puts a new window titled title, holding content, on top of the
// others, and gives it the keyboard focus. It is placed a step from the
// last one, as large as its content asks (at least 240 by 160); SetPlace
// puts it elsewhere.
func (d *Desk) Open(title string, content Widget) *InnerWindow {
	w := &InnerWindow{desk: d, title: title, content: content, step: d.opened % 8}
	d.opened++
	w.SetFocusable(true)
	w.clip = true
	w.max = NewIconButton(maximizeIcon, englishStrings.Maximize, func() { w.SetMaximized(!w.maximized) })
	w.cls = NewIconButton(closeIcon, englishStrings.Close, w.userClose)
	w.SetChildren(content, w.max, w.cls)
	d.order = append(d.order, w)
	d.Add(w)
	d.Relayout()
	w.Raise()
	w.takeFocus()
	return w
}

// Windows returns the open windows, from the back to the one on top.
func (d *Desk) Windows() []*InnerWindow {
	out := make([]*InnerWindow, 0, len(d.children))
	for _, c := range d.children {
		if w, ok := c.(*InnerWindow); ok {
			out = append(out, w)
		}
	}
	return out
}

// focusOrder is the windows as they were opened (focusOrderer). The
// order of the children changes as the focus comes into a window, which
// raises it: Shift+Tab would go to and fro between two windows.
func (d *Desk) focusOrder() []Widget {
	out := make([]Widget, 0, len(d.children))
	for _, c := range d.children {
		if w, ok := c.(*InnerWindow); !ok || w.desk != d {
			out = append(out, c)
		}
	}
	for _, w := range d.order {
		out = append(out, w)
	}
	return out
}

// Measure returns the size the Desk wants within c (Widget).
func (d *Desk) Measure(c Constraints) Size {
	return c.Clamp(Size{max(c.MinW, 400), max(c.MinH, 300)})
}

// Arrange places the windows (Widget).
func (d *Desk) Arrange() {
	for _, w := range d.Windows() {
		w.SetRect(w.fit())
	}
}

// Event goes from window to window with Ctrl+F6 (Widget).
func (d *Desk) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || k.Key != window.KeyF6 || len(d.order) == 0 {
		return false
	}
	m := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if m != window.ModCtrl && m != window.ModCtrl|window.ModShift {
		return false
	}
	step := 1
	if m&window.ModShift != 0 {
		step = len(d.order) - 1
	}
	top := d.Windows()
	if len(top) == 0 {
		return false
	}
	i := slices.Index(d.order, top[len(top)-1])
	w := d.order[(i+step)%len(d.order)]
	w.Raise()
	w.takeFocus()
	return true
}

// innerTitle is the height of an InnerWindow's title bar, and
// innerGrip the width of the edges that resize it.
const (
	innerTitle = 32.0
	innerGrip  = 5.0
	innerMinW  = 160.0
	innerMinH  = 80.0
	innerStep  = 8.0 // an arrow key's move
)

// The edges a resize moves.
const (
	edgeLeft = 1 << iota
	edgeRight
	edgeTop
	edgeBottom
)

// InnerWindow is a window inside a Desk: a title bar with maximize and
// close buttons over its content. Desk.Open makes one.
//
// Experimental: new in 1.5, may change in a minor release.
type InnerWindow struct {
	Base
	// OnClose, if set, is asked before the user closes the window: return
	// false to keep it open. Close does not ask.
	OnClose func() bool
	// OnClosed, if set, is called after the window is gone.
	OnClosed func()

	desk      *Desk
	title     string
	content   Widget
	last      Widget // in content, which had the focus last, or nil
	max, cls  *Button
	noClose   bool
	maximized bool
	place     gfx.Rect // in the desk; empty until placed
	step      int      // the place in the cascade

	drag  int       // 0, dragMove or the edges a resize moves
	from  gfx.Point // the pointer at the press, in the desk
	was   gfx.Rect  // the place at the press
	hover int       // the edges under the pointer
	lay   *text.Layout
}

const dragMove = 1 << 4

// Title returns the window's title.
func (w *InnerWindow) Title() string { return w.title }

// SetTitle changes the title.
func (w *InnerWindow) SetTitle(s string) {
	if s != w.title {
		w.title, w.lay = s, nil
		w.Invalidate()
		w.accessChanged()
	}
}

// NoClose reports whether the window has no close button: see SetNoClose.
//
// Experimental: new in 1.6.
func (w *InnerWindow) NoClose() bool { return w.noClose }

// SetNoClose hides the close button, for a window that stays.
func (w *InnerWindow) SetNoClose(no bool) {
	w.noClose = no
	w.cls.SetHidden(no)
	w.Relayout()
}

// Place is where the window is in its Desk, as it was last placed (by
// SetPlace or the user). A maximized window keeps it, to return to.
func (w *InnerWindow) Place() gfx.Rect {
	if w.place.Empty() {
		return w.Rect()
	}
	return w.place
}

// SetPlace moves and sizes the window. The size is at least 160 by 80,
// and a window is kept where its title can still be reached.
func (w *InnerWindow) SetPlace(r gfx.Rect) {
	r.W, r.H = max(r.W, innerMinW), max(r.H, innerMinH)
	w.place = r
	w.relayoutDesk()
}

// Maximized reports whether the window fills its Desk.
func (w *InnerWindow) Maximized() bool { return w.maximized }

// SetMaximized makes the window fill its Desk, or puts it back.
func (w *InnerWindow) SetMaximized(on bool) {
	if on == w.maximized {
		return
	}
	w.maximized = on
	w.hover, w.drag = 0, 0
	w.relabel()
	w.relayoutDesk()
	w.Invalidate()
}

// Raise puts the window on top. The keyboard focus, if it was in
// another window of the desk, comes along.
func (w *InnerWindow) Raise() {
	d := w.desk
	if d == nil {
		return
	}
	i := slices.Index(d.children, Widget(w))
	if i < 0 {
		return
	}
	if i != len(d.children)-1 {
		d.children = append(slices.Delete(d.children, i, i+1), w)
		d.Invalidate()
		d.accessChanged()
	}
	if r := d.Root(); r != nil {
		for f := r.Focus(); f != nil; f = f.WidgetBase().Parent() {
			if o, ok := f.(*InnerWindow); ok && o.desk == d && o != w {
				w.takeFocus()
				break
			}
		}
	}
}

// takeFocus puts the keyboard focus into the window.
func (w *InnerWindow) takeFocus() {
	if r := w.Root(); r != nil {
		r.SetFocus(w.inside())
	}
}

// inside returns what in the window the focus goes to: the widget of its
// content that had it last, or the first that takes it, else the window
// itself.
func (w *InnerWindow) inside() Widget {
	if w.last != nil && canFocus(w.last, w.root) {
		for o := w.last; o != nil; o = o.WidgetBase().parent {
			if o == w.content {
				return w.last
			}
		}
	}
	if f := firstFocusable(w.content); f != nil && !f.WidgetBase().Disabled() {
		return f
	}
	return w
}

// pressedFrame returns what gets the focus by a press on f. The frame of
// an InnerWindow and its buttons leave it in the window's content, where
// the user goes on typing once the window is moved.
func pressedFrame(f Widget) Widget {
	if f == nil {
		return nil
	}
	w, ok := f.(*InnerWindow)
	if !ok {
		if w, ok = f.WidgetBase().parent.(*InnerWindow); !ok || f == w.content {
			return f
		}
	}
	if r := w.root; r.focus != nil && r.focusWithin(w) {
		return r.focus
	}
	return w.inside()
}

// Close removes the window, without asking OnClose.
func (w *InnerWindow) Close() {
	d := w.desk
	if d == nil {
		return
	}
	held := false
	if r := d.Root(); r != nil {
		for f := r.Focus(); f != nil; f = f.WidgetBase().Parent() {
			held = held || f == Widget(w)
		}
	}
	w.desk = nil
	d.order = slices.DeleteFunc(d.order, func(o *InnerWindow) bool { return o == w })
	d.Remove(w)
	if top := d.Windows(); held && len(top) > 0 {
		top[len(top)-1].takeFocus()
	}
	if w.OnClosed != nil {
		w.OnClosed()
	}
}

func (w *InnerWindow) userClose() {
	if w.OnClose == nil || w.OnClose() {
		w.Close()
	}
}

func (w *InnerWindow) relayoutDesk() {
	if w.desk != nil {
		w.desk.Relayout()
	}
}

// relabel names the buttons in the Root's words.
func (w *InnerWindow) relabel() {
	s := stringsOf(w)
	name := s.Maximize
	w.max.Icon = maximizeIcon
	if w.maximized {
		name, w.max.Icon = s.Restore, restoreIcon
	}
	w.max.SetLabel(name)
	w.max.Tooltip = name
	w.max.Invalidate()
	w.cls.SetLabel(s.Close)
	w.cls.Tooltip = s.Close
}

// Attached names the buttons.
func (w *InnerWindow) Attached() { w.relabel() }

func (w *InnerWindow) stringsChanged() { w.relabel() }

// ThemeChanged drops the cached title layout.
func (w *InnerWindow) ThemeChanged() { w.lay = nil }

// fit is where the window goes in the desk now.
func (w *InnerWindow) fit() gfx.Rect {
	desk := w.desk.rect
	if w.maximized {
		return gfx.Rect{W: desk.W, H: desk.H}
	}
	if w.place.Empty() && !desk.Empty() {
		s := MeasureChild(w.content, Loose(Size{max(0, desk.W-2), max(0, desk.H-innerTitle-1)}))
		s = Size{min(max(s.W+2, 240), desk.W), min(max(s.H+innerTitle+1, 160), desk.H)}
		x, y := 16+24*float64(w.step), 16+24*float64(w.step)
		x = clamp(x, 0, max(0, desk.W-s.W))
		if w.desk.rtl() {
			x = max(0, desk.W-s.W-x)
		}
		w.place = gfx.Rect{X: x, Y: clamp(y, 0, max(0, desk.H-s.H)), W: s.W, H: s.H}
	}
	r := w.place
	// Part of the title stays in reach.
	r.X = clamp(r.X, 48-r.W, max(48-r.W, desk.W-48))
	r.Y = clamp(r.Y, 0, max(0, desk.H-innerTitle))
	return r
}

// Arrange places the title buttons and the content (Widget).
func (w *InnerWindow) Arrange() {
	const s = 24.0
	x := w.rect.W - s - 4
	place := func(b *Button) {
		if b.hidden {
			return
		}
		r := gfx.Rect{X: x, Y: (innerTitle - s) / 2, W: s, H: s}
		if w.rtl() {
			r = mirrorX(r, w.rect.W)
		}
		MeasureChild(b, Loose(Size{s, s}))
		b.SetRect(r)
		x -= s + 2
	}
	place(w.cls)
	place(w.max)
	w.content.WidgetBase().SetRect(gfx.Rect{X: 1, Y: innerTitle, W: max(0, w.rect.W-2), H: max(0, w.rect.H-innerTitle-1)})
}

// Overflows reports that the window casts a shadow outside itself.
func (w *InnerWindow) Overflows() bool { return true }

// active reports whether the window is the one on top.
func (w *InnerWindow) active() bool {
	d := w.desk
	return d != nil && len(d.children) > 0 && d.children[len(d.children)-1] == Widget(w)
}

// Paint draws the window's frame and title (Widget).
func (w *InnerWindow) Paint(p *Painter) {
	th := p.Theme
	r := w.Bounds()
	rad := th.Radius + 2
	if !w.maximized {
		p.Shadow(gfx.Rect{X: r.X, Y: r.Y + 3, W: r.W, H: r.H}, rad, 12, th.Shadow)
	}
	p.FillRound(r, rad, th.Surface)
	p.Fill(gfx.Rect{X: 1, Y: innerTitle - 1, W: r.W - 2, H: 1}, th.Border)
	if w.title != "" {
		n := 1.0
		if !w.cls.hidden {
			n = 2
		}
		avail := max(1, r.W-12-n*26-8)
		if w.lay == nil || w.lay.Width > avail || w.lay.Width < avail {
			w.lay = th.Body().Layout(w.title, text.Options{MaxWidth: avail, Truncate: true})
		}
		col := th.TextMuted
		if w.active() {
			col = th.Text
		}
		x := 12.0
		if w.rtl() {
			x = r.W - 12 - w.lay.Width
		}
		p.DrawLayout(w.lay, x, (innerTitle-w.lay.Height)/2, col)
	}
}

// PaintOver draws the border over the content.
func (w *InnerWindow) PaintOver(p *Painter) {
	th := p.Theme
	col := th.Border
	if w.active() {
		col = th.BorderStrong
	}
	rad := th.Radius + 2
	p.StrokeRound(w.Bounds(), rad, 1, col)
	if w.focused && w.Root().WindowFocused() {
		p.FocusRing(w.Bounds().Inset(2), rad)
	}
}

// edges returns the edges a press at p would drag.
func (w *InnerWindow) edges(p gfx.Point) int {
	if w.maximized {
		return 0
	}
	e := 0
	if p.X < innerGrip {
		e |= edgeLeft
	} else if p.X >= w.rect.W-innerGrip {
		e |= edgeRight
	}
	if p.Y < innerGrip {
		e |= edgeTop
	} else if p.Y >= w.rect.H-innerGrip {
		e |= edgeBottom
	}
	return e
}

// Intercepts takes the presses at the window's edges from its content.
func (w *InnerWindow) Intercepts(p gfx.Point) bool { return w.edges(p) != 0 }

// Cursor is the resize arrow over an edge (Cursorer).
func (w *InnerWindow) Cursor() window.Cursor {
	e := w.hover
	if w.drag != 0 && w.drag != dragMove {
		e = w.drag
	}
	switch e {
	case edgeLeft, edgeRight:
		return window.CursorResizeEW
	case edgeTop, edgeBottom:
		return window.CursorResizeNS
	case edgeLeft | edgeTop, edgeRight | edgeBottom:
		return window.CursorResizeNWSE
	case edgeRight | edgeTop, edgeLeft | edgeBottom:
		return window.CursorResizeNESW
	}
	return window.CursorDefault
}

// FocusWithinChanged raises the window the focus came into.
func (w *InnerWindow) FocusWithinChanged(within bool) {
	if within {
		w.Raise()
	}
}

// Event moves and resizes the window (Widget).
func (w *InnerWindow) Event(e Event) bool {
	if w.desk == nil {
		return false // closed, with a press still on its way
	}
	switch e := e.(type) {
	case *PointerEvent:
		// The pointer in the desk's coordinates, which stay put while
		// the window moves.
		at := gfx.Point{X: w.rect.X + e.Pos.X, Y: w.rect.Y + e.Pos.Y}
		switch e.Kind {
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return true
			}
			w.Raise()
			drag := w.edges(e.Pos)
			if drag == 0 && e.Pos.Y < innerTitle {
				if e.Clicks == 2 {
					w.SetMaximized(!w.maximized)
					return true
				}
				if !w.maximized {
					drag = dragMove
				}
			}
			w.drag, w.from, w.was = drag, at, w.rect
		case PointerMove, PointerEnter:
			if w.drag != 0 && w.pressed {
				w.dragTo(at.X-w.from.X, at.Y-w.from.Y)
				return true
			}
			w.setHover(w.edges(e.Pos))
		case PointerLeave:
			w.setHover(0)
		case PointerUp, PointerCancel:
			w.drag = 0
		}
		// The window takes what its content leaves: a press on it does
		// not reach what is behind.
		return e.Kind != PointerScroll
	case *KeyEvent:
		return w.key(e)
	}
	return false
}

func (w *InnerWindow) setHover(e int) {
	if e != w.hover {
		w.hover = e
		if r := w.Root(); r != nil {
			r.CursorChanged()
		}
	}
}

// dragTo moves or resizes by (dx, dy) from where the press found it.
func (w *InnerWindow) dragTo(dx, dy float64) {
	r := w.was
	if w.drag == dragMove {
		r.X, r.Y = r.X+dx, r.Y+dy
	}
	desk := w.desk.rect
	if w.drag&edgeLeft != 0 && w.drag != dragMove {
		dx = clamp(dx, -r.X, r.W-innerMinW)
		r.X, r.W = r.X+dx, r.W-dx
	}
	if w.drag&edgeRight != 0 && w.drag != dragMove {
		r.W = max(innerMinW, r.W+dx)
	}
	if w.drag&edgeTop != 0 && w.drag != dragMove {
		dy = clamp(dy, -r.Y, r.H-innerMinH)
		r.Y, r.H = r.Y+dy, r.H-dy
	}
	if w.drag&edgeBottom != 0 && w.drag != dragMove {
		r.H = max(innerMinH, r.H+dy)
	}
	if w.drag == dragMove {
		r.X = clamp(r.X, 48-r.W, max(48-r.W, desk.W-48))
		r.Y = clamp(r.Y, 0, max(0, desk.H-innerTitle))
	}
	w.SetPlace(r)
}

// key acts on the keys of the focused frame.
func (w *InnerWindow) key(e *KeyEvent) bool {
	if !e.Pressed || !w.focused {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	var dx, dy float64
	switch e.Key {
	case window.KeyLeft:
		dx = -innerStep
	case window.KeyRight:
		dx = innerStep
	case window.KeyUp:
		dy = -innerStep
	case window.KeyDown:
		dy = innerStep
	case window.KeyEnter, window.KeyKPEnter:
		if m != 0 {
			return false
		}
		w.SetMaximized(!w.maximized)
		// The frame keeps the focus and its name: nothing else tells a
		// screen reader what the key did.
		if r := w.Root(); r != nil {
			said := stringsOf(w).Restored
			if w.maximized {
				said = stringsOf(w).Maximized
			}
			r.Announce(said, a11y.Polite)
		}
		return true
	case window.KeyW:
		if m != window.ModCtrl || w.noClose {
			return false
		}
		w.userClose()
		return true
	default:
		return false
	}
	if w.maximized || m != 0 && m != window.ModShift {
		return false
	}
	r := w.rect
	if m == window.ModShift {
		r.W, r.H = r.W+dx, r.H+dy
	} else {
		r.X, r.Y = r.X+dx, r.Y+dy
		r.X = clamp(r.X, 48-r.W, max(48-r.W, w.desk.rect.W-48))
		r.Y = clamp(r.Y, 0, max(0, w.desk.rect.H-innerTitle))
	}
	w.SetPlace(r)
	return true
}

// Access describes the window as a group named by its title.
func (w *InnerWindow) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = w.title
}

// maximizeIcon is a square, restoreIcon two of them.
func maximizeIcon(p *Painter, r gfx.Rect, c gfx.Color) {
	s := r.W * 0.62
	p.StrokeRound(gfx.Rect{X: r.X + (r.W-s)/2, Y: r.Y + (r.H-s)/2, W: s, H: s}, 1, 1.4, c)
}

func restoreIcon(p *Painter, r gfx.Rect, c gfx.Color) {
	s := r.W * 0.5
	x, y := r.X+(r.W-s)/2, r.Y+(r.H-s)/2
	d := r.W * 0.1
	p.StrokeRound(gfx.Rect{X: x - d, Y: y + d, W: s, H: s}, 1, 1.4, c)
	p.Line(x+d, y-d, x+d+s, y-d, 1.4, c)
	p.Line(x+d+s, y-d, x+d+s, y-d+s, 1.4, c)
}
