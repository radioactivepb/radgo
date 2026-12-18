package widget

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// tooltip is the bubble Root shows for Base.Tooltip.
type tooltip struct {
	Base
	text string
	lay  *text.Layout
	at   float64 // a live tip's window x (showLiveTip)
}

func newTooltip(s string) *tooltip { return &tooltip{text: s} }

// Measure lays out the text, wrapped at 360 pixels, plus padding.
func (t *tooltip) Measure(c Constraints) Size {
	th := t.Theme()
	t.lay = th.Font(TypeSmall).Layout(t.text, text.Options{MaxWidth: min(360, c.MaxW-12)})
	return c.Clamp(Size{t.lay.Width + 16, t.lay.Height + 10})
}

// Overflows reports true: the shadow is drawn past the bubble's bounds.
func (t *tooltip) Overflows() bool { return true }

// Paint draws the bubble's shadow, fill and text.
func (t *tooltip) Paint(p *Painter) {
	th := p.Theme
	r := t.Bounds()
	p.Shadow(r, 4, 6, th.Shadow)
	p.FillRound(r, 4, th.TooltipBg)
	if t.lay != nil {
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
