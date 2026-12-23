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

// linkColors remembers, for one paint, what was found about colours on
// backgrounds: it takes much arithmetic, and text has many links in few
// colours on few backgrounds.
type linkColors struct {
	links map[[2]gfx.Color]gfx.Color // linkColor by accent and background
	pairs map[[2]gfx.Color]bool      // whether the first reads on the second
}

// on is t.linkColor(bg).
func (m *linkColors) on(t *Theme, bg gfx.Color) gfx.Color {
	k := [2]gfx.Color{t.Accent, bg}
	c, ok := m.links[k]
	if !ok {
		if m.links == nil {
			m.links = map[[2]gfx.Color]gfx.Color{}
		}
		c = t.linkColor(bg)
		m.links[k] = c
	}
	return c
}

// reads reports whether c can be read on bg.
func (m *linkColors) reads(c, bg gfx.Color) bool {
	ok, known := m.pairs[[2]gfx.Color{c, bg}]
	if !known {
		if m.pairs == nil {
			m.pairs = map[[2]gfx.Color]bool{}
		}
		ok = colorspace.Contrast(colorspace.FromColor(c), colorspace.FromColor(bg)) >= linkContrast
		m.pairs[[2]gfx.Color{c, bg}] = ok
	}
	return ok
}

// textFills is what was filled behind a rich layout: a selection and
// find highlights, over page.
type textFills struct {
	page, hl, sel gfx.Color
	marks         [][2]int // the bytes of the highlights
	a, b          int      // the bytes of the selection
}

// drawFilledRich is DrawRich for text with fills behind it, which are
// drawn already. Where a link's colour cannot be read on a fill, that
// part of the link gets one that can (#176). own reports whether the
// colour of link span k is the theme's choice; a colour the app chose is
// left as it is.
func (t *Theme) drawFilledRich(p *Painter, l *text.RichLayout, x, y float64, c gfx.Color, f textFills, own func(k int) bool) {
	p.Text.DrawRichColors(p.Canvas, l, x, y, c, t.linkRanges(l, f, &p.links, own))
}

// linkRanges returns the parts of l's links that need another colour on
// the fills behind them, in order.
func (t *Theme) linkRanges(l *text.RichLayout, f textFills, colors *linkColors, own func(k int) bool) []text.ColorRange {
	var out []text.ColorRange
	marks := joinRanges(f.marks)
	hl := over(f.hl, f.page)
	for k := range l.Spans {
		st := &l.Spans[k].Style
		if st.Data == nil || st.Inline != nil {
			continue
		}
		pos := l.SpanStart(k)
		end := pos + len(l.Spans[k].Text)
		for len(marks) > 0 && marks[0][1] <= pos {
			marks = marks[1:]
		}
		selected := max(f.a, pos) < min(f.b, end)
		marked := len(marks) > 0 && marks[0][0] < end
		if !selected && !marked || !own(k) {
			continue
		}
		// Piece by piece, as the fills change.
		for pos < end {
			bg, next, filled := f.page, end, false
			for len(marks) > 0 && marks[0][1] <= pos {
				marks = marks[1:]
			}
			if len(marks) > 0 {
				if m := marks[0]; pos < m[0] {
					next = min(next, m[0])
				} else {
					bg, next, filled = hl, min(next, m[1]), true
				}
			}
			if pos < f.a {
				next = min(next, f.a)
			} else if pos < f.b {
				bg, next, filled = over(f.sel, bg), min(next, f.b), true
			}
			if filled {
				if bg = over(st.Background, bg); !colors.reads(st.Color, bg) {
					out = append(out, text.ColorRange{Start: pos, End: next, Color: colors.on(t, bg)})
				}
			}
			pos = next
		}
	}
	return out
}

// joinRanges returns rs in order, with those that overlap joined. It
// does not change rs.
func joinRanges(rs [][2]int) [][2]int {
	ok := true
	for i := 1; i < len(rs) && ok; i++ {
		ok = rs[i][0] >= rs[i-1][1]
	}
	if ok {
		return rs // as a search finds them
	}
	rs = slices.SortedFunc(slices.Values(rs), func(a, b [2]int) int { return a[0] - b[0] })
	out := rs[:1]
	for _, r := range rs[1:] {
		if last := &out[len(out)-1]; r[0] < last[1] {
			last[1] = max(last[1], r[1])
		} else {
			out = append(out, r)
		}
	}
	return out
}

// over returns c painted over the opaque colour bg.
func over(c, bg gfx.Color) gfx.Color {
	a := float64(c.A) / 255
	c.A = 255
	return Mix(bg, c, a)
}
