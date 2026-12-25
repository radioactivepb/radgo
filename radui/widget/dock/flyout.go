package dock

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// The flyout is the auto-hidden panel that is out: it lies over the
// tree, against its strip, with a header and the panel's content. It
// stays while the focus is in it, so a click elsewhere, Tab past its
// last widget, F6 and the app moving the focus all put it away, as
// Escape does.

// slideTime is how long a flyout takes to come out, with the Root's
// Transitions on.
const slideTime = 150 * time.Millisecond

type flyout struct {
	widget.Base
	d    *Dock
	id   string
	side Side
	full float64 // its width (or height) when all out

	pin, menu, close *widget.Button
	body             widget.Widget
}

func newFlyout(d *Dock, id string) *flyout {
	f := &flyout{d: d, id: id, side: d.m.group(id).edge}
	f.SetFocusable(true)
	f.SetClip(true)
	f.pin = widget.NewIconButton(pinIcon, d.str("Pin"), func() { d.pinByUser([]string{id}) })
	f.menu = widget.NewButton("⋯", func() { f.openMenu() })
	f.menu.Kind = widget.ButtonFlat
	f.menu.SetLabel(d.str("Panel menu"))
	kids := []widget.Widget{}
	if p := d.panels[id]; p != nil && p.Content != nil {
		f.body = p.Content
		kids = append(kids, f.body)
	}
	kids = append(kids, f.pin, f.menu)
	if p := d.panels[id]; p != nil && !p.NoClose {
		f.close = widget.NewIconButton(closeIcon, d.str("Close"), func() { d.closeByUser(id) })
		kids = append(kids, f.close)
	}
	// The body is painted first, but Tab reaches the header after it.
	f.SetChildren(kids...)
	f.ContextMenu = func() []*widget.MenuItem { return d.stripItems(id) }
	return f
}

// pinIcon draws a pushpin.
func pinIcon(p *widget.Painter, r gfx.Rect, c gfx.Color) {
	x := func(v float64) float64 { return r.X + v*r.W }
	y := func(v float64) float64 { return r.Y + v*r.H }
	p.Line(x(0.30), y(0.14), x(0.70), y(0.14), 1.5, c)
	p.Line(x(0.38), y(0.14), x(0.38), y(0.52), 1.5, c)
	p.Line(x(0.62), y(0.14), x(0.62), y(0.52), 1.5, c)
	p.Line(x(0.20), y(0.56), x(0.80), y(0.56), 1.5, c)
	p.Line(x(0.50), y(0.56), x(0.50), y(0.92), 1.5, c)
}

// closeIcon draws a cross.
func closeIcon(p *widget.Painter, r gfx.Rect, c gfx.Color) {
	x := func(v float64) float64 { return r.X + v*r.W }
	y := func(v float64) float64 { return r.Y + v*r.H }
	p.Line(x(0.22), y(0.22), x(0.78), y(0.78), 1.5, c)
	p.Line(x(0.78), y(0.22), x(0.22), y(0.78), 1.5, c)
}

func (f *flyout) openMenu() {
	if r := f.Root(); r != nil {
		r.PopupMenuAt(f.d.stripItems(f.id), f.menu.WindowRect(), window.PopupBelow, nil)
	}
}

func (f *flyout) title() string {
	if p := f.d.panels[f.id]; p != nil {
		return p.Title
	}
	return ""
}

// focusIn gives the focus to the first widget of the content that can
// take it, else to the flyout, unless it is in the flyout already.
func (f *flyout) focusIn() {
	r := f.Root()
	if r == nil || (r.Focus() != nil && isIn(r.Focus(), f)) {
		return
	}
	var to widget.Widget = f
	if f.body != nil {
		if w := tabbable(f.body); w != nil {
			to = w
		}
	}
	r.SetFocus(to)
}

// keepFocus takes the focus, on the next frame, when the widget in the
// flyout that had it was removed (a row deleted by its own button): with
// no focus Escape would not reach the flyout. The removal lays the
// window out, and a focus that was cleared otherwise has put the flyout
// away before that.
func (f *flyout) keepFocus() {
	r := f.Root()
	if r == nil || !f.lostFocus() {
		return
	}
	r.Post(func() {
		if f.Root() == r && f.lostFocus() {
			r.SetFocus(f)
		}
	})
}

// lostFocus reports whether nothing has the focus while the flyout is
// out and no modal layer covers it.
func (f *flyout) lostFocus() bool {
	r := f.Root()
	if f.d.fly != f || r.Focus() != nil {
		return false
	}
	for _, l := range r.Layers() {
		if l.Modal {
			return false
		}
	}
	return true
}

