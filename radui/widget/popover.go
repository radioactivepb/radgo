package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// popoverPad is the space between a popover's edge and its content.
const popoverPad = 8

// popover is the floating panel ShowPopover puts content in.
type popover struct {
	Base
	content Widget
	layer   *Layer
	closed  bool
	onClose func()
}

// Measure sizes the popover as its content plus padding on every side.
func (p *popover) Measure(c Constraints) Size {
	in := Constraints{MaxW: c.MaxW - 2*popoverPad, MaxH: c.MaxH - 2*popoverPad}
	s := MeasureChild(p.content, in)
	return c.Clamp(Size{s.W + 2*popoverPad, s.H + 2*popoverPad})
}

// Arrange places the content inside the padding.
func (p *popover) Arrange() {
	r := p.Bounds()
	p.content.WidgetBase().SetRect(gfx.Rect{X: popoverPad, Y: popoverPad, W: r.W - 2*popoverPad, H: r.H - 2*popoverPad})
}

// Overflows reports true: the shadow is drawn past the popover's bounds.
func (p *popover) Overflows() bool { return true }

// Paint draws the popover's shadow, fill and border.
func (p *popover) Paint(pt *Painter) {
	th := pt.Theme
	r := p.Bounds()
	pt.Shadow(r, th.Radius*1.4, 10, th.Shadow)
	pt.FillRound(r, th.Radius*1.4, th.Surface)
	pt.StrokeRound(r, th.Radius*1.4, 1, th.Border)
}

// Event keeps clicks on the panel from reaching what is below.
func (p *popover) Event(e Event) bool {
	_, ok := e.(*PointerEvent)
	return ok
}

// Attached moves the keyboard focus to the first focusable widget in the
// content, at once, so keys that arrive before the next frame go there.
func (p *popover) Attached() {
	r := p.Root()
	var first Widget
	Walk(p.content, func(w Widget) bool {
		b := w.WidgetBase()
		if b.Hidden() || b.Disabled() {
			return false
		}
		if first == nil && b.Focusable() {
			first = w
		}
		return first == nil
	})
	if first != nil {
		r.SetFocus(first)
	}
}

func (p *popover) close() {
	if p.closed {
		return
	}
	p.closed = true
	r := p.Root()
	if r == nil {
		return
	}
	// Pop puts the focus back where it was when the popover opened,
	// if that widget can still take it and the user has not moved it.
	r.Pop(p.layer)
	if p.onClose != nil {
		p.onClose()
	}
}

// ShowPopover shows content in a floating panel on side of the widget,
// such as the calendar of a date picker below its field. The panel takes
// the widget's theme and the keyboard focus (Tab cycles inside it), and
// closes on Escape, on a click outside it, or when close is called; the
// focus then goes back to where it was, as Root.Pop does: only to a
// widget that can still take it, and not when the user moved the focus
// out of the panel. onClose, if set, runs when it closes. It does
// nothing and returns a no-op while the widget is not in a Root.
func (b *Base) ShowPopover(content Widget, side window.PopupSide, onClose func()) (close func()) {
	if b.root == nil || b.self == nil {
		return func() {}
	}
	r := b.root
	p := r.pushPopover(b.self, content, b.WindowRect(), side, onClose)
	r.reanchor(p.layer, b.self, b.WindowRect)
	return p.close
}

// ShowPopoverNear is ShowPopover for a popover next to anchor, a
// rectangle in window coordinates, such as a text caret, instead of
// next to the widget. The panel still belongs to the widget: it takes
// the widget's theme and layout direction.
func (b *Base) ShowPopoverNear(content Widget, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func()) {
	if b.root == nil || b.self == nil {
		return func() {}
	}
	return b.root.showPopover(b.self, content, anchor, side, onClose)
}

// ShowPopoverAt is ShowPopover for a popover next to anchor, a rectangle
// in window coordinates, that belongs to no widget.
func (r *Root) ShowPopoverAt(content Widget, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func()) {
	return r.showPopover(nil, content, anchor, side, onClose)
}

func (r *Root) showPopover(owner, content Widget, anchor gfx.Rect, side window.PopupSide, onClose func()) func() {
	return r.pushPopover(owner, content, anchor, side, onClose).close
}

// pushPopover is showPopover returning the popover it shows.
func (r *Root) pushPopover(owner, content Widget, anchor gfx.Rect, side window.PopupSide, onClose func()) *popover {
	p := &popover{content: content, onClose: onClose}
	p.Add(content)
	p.layer = &Layer{Widget: p, Anchor: anchor, Side: side, Dismiss: p.close, Owner: owner}
	r.Push(p.layer)
	return p
}
