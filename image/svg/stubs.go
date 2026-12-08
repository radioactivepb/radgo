package svg

import (
	"git.radon.win/radon/radlib-go/image/gfx"
	"git.radon.win/radon/radlib-go/web/css/cascade"
)

// markers draws a shape's markers (not yet implemented).
func (c *conv) markers(e *Element, s *cascade.Style, data *gfx.Path, p *Path, g *Group) {}

// image resolves an <image> element (not yet implemented).
func (c *conv) image(e *Element, s *cascade.Style, out *Group) {}

// text resolves a <text> element (not yet implemented).
func (c *conv) text(e *Element, s *cascade.Style, out *Group) {}
