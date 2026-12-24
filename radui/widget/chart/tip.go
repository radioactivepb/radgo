package chart

import (
	"strconv"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/charthook"
	"git.radon.win/radon/radgo/radui/widget/internal/fonthook"
)

// tipRow is one line of a chart tooltip: text, after a colour swatch
// when swatch is set.
type tipRow struct {
	color  gfx.Color
	swatch bool
	text   string
}

// maxTipRows is the most series lines a tooltip shows; the rest are
// counted in a last "+N" line.
const maxTipRows = 8

// tipContent is what charts show in the tooltip bubble: lines with
// colour swatches. It takes no input.
type tipContent struct {
	widget.Base
	rows   []tipRow
	lays   []*text.Layout
	hooked bool // release is known to the widget
}

// release drops the laid-out rows; Measure lays them out again.
func (t *tipContent) release() { t.lays = nil }

const (
	tipSwatch = 8 // swatch size, logical pixels
	tipGap    = 6 // between swatch and text
	tipLead   = 2 // between lines
)

// set replaces the rows, keeping at most maxTipRows rows with swatches
// and counting the rest in a "+N" line.
func (t *tipContent) set(rows []tipRow) {
	n := 0
	cut := len(rows)
	for i, r := range rows {
		if r.swatch {
			n++
			if n > maxTipRows {
				cut = i
				break
			}
		}
	}
	if cut < len(rows) {
		more := 0
		for _, r := range rows[cut:] {
			if r.swatch {
				more++
			}
		}
		rows = append(rows[:cut:cut], tipRow{text: "+" + strconv.Itoa(more)})
	}
	t.rows = append(t.rows[:0], rows...)
	t.lays = nil
	t.Relayout()
}

// text returns the rows' text, one per line, for tests and speech.
func (t *tipContent) text() string {
	s := ""
	for i, r := range t.rows {
		if i > 0 {
			s += "\n"
		}
		s += r.text
	}
	return s
}

// Measure lays the rows out, each wrapped at the width allowed.
func (t *tipContent) Measure(c widget.Constraints) widget.Size {
	if !t.hooked {
		t.hooked = true
		fonthook.OnRelease(t, t.release)
	}
	f := t.Theme().Font(widget.TypeSmall)
	t.lays = t.lays[:0]
	var w, h float64
	for i, r := range t.rows {
		indent := 0.0
		if r.swatch {
			indent = tipSwatch + tipGap
		}
		l := f.Layout(r.text, text.Options{MaxWidth: max(0, c.MaxW-indent)})
		t.lays = append(t.lays, l)
		w = max(w, indent+l.Width)
		if i > 0 {
			h += tipLead
		}
		h += l.Height
	}
	return c.Clamp(widget.Size{W: w, H: h})
}

// Paint draws the swatches and text in the tooltip's colours,
// swatches on the right in a right-to-left layout.
func (t *tipContent) Paint(p *widget.Painter) {
	if len(t.lays) != len(t.rows) {
		return
	}
	th := p.Theme
	rtl := p.Direction() == widget.DirRTL
	W := t.Size().W
	y := 0.0
	for i, r := range t.rows {
		l := t.lays[i]
		x := 0.0
		if r.swatch {
			sy := y + max(0, (min(l.Height, t.lineHeight())-tipSwatch)/2)
			sx := 0.0
			if rtl {
				sx = W - tipSwatch
			}
			p.FillRound(gfx.Rect{X: sx, Y: sy, W: tipSwatch, H: tipSwatch}, 2, r.color)
			x = tipSwatch + tipGap
		}
		if rtl {
			x = W - x - l.Width
		}
		p.DrawLayout(l, x, y, th.TooltipText)
		y += l.Height + tipLead
	}
}

// lineHeight is the height of one line of tooltip text.
func (t *tipContent) lineHeight() float64 {
	m := t.Theme().Font(widget.TypeSmall).Metrics()
	return m.Ascent + m.Descent
}

// showTip shows content's rows in owner's tooltip bubble at window
// point at.
//
// named gives the bubble the rows' text as its accessible name. Keyboard
// steps pass false: they are announced, and a named bubble would be read
// again where the platform reads tooltips as they open (UIA).
func showTip(owner widget.Widget, content *tipContent, at gfx.Point, named bool) {
	name := ""
	if named {
		name = content.text()
	}
	charthook.ShowTip(owner, content, name, at)
}

// tipShown reports whether owner's tooltip bubble is up; the Root
// closes it on a press, a scroll or a key.
func tipShown(owner widget.Widget) bool { return charthook.Shown(owner) }

// hideTip hides owner's tooltip bubble if it shows one.
func hideTip(owner widget.Widget) { charthook.HideTip(owner) }
