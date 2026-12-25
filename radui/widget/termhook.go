package widget

import (
	"regexp"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
)

// The hooks package widget/terminal uses (radgo #43, #63): the shared scroll
// bar, the scale a Root paints at, repainting a part of a widget and
// copying scrolled pixels, and FindBar targets registered from outside
// this package.
func init() {
	termhook.NewScrollBar = func(owner any) termhook.ScrollBar {
		return &hookScroll{s: scrollState{owner: owner.(*Base), v: true}}
	}
	termhook.Scale = func(root any) float64 {
		if r, ok := root.(*Root); ok && r != nil && r.host != nil {
			return r.scale()
		}
		return 1
	}
	termhook.Invalidate = func(base any, r gfx.Rect) { base.(*Base).invalidatePart(r) }
	termhook.Scrolled = func(base any, area gfx.Rect, d gfx.Point) bool {
		b := base.(*Base)
		if b.root == nil || b.self == nil || b.rect.Empty() || b.shift != (gfx.Point{}) {
			return false
		}
		return b.root.scrolled(b, area, d)
	}
}

// hookScroll is a termhook.ScrollBar over a vertical scrollState.
type hookScroll struct{ s scrollState }

// SetSizes is termhook.ScrollBar.SetSizes.
func (h *hookScroll) SetSizes(content, view float64) {
	h.s.content = Size{W: 0, H: max(content, 0)}
	h.s.view = Size{W: 0, H: max(view, 0)}
	h.s.clampNow()
}

// Offset is termhook.ScrollBar.Offset.
func (h *hookScroll) Offset() float64 { return h.s.off.Y }

// View is termhook.ScrollBar.View.
func (h *hookScroll) View() float64 { return h.s.view.H }

// Max is termhook.ScrollBar.Max.
func (h *hookScroll) Max() float64 { return h.s.max().Y }

// SetOffset also retargets a running wheel glide, so the glide does not
// pull the offset back.
func (h *hookScroll) SetOffset(y float64) bool {
	h.s.target = h.s.snap(gfx.Point{Y: y})
	return h.s.setOffset(gfx.Point{Y: y})
}

// Move is termhook.ScrollBar.Move: the content moved under the view, and
// the offset goes with it. A glide that is under way aims at a place in
// the content, so its target moves by as much: left where it was, the
// glide would pull the view back, and with lines dropped off the top of
// a full history at every frame it would never arrive. A glide to the
// end stays one to the end: that is not a place in the content.
func (h *hookScroll) Move(y float64) bool {
	before := h.s.off.Y
	toEnd := h.s.target.Y >= h.s.max().Y-0.5
	moved := h.s.setOffset(gfx.Point{Y: y})
	if h.s.stopAnim != nil && !toEnd {
		h.s.target = h.s.snap(gfx.Point{X: h.s.target.X, Y: h.s.target.Y + h.s.off.Y - before})
	}
	return moved
}

// ScrollBy is termhook.ScrollBar.ScrollBy.
func (h *hookScroll) ScrollBy(dy float64, smooth bool) bool {
	return h.s.scrollBy(gfx.Point{Y: dy}, smooth)
}

// Event is termhook.ScrollBar.Event.
func (h *hookScroll) Event(e any) bool {
	pe, ok := e.(*PointerEvent)
	return ok && h.s.event(pe)
}

// Over is termhook.ScrollBar.Over.
func (h *hookScroll) Over(x, y float64) bool { return h.s.barAt(gfx.Point{X: x, Y: y}) != 0 }

// Dragging is termhook.ScrollBar.Dragging.
func (h *hookScroll) Dragging() bool { return h.s.dragBar != 0 }

// Paint is termhook.ScrollBar.Paint.
func (h *hookScroll) Paint(p any) { h.s.paintBars(p.(*Painter)) }

// OnScroll is termhook.ScrollBar.OnScroll.
func (h *hookScroll) OnScroll(f func()) { h.s.onScroll = f }

// OnRepaint is termhook.ScrollBar.OnRepaint.
func (h *hookScroll) OnRepaint(f func()) { h.s.repaint = f }

// Look is termhook.ScrollBar.Look.
func (h *hookScroll) Look() (strip, thumb gfx.Rect, hot, ok bool) {
	_, thumb, ok = h.s.thumb(1)
	return h.s.vbarStrip(h.s.owner.Bounds()), thumb, h.s.hoverBar == 1 || h.s.dragBar == 1, ok
}

// hookFind is the findTarget of a registered termhook.FindTarget. Such
// targets are read only.
type hookFind struct{ t termhook.FindTarget }

func (h hookFind) lines(from int, f func(int, []byte) bool) { h.t.Lines(from, f) }
func (h hookFind) find(re *regexp.Regexp, from int, back bool) (int, int, bool) {
	return findInLines(h, re, from, back)
}
func (h hookFind) length() int                           { return h.t.Length() }
func (h hookFind) text(a, b int) string                  { return h.t.Text(a, b) }
func (h hookFind) selection() (int, int)                 { return h.t.Selection() }
func (h hookFind) show(s, e int)                         { h.t.Show(s, e) }
func (h hookFind) editable() bool                        { return false }
func (h hookFind) replace(int, int, string) bool         { return false }
func (h hookFind) replaceAll(*regexp.Regexp, string) int { return 0 }
func (h hookFind) mark(re *regexp.Regexp, cur [2]int)    { h.t.Mark(re, cur) }
func (h hookFind) watch(f func()) func()                 { return h.t.Watch(f) }
func (h hookFind) widget() Widget                        { w, _ := h.t.Widget().(Widget); return w }

// hookTarget returns the registered target for w, if any.
func hookTarget(w Widget) findTarget {
	for _, f := range termhook.FindTargets {
		if t, ok := f(w); ok && t != nil {
			return hookFind{t}
		}
	}
	return nil
}