// tabbable returns w, or the first widget in it, that can take the
// focus and is shown and enabled, or nil.
func tabbable(w widget.Widget) widget.Widget {
	b := w.WidgetBase()
	if b.Hidden() || b.Disabled() {
		return nil
	}
	if b.Focusable() {
		return w
	}
	for _, c := range b.Children() {
		if f := tabbable(c); f != nil {
			return f
		}
	}
	return nil
}

func (f *flyout) headerHeight() float64 {
	inf := widget.Constraints{MaxW: math.Inf(1), MaxH: math.Inf(1)}
	h := f.pin.Measure(inf).H
	h = max(h, f.menu.Measure(inf).H)
	if t := f.Theme(); t != nil {
		h = max(h, t.Body().Layout("Ag", text.Options{}).Height+8)
	}
	return math.Ceil(h)
}

// inner returns the flyout's area without the line on its inner side,
// in the flyout's coordinates, at its full size: while it slides, part
// of that lies outside the flyout.
func (f *flyout) inner() gfx.Rect {
	b := f.Bounds()
	switch {
	case f.side == Bottom:
		return gfx.Rect{Y: 1, W: b.W, H: f.full - 1}
	case f.d.left(f.side):
		return gfx.Rect{X: b.W - f.full, W: f.full - 1, H: b.H}
	}
	return gfx.Rect{X: 1, W: f.full - 1, H: b.H}
}

// Measure takes the room it is given (widget.Widget).
func (f *flyout) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: c.MaxH})
}

// Arrange lays out the header, mirrored in a right-to-left layout, and
// gives the content the rest (widget.Widget).
func (f *flyout) Arrange() {
	f.keepFocus()
	in := f.inner()
	h := f.headerHeight()
	rtl := f.Direction() == widget.DirRTL
	at := 0.0 // from the header's end
	place := func(b *widget.Button) {
		if b == nil {
			return
		}
		w := b.Measure(widget.Constraints{MaxW: in.W, MaxH: h}).W
		x := in.X + in.W - at - w
		if rtl {
			x = in.X + at
		}
		b.SetRect(gfx.Rect{X: x, Y: in.Y, W: w, H: h})
		at += w
	}
	place(f.close)
	place(f.menu)
	place(f.pin)
	if f.body != nil {
		f.body.WidgetBase().SetRect(gfx.Rect{X: in.X, Y: in.Y + h, W: in.W, H: max(0, in.H-h)})
	}
}

// Overflows is true: the shadow is drawn outside.
func (f *flyout) Overflows() bool { return true }

// Paint draws the shadow, the background, the header with the title and
// the line on the inner side (widget.Widget).
func (f *flyout) Paint(p *widget.Painter) {
	t := p.Theme
	b := f.Bounds()
	p.Shadow(b, 0, 16, t.Shadow)
	p.Fill(b, t.Window)
	in := f.inner()
	h := f.headerHeight()
	head := gfx.Rect{X: in.X, Y: in.Y, W: in.W, H: h}
	p.Save()
	p.Clip(b)
	p.Fill(head, t.Surface)
	p.Fill(gfx.Rect{X: head.X, Y: head.Y + h - 1, W: head.W, H: 1}, t.Border)
	// The title, cut to the room before the buttons.
	first := f.pin.Rect()
	const pad = 8
	rtl := f.Direction() == widget.DirRTL
	room := first.X - in.X - 2*pad
	if rtl {
		room = in.X + in.W - (first.X + first.W) - 2*pad
	}
	pn := f.d.panels[f.id]
	modified := pn != nil && pn.Modified
	if modified {
		room -= stripIconGp + stripDot
	}
	if room > 0 {
		l := t.Body().Layout(f.title(), text.Options{MaxWidth: room, Truncate: true, Align: text.AlignLeft})
		x := in.X + pad
		if rtl {
			x = in.X + in.W - pad - l.Lines[0].Width
		}
		p.DrawLayout(l, x, in.Y+(h-l.Height)/2, t.Text)
		if modified {
			dx := l.Lines[0].Width + stripIconGp + stripDot/2.
			if rtl {
				dx = -stripIconGp - stripDot/2.
			}
			p.FillCircle(x+dx, in.Y+h/2, stripDot/2., t.Text)
		}
	}
	switch {
	case f.side == Bottom:
		p.Fill(gfx.Rect{W: b.W, H: 1}, t.BorderStrong)
	case f.d.left(f.side):
		p.Fill(gfx.Rect{X: b.W - 1, W: 1, H: b.H}, t.BorderStrong)
	default:
		p.Fill(gfx.Rect{W: 1, H: b.H}, t.BorderStrong)
	}
	p.Restore()
}

