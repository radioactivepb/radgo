package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
)

// Card is a box that sets a group of things apart from the page, with a
// title and a line under it: a product, an account, one step of several.
// It takes the theme's colours when it is drawn, so it follows light and
// dark, which a Flex with a Background does not.
//
// A Card is a Column: its body gets the room left under the titles (give
// it Grow), and Padding and Gap can be changed. Make one with NewCard;
// the zero Card is not usable.
//
// Experimental: new in 1.5, may change in a minor release.
type Card struct {
	Flex
	title, sub *Label
}

// NewCard returns a card holding body. An empty title or subtitle is
// left out, and body may be nil for a card of text alone.
//
// Experimental: new in 1.5, may change in a minor release.
func NewCard(title, subtitle string, body Widget) *Card {
	c := &Card{title: NewLabel(title), sub: NewParagraph(subtitle)}
	c.Axis, c.Align, c.Gap = Vertical, AlignStretch, 4
	c.Padding = Pad(14)
	c.title.Role = TypeTitle
	c.title.Wrap = true
	c.title.SetHidden(title == "")
	c.sub.Muted = true
	c.sub.SetHidden(subtitle == "")
	c.SetChildren(c.title, c.sub)
	if body != nil {
		if title != "" || subtitle != "" {
			body.WidgetBase().Margin.Top += 8
		}
		c.Add(body)
	}
	return c
}

// Title returns the card's title.
func (c *Card) Title() string { return c.title.Text() }

// SetTitle changes the title; "" leaves the line out.
func (c *Card) SetTitle(s string) {
	c.title.SetText(s)
	c.title.SetHidden(s == "")
	c.accessChanged()
}

// Subtitle returns the line under the title.
func (c *Card) Subtitle() string { return c.sub.Text() }

// SetSubtitle changes the line under the title; "" leaves it out.
func (c *Card) SetSubtitle(s string) {
	c.sub.SetText(s)
	c.sub.SetHidden(s == "")
}

// Paint draws the box behind what the card holds.
func (c *Card) Paint(p *Painter) {
	p.FillRound(c.Bounds(), p.Theme.Radius+2, p.Theme.Surface)
}

// PaintOver draws the border over it.
func (c *Card) PaintOver(p *Painter) {
	p.StrokeRound(c.Bounds(), p.Theme.Radius+2, 1, p.Theme.Border)
}

// Access describes the card as a group named by its title.
func (c *Card) Access(ac *AccessContext) {
	ac.Node.Role = a11y.RoleGroup
	ac.Node.Name = c.title.Text()
}
