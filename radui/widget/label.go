package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Label shows text: one line by default, wrapped when Wrap is set. The
// zero Label is usable: empty body text (set it with SetText).
type Label struct {
	Base
	text string
	// Role picks the size and style from the theme's type scale
	// (Theme.Type), so the label follows restyling; the default is body
	// text. Style and FontSize, when set, override it.
	Role  TypeRole
	Style FontStyle
	// FontSize overrides the role's size when positive; negative values
	// are multiples of the theme's body size.
	FontSize float64
	// Color overrides the theme's text color when its alpha is not 0.
	Color gfx.Color
	// Muted draws in the theme's secondary text color.
	Muted bool
	// Wrap breaks lines at the available width; otherwise a label too
	// wide for its space is truncated with an ellipsis.
	// Align aligns the lines within the label's width. In a
	// right-to-left subtree (Base.SetDirection) AlignStart means the
	// right and AlignEnd the left, whatever the text's own direction.
	Wrap  bool
	Align text.Align

	layout   *text.Layout
	layoutW  float64
	layoutOK bool
	bound    bindSlot[string] // BindText
	painted  float64          // slantReach of the face painted last
}

// NewLabel returns a one-line label.
func NewLabel(s string) *Label { return &Label{text: s} }

// NewHeading returns a label in the theme's title style
// (Type[TypeTitle]: bold, 1.3 times the body size by default).
func NewHeading(s string) *Label {
	return &Label{text: s, Role: TypeTitle}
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

// BindText shows v's value as the label's text, now and whenever it
// changes, until unbind. A label is not edited, so the binding goes one
// way; for a value of another type, use Bind with a function that
// formats it. Binding again (or BindText(nil)) ends the previous
// binding.
func (l *Label) BindText(v *Value[string]) (unbind func()) {
	return l.bound.bind(v, l.SetText)
}

func (l *Label) face() *text.Face {
	t := l.Theme()
	size, style := t.TypeSize(l.Role), l.Style
	if l.Role < NumTypeRoles && style == Regular {
		style = t.Type[l.Role].Style
	}
	switch {
	case l.FontSize > 0:
		size = l.FontSize
	case l.FontSize < 0:
		size = t.FontSize * -l.FontSize
	}
	return t.Face(style, size)
}

func (l *Label) layoutFor(w float64) *text.Layout {
	if l.layoutOK && l.layoutW == w && l.layout != nil {
		return l.layout
	}
	o := text.Options{Align: l.align()}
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
	width := lay.Width
	if l.Wrap && l.Align == text.AlignStart {
		width = widestLine(lay) // a right-to-left paragraph is laid out w wide
	}
	return c.Clamp(Size{width, lay.Height})
}

// Paint draws the text, vertically centered in the label's height.
func (l *Label) Paint(p *Painter) {
	t := p.Theme
	l.painted = slantReach(l.face())
	w := l.rect.W
	lay := l.layoutFor(Inf)
	a := l.align()
	if lay.Width > w || l.Wrap || a != text.AlignStart {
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
		switch a {
		case text.AlignCenter:
			x = (w - lay.Width) / 2
		case text.AlignEnd, text.AlignRight:
			x = w - lay.Width
		}
	}
	y := max(0, (l.rect.H-lay.Height)/2)
	p.DrawLayout(lay, x, y, col)
}

// align is Align with start and end resolved to the right and left in a
// right-to-left subtree. Left to right it is Align unchanged, so a
// right-to-left paragraph there still aligns by its own direction.
func (l *Label) align() text.Align { return l.visualAlign(l.Align) }

// ThemeChanged drops the cached text layout.
func (l *Label) ThemeChanged() { l.layoutOK = false }
