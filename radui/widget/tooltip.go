package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// tooltip is the bubble Root shows for Base.Tooltip.
type tooltip struct {
	Base
	text string
	lay  *text.Layout
	at   float64 // a live tip's window x (showLiveTip)
	// content, if set, is drawn in the bubble in place of text: a live
	// tip from showLiveContent (widget/chart through charthook).
	content Widget
	atY     float64 // a live content tip's window y
}

func newTooltip(s string) *tooltip { return &tooltip{text: s} }

// Measure lays out the text, wrapped at 360 pixels, plus padding.
func (t *tooltip) Measure(c Constraints) Size {
	if t.content != nil {
		s := t.content.Measure(Constraints{MaxW: max(0, min(360, c.MaxW-12)), MaxH: max(0, c.MaxH-10)})
		return c.Clamp(Size{s.W + 16, s.H + 10})
	}
	f := t.Theme().Font(TypeSmall)
	o := text.Options{MaxWidth: min(360, c.MaxW-12)}
	t.lay = f.Layout(t.text, o)
	if w := widestLine(t.lay); w < t.lay.Width {
		o.MaxWidth = w // a right-to-left text aligns in no more than it needs
		t.lay = f.Layout(t.text, o)
	}
	return c.Clamp(Size{t.lay.Width + 16, t.lay.Height + 10})
}

// widestLine is the width of lay's widest line: its natural width.
// Layout.Width is the whole MaxWidth where a right-to-left paragraph is
// aligned in it.
func widestLine(lay *text.Layout) float64 {
	w := 0.0
	for _, l := range lay.Lines {
		w = max(w, l.Width)
	}
	return w
}

// Arrange places the content, if any, inside the padding.
func (t *tooltip) Arrange() {
	if t.content != nil {
		t.content.WidgetBase().SetRect(gfx.Rect{X: 8, Y: 5, W: max(0, t.rect.W-16), H: max(0, t.rect.H-10)})
	}
}

// Overflows reports true: the shadow is drawn past the bubble's bounds.
func (t *tooltip) Overflows() bool { return true }

// Paint draws the bubble's shadow, fill and text.
func (t *tooltip) Paint(p *Painter) {
	th := p.Theme
	r := t.Bounds()
	p.Shadow(r, 4, 6, th.Shadow)
	p.FillRound(r, 4, th.TooltipBg)
	if t.content == nil && t.lay != nil {
		p.DrawLayout(t.lay, 8, 5, th.TooltipText)
	}
}

// showLiveTip shows s in the tooltip bubble at once, centred on window
// x above owner (below it where there is no room above), as a SeekBar
// shows the time under the pointer. Called again for the same owner it
// changes the text and moves the bubble. It goes the way of any
// tooltip: on a press, a key, the pointer leaving owner, or owner
// leaving the tree.
func (r *Root) showLiveTip(owner Widget, s string, x float64) {
	if l := r.tipLayer; l != nil && r.tipFor == owner {
		if tip, ok := l.Widget.(*tooltip); ok {
			if tip.text != s {
				tip.text, tip.lay = s, nil
			}
			tip.at = x
			tip.Relayout()
			return
		}
	}
	r.hideTooltip()
	tip := newTooltip(s)
	tip.at = x
	r.tipFor = owner
	r.tipLayer = &Layer{Widget: tip, passive: true, Owner: owner, Place: func(sz, _ Size) gfx.Point {
		wr := owner.WidgetBase().WindowRect()
		y := wr.Y - sz.H - 4
		if y < 0 {
			y = wr.Y + wr.H + 4
		}
		return gfx.Point{X: tip.at - sz.W/2, Y: y}
	}}
	r.Push(r.tipLayer)
}

// showLiveContent shows content, a widget that takes no input, in the
// tooltip bubble at once, centred on window point at and above it
// (below it where there is no room above), kept inside the window
// sideways. s is the content as text, the bubble's accessible name.
// Called again for the same owner it swaps the content and moves the
// bubble. It goes the way of any tooltip, as showLiveTip's does.
// widget/chart calls it through charthook.ShowTip.
func (r *Root) showLiveContent(owner, content Widget, s string, at gfx.Point) {
	const gap = 12 // between the point and the bubble
	if l := r.tipLayer; l != nil && r.tipFor == owner {
		if tip, ok := l.Widget.(*tooltip); ok && tip.content != nil {
			if tip.content != content {
				tip.content = content
				tip.SetChildren(content)
			}
			tip.text = s
			tip.at, tip.atY = at.X, at.Y
			tip.Relayout()
			return
		}
	}
	r.hideTooltip()
	tip := &tooltip{text: s, content: content, at: at.X, atY: at.Y}
	tip.SetChildren(content)
	r.tipFor = owner
	r.tipLayer = &Layer{Widget: tip, passive: true, Owner: owner, Place: func(sz, win Size) gfx.Point {
		y := tip.atY - sz.H - gap
		if y < 0 {
			y = tip.atY + gap
		}
		x := max(0, min(tip.at-sz.W/2, win.W-sz.W))
		return gfx.Point{X: x, Y: y}
	}}
	r.Push(r.tipLayer)
}

// liveTipShown reports whether owner's live tip is up.
func (r *Root) liveTipShown(owner Widget) bool {
	return r.tipLayer != nil && r.tipFor == owner
}

// hideLiveTip hides the tooltip bubble if owner shows it.
func (r *Root) hideLiveTip(owner Widget) {
	if r.tipFor == owner {
		r.hideTooltip()
	}
}
