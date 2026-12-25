package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// PaintIcon draws icon at the start of the cell, then the cell's Text:
// a file's name after its type icon. A nil icon leaves its place empty,
// so the texts of a column stay lined up. The icon is drawn in the text
// colour, a little muted.
func (c TableCell) PaintIcon(p *Painter, icon Icon) {
	th := p.Theme
	r := c.Rect
	is := max(0, min(16, r.H-6))
	box := gfx.Rect{X: r.X, Y: r.Y + (r.H-is)/2, W: is, H: is}
	rest := gfx.Rect{X: r.X + is + 6, Y: r.Y, W: max(1, r.W-is-6), H: r.H}
	if p.Direction() == DirRTL {
		box.X = r.X + r.W - is
		rest.X = r.X
	}
	if icon != nil {
		icon(p, box, Mix(c.Color, th.Field, 0.15))
	}
	tableCellText(p, th.Body(), c.Text, rest, c.Align, c.Color)
}

// PaintCheck draws a check box in state st, placed by Align: at the
// start of the cell, or centred in it for AlignCenter. Make the column
// Clickable and toggle the state in Table.OnCellClick, which a click and
// Space both call, and have Table.Cell say what the box means ("Done",
// "Not done").
func (c TableCell) PaintCheck(p *Painter, st CheckState) {
	r := c.Rect
	s := max(0, min(14, r.H-6))
	box := gfx.Rect{X: tableCellX(r, s, c.Align), Y: r.Y + (r.H-s)/2, W: s, H: s}
	paintCheck(p, box, st, false)
}

// PaintProgress draws a bar across the cell filled to v, from 0 (empty)
// to 1 (full): a download's progress, a disk's use. Values past either
// end are clamped; NaN draws an empty bar. Right to left the bar fills
// from the right. Have Table.Cell give the value as text ("42%").
func (c TableCell) PaintProgress(p *Painter, v float64) {
	th := p.Theme
	r := c.Rect
	bar := gfx.Rect{X: r.X, Y: r.Y + (r.H-6)/2, W: r.W, H: 6}
	p.FillRound(bar, 3, th.Border)
	if math.IsNaN(v) || v <= 0 {
		return
	}
	fill := bar
	fill.W = bar.W * min(v, 1)
	if p.Direction() == DirRTL {
		fill.X = bar.X + bar.W - fill.W
	}
	p.FillRound(fill, 3, th.Accent)
}

// PaintBadge draws the cell's Text as a pill in the colours of kind,
// like a Badge, placed by Align: a status such as "Running" or
// "Failed". An empty Text draws nothing.
func (c TableCell) PaintBadge(p *Painter, kind BadgeKind) {
	if c.Text == "" {
		return
	}
	th := p.Theme
	face, fg := badgeColors(th, kind)
	r := c.Rect
	l := th.Face(Bold, th.TypeSize(TypeSmall)).Layout(c.Text, text.Options{MaxWidth: max(1, r.W-8), Truncate: true, Align: text.AlignLeft})
	h := min(l.Height+4, r.H)
	w := min(r.W, max(h, l.Width+h*0.7))
	pill := gfx.Rect{X: tableCellX(r, w, c.Align), Y: r.Y + (r.H-h)/2, W: w, H: h}
	p.FillRound(pill, h/2, face)
	p.DrawLayout(l, pill.X+(pill.W-l.Width)/2, pill.Y+(pill.H-l.Height)/2, fg)
}

// tableCellX returns the x of something w wide placed in r by a, as
// TableCell.Align gives it: start and end are left and right here, as
// a right-to-left table has already turned them around.
func tableCellX(r gfx.Rect, w float64, a text.Align) float64 {
	switch a {
	case text.AlignRight, text.AlignEnd:
		return r.X + r.W - w
	case text.AlignCenter:
		return r.X + (r.W-w)/2
	}
	return r.X
}

// tableCellText draws s in r, truncated and centred vertically.
func tableCellText(p *Painter, face *text.Face, s string, r gfx.Rect, a text.Align, col gfx.Color) {
	if s == "" {
		return
	}
	l := face.Layout(s, text.Options{MaxWidth: max(1, r.W), Truncate: true, Align: a})
	p.DrawLayout(l, r.X, r.Y+(r.H-l.Height)/2, col)
}
