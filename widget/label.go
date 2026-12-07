package widget

import (
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
)

// Label shows text: one line by default, wrapped when Wrap is set.
type Label struct {
	Base
	text  string
	Style FontStyle
	// FontSize overrides the theme's body size when positive.
	FontSize float64
	// Color overrides the theme's text color when its alpha is not 0.
	Color gfx.Color
	// Muted draws in the theme's secondary text color.
	Muted bool
	// Wrap breaks lines at the available width; otherwise a label too
	// wide for its space is truncated with an ellipsis.
	Wrap  bool
	Align text.Align

	layout   *text.Layout
	layoutW  float64
	layoutOK bool
}

// NewLabel returns a one-line label.
func NewLabel(s string) *Label { return &Label{text: s} }

// NewHeading returns a bold label at 1.3 times the body size.
func NewHeading(s string) *Label {
	return &Label{text: s, Style: Bold, FontSize: -1.3}
}

// NewParagraph returns a wrapping label.
func NewParagraph(s string) *Label { return &Label{text: s, Wrap: true} }

// Text returns the label's text.
func (l *Label) Text() string { return l.text }

// SetText changes the text.
func (l *Label) SetText(s string) {
	if s != l.text {
		l.text = s
		l.layoutOK = false
		l.Invalidate()
		l.Relayout()
	}
}

func (l *Label) face() *text.Face {
	t := l.Theme()
	size := l.FontSize
	if size < 0 {
		size = t.FontSize * -size // negative sizes are multiples of the body size
	}
	return t.Face(l.Style, size)
}

func (l *Label) layoutFor(w float64) *text.Layout {
	if l.layoutOK && l.layoutW == w && l.layout != nil {
		return l.layout
	}
	o := text.Options{Align: l.Align}
	if w < Inf {
		o.MaxWidth = w
		o.Truncate = !l.Wrap
	}
	l.layout = l.face().Layout(l.text, o)
	l.layoutW, l.layoutOK = w, true
	return l.layout
}

// Measure lays the text out at the available width.
func (l *Label) Measure(c Constraints) Size {
	if l.Theme() == nil {
		return Size{}
	}
	w := c.MaxW
	if !l.Wrap {
		// The natural width first; truncate only when it does not fit.
		full := l.layoutFor(Inf)
		if full.Width <= w {
			return c.Clamp(Size{full.Width, full.Height})
		}
	}
	lay := l.layoutFor(w)
	return c.Clamp(Size{lay.Width, lay.Height})
}

// Paint draws the text, vertically centered in the label's height.
func (l *Label) Paint(p *Painter) {
	t := p.Theme
	w := l.rect.W
	lay := l.layoutFor(Inf)
	if lay.Width > w || l.Wrap || l.Align != text.AlignStart {
		lay = l.layoutFor(w)
	}
	col := t.Text
	switch {
	case l.Disabled():
		col = t.TextDisabled
	case l.Color.A != 0:
		col = l.Color
	case l.Muted:
		col = t.TextMuted
	}
	x := 0.0
	if lay.Width < w && !l.Wrap {
		switch l.Align {
		case text.AlignCenter:
			x = (w - lay.Width) / 2
		case text.AlignEnd, text.AlignRight:
			x = w - lay.Width
		}
	}
	y := max(0, (l.rect.H-lay.Height)/2)
	p.DrawLayout(lay, x, y, col)
}

// Attached drops the cached layout, since the theme may differ.
func (l *Label) Attached() { l.layoutOK = false }