// PaintOver draws the focus ring while the flyout itself has the focus
// (no widget of its content took it), around the title's header only: a
// ring around the whole panel after a click on its bare parts would be
// heavy.
func (f *flyout) PaintOver(p *widget.Painter) {
	if f.Focused() && f.Root().WindowFocused() {
		in := f.inner()
		head := gfx.Rect{X: in.X, Y: in.Y, W: in.W, H: f.headerHeight() - 1}
		p.StrokeRound(head, p.Theme.Radius, p.Theme.FocusWidth, p.Theme.Accent.WithAlpha(170))
	}
}

// Event puts the flyout away on Escape, when no widget in it used the
// key, and keeps presses on its bare parts (widget.Widget).
func (f *flyout) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.KeyEvent:
		if e.Pressed && e.Key == window.KeyEscape && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 {
			f.d.conceal(true)
			return true
		}
	case *widget.PointerEvent:
		// A right press goes on, to open the context menu.
		return e.Kind == widget.PointerDown && e.Button == window.ButtonLeft
	}
	return false
}

// FocusWithinChanged puts the flyout away once the focus has left it
// (widget.FocusWithinWatcher).
func (f *flyout) FocusWithinChanged(within bool) {
	if !within && f.d.fly == f {
		f.d.conceal(false)
	}
}

// Access describes the flyout as a group named after its panel
// (widget.Accessible).
func (f *flyout) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = f.title()
	c.Node.Description = f.d.str("Auto-hidden panel")
}

// reveal slides auto-hidden panel id out and gives it the focus.
func (d *Dock) reveal(id string) {
	r := d.Root()
	if r == nil || !d.m.hidden(id) {
		return
	}
	if d.fly == nil || d.fly.id != id {
		d.dropFlyout()
		d.fly = newFlyout(d, id)
		d.setChildren()
		d.Relayout()
		d.startSlide(r)
		d.invalidateStrips()
		d.park() // the flyout there was before
	}
	d.fly.focusIn()
}

// startSlide runs the new flyout's way out; at once without the Root's
// Transitions, or with motion reduced.
func (d *Dock) startSlide(r *widget.Root) {
	d.slide = 1
	if !r.Transitions {
		return
	}
	d.slide = 0
	f := d.fly
	d.slideStop = r.Tween(slideTime, widget.EaseOut, func(t float64) {
		if d.fly == f {
			d.slide = t
			d.Relayout()
		}
	})
}

// dropFlyout takes the flyout out of the dock, leaving the children to
// the caller.
func (d *Dock) dropFlyout() {
	if d.fly == nil {
		return
	}
	if d.slideStop != nil {
		d.slideStop()
		d.slideStop = nil
	}
	f := d.fly
	d.fly = nil
	d.Remove(f)
	f.SetChildren() // the content goes back to its group when pinned
}

// conceal puts the flyout away; with toTab the focus goes to its strip
// tab.
func (d *Dock) conceal(toTab bool) {
	if d.fly == nil {
		return
	}
	id := d.fly.id
	d.dropFlyout()
	d.park()
	d.invalidateStrips()
	if toTab {
		d.focusStripTab(d.Root(), id)
	}
}

func (d *Dock) invalidateStrips() {
	for _, s := range d.strips {
		if s != nil {
			for _, t := range s.tabs {
				t.Invalidate()
			}
		}
	}
}

// flyRect returns the flyout's rectangle in content, the room between
// the strips, and sets its full size.
func (d *Dock) flyRect(content gfx.Rect) gfx.Rect {
	f := d.fly
	room := content.W
	if f.side == Bottom {
		room = content.H
	}
	ext := float64(DefaultSize)
	if g := d.m.group(f.id); g != nil {
		ext = extent(g, f.side)
	}
	// Some of the content stays in reach beside it, where there is room.
	ext = math.Round(max(min(ext, room-2*paneMin), min(room, 2*paneMin)))
	f.full = ext
	out := math.Round(ext * d.slide)
	switch {
	case f.side == Bottom:
		return gfx.Rect{X: content.X, Y: content.Y + content.H - out, W: content.W, H: out}
	case d.left(f.side):
		return gfx.Rect{X: content.X, Y: content.Y, W: out, H: content.H}
	}
	return gfx.Rect{X: content.X + content.W - out, Y: content.Y, W: out, H: content.H}
}
