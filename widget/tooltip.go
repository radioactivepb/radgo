package widget

import "git.radon.win/radon/radui-go/text"

// tooltip is the bubble Root shows for Base.Tooltip.
type tooltip struct {
	Base
	text string
	lay  *text.Layout
}

func newTooltip(s string) *tooltip { return &tooltip{text: s} }

func (t *tooltip) Measure(c Constraints) Size {
	th := t.Theme()
	t.lay = th.Face(Regular, th.FontSize*0.9).Layout(t.text, text.Options{MaxWidth: min(360, c.MaxW-12)})
	return c.Clamp(Size{t.lay.Width + 16, t.lay.Height + 10})
}

func (t *tooltip) Overflows() bool { return true }

func (t *tooltip) Paint(p *Painter) {
	th := p.Theme
	r := t.Bounds()
	p.Shadow(r, 4, 6, th.Shadow)
	p.FillRound(r, 4, th.TooltipBg)
	if t.lay != nil {
		p.DrawLayout(t.lay, 8, 5, th.TooltipText)
	}
}
