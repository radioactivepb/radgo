package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// linkContrast is the least contrast ratio a link's colour has with the
// background it is drawn on (WCAG AA for text).
const linkContrast = 4.5

// pageColor is the background assumed for text that does not know what it
// sits on: the hardest of the theme's plain backgrounds for a link, which
// is the raised surface on a dark theme and the window on a light one.
func (t *Theme) pageColor() gfx.Color {
	if t.Scheme == Dark {
		return t.Surface
	}
	return t.Window
}

// linkColor returns the colour of link text on bg: the accent, with its
// hue kept and its lightness moved as little as it takes to be read.
// Desktops let people pick accents that are far too dark or light for
// text.
func (t *Theme) linkColor(bg gfx.Color) gfx.Color {
	back := colorspace.FromColor(bg)
	reads := func(c gfx.Color) bool {
		return colorspace.Contrast(colorspace.FromColor(c), back) >= linkContrast
	}
	if reads(t.Accent) {
		return t.Accent
	}
	// Lighten on a dark background, darken on a light one. Black or white
	// always reaches the ratio against any colour.
	end, best := 0.0, gfx.RGB(0, 0, 0)
	if white := gfx.RGB(255, 255, 255); colorspace.Contrast(colorspace.FromColor(white), back) >
		colorspace.Contrast(colorspace.FromColor(best), back) {
		end, best = 1, white
	}
	o := colorspace.FromColor(t.Accent).OKLCH()
	from, to := o.L, end
	for range 12 {
		o.L = (from + to) / 2
		n := o.RGB().MapToGamut().NRGBA()
		if c := gfx.RGB(n.R, n.G, n.B); reads(c) {
			best, to = c, o.L
		} else {
			from = o.L
		}
	}
	return best
}

// relink draws the parts of links in bytes [a, b) of l again, where fill
// (a selection or a find highlight, over page) has been drawn behind the
// text and a link's colour cannot be read on it. l was drawn with its
// top left at (x, y) and c for text without a colour. own reports
// whether the colour of link span k is the theme's choice; a colour the
// app chose is left as it is.
func (t *Theme) relink(p *Painter, l *text.RichLayout, x, y float64, c gfx.Color, a, b int, fill, page gfx.Color, own func(k int) bool) {
	for k := range l.Spans {
		st := &l.Spans[k].Style
		if st.Data == nil || st.Inline != nil {
			continue
		}
		start := l.SpanStart(k)
		lo, hi := max(a, start), min(b, start+len(l.Spans[k].Text))
		if lo >= hi || !own(k) {
			continue
		}
		bg := over(st.Background, over(fill, page))
		if colorspace.Contrast(colorspace.FromColor(st.Color), colorspace.FromColor(bg)) >= linkContrast {
			continue
		}
		// Only the colour differs, so the layout stands.
		again := *l
		again.Spans = slices.Clone(l.Spans)
		again.Spans[k].Style.Color = t.linkColor(bg)
		for _, r := range textRects(l, lo, hi) {
			// Draw only the line the piece is on.
			i := slices.IndexFunc(l.Lines, func(ln text.Line) bool { return ln.Y-ln.Ascent == r.Y })
			line := *l.Layout
			line.Lines = l.Lines[i : i+1]
			again.Layout = &line
			r.X, r.Y = r.X+x, r.Y+y
			p.Save()
			p.Clip(r)
			// Without the old colour showing at the letters' edges. A
			// translucent fill would add up, so it is not repeated.
			if fill.A == 255 {
				p.Fill(r, fill)
			}
			p.Text.DrawRich(p.Canvas, &again, x, y, c)
			p.Restore()
		}
	}
}

// over returns c painted over the opaque colour bg.
func over(c, bg gfx.Color) gfx.Color {
	a := float64(c.A) / 255
	c.A = 255
	return Mix(bg, c, a)
}
