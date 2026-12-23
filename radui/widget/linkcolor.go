package widget

import (
	"image"
	"math"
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
	links map[gfx.Color]gfx.Color // linkColor by background
	pairs map[[2]gfx.Color]bool   // whether the first reads on the second
}

// on is t.linkColor(bg).
func (m *linkColors) on(t *Theme, bg gfx.Color) gfx.Color {
	c, ok := m.links[bg]
	if !ok {
		if m.links == nil {
			m.links = map[gfx.Color]gfx.Color{}
		}
		c = t.linkColor(bg)
		m.links[bg] = c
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
	hlRects       []gfx.Rect // as filled, in the layout's coordinates
	marks         [][2]int   // the bytes of hlRects
	a, b          int        // the bytes of the selection
	carets        caretCache // of the layout
}

// Where text is, as to its fills. The values are bits, so that
// inHighlight|inSelection is under both.
const (
	unfilled    = 0
	inHighlight = 1
	inSelection = 2
)

// drawFilledRich is DrawRich for text with fills behind it, which are
// drawn already. Where a link's colour cannot be read on a fill, that
// part of the link gets one that can (#176). The colours are chosen
// before anything is drawn and each pixel of the text is drawn once, in
// the clip of its colour, so no fill is drawn again, which would erase
// the glyphs of other lines, and no old colour is left at the letters'
// edges. own reports whether the colour of link span k is the theme's
// choice; a colour the app chose is left as it is.
func (t *Theme) drawFilledRich(p *Painter, l *text.RichLayout, x, y float64, c gfx.Color, f textFills, colors *linkColors, own func(k int) bool) {
	if f.carets == nil {
		f.carets = caretCache{}
	}
	// The background of each kind of fill, under the span's own.
	var fills [4]gfx.Color
	fills[inHighlight] = over(f.hl, f.page)
	fills[inSelection] = over(f.sel, f.page)
	fills[inHighlight|inSelection] = over(f.sel, fills[inHighlight])
	// The spans in the new colours, per kind of fill; nil where every
	// link reads as it is.
	var spans [4][]text.Span
	var links []gfx.Rect // the boxes of the links that change
	marks := f.marks
	if !slices.IsSortedFunc(marks, byStart) {
		marks = slices.SortedFunc(slices.Values(marks), byStart)
	}
	for k := range l.Spans {
		st := &l.Spans[k].Style
		if st.Data == nil || st.Inline != nil {
			continue
		}
		lo := l.SpanStart(k)
		hi := lo + len(l.Spans[k].Text)
		var in [4]bool // the kinds of fill that may be behind this span
		selected := max(f.a, lo) < min(f.b, hi)
		// The first mark that ends after the span starts.
		m, _ := slices.BinarySearchFunc(marks, lo, func(m [2]int, lo int) int {
			if m[1] <= lo {
				return -1
			}
			return 1
		})
		marked := m < len(marks) && marks[m][0] < hi
		in[inSelection], in[inHighlight], in[inHighlight|inSelection] = selected, marked, selected && marked
		if !selected && !marked || !own(k) {
			continue
		}
		changed := false
		for kind := inHighlight; kind < len(fills); kind++ {
			if !in[kind] {
				continue
			}
			bg := over(st.Background, fills[kind])
			if colors.reads(st.Color, bg) {
				continue
			}
			if spans[kind] == nil {
				spans[kind] = slices.Clone(l.Spans)
			}
			spans[kind][k].Style.Color = colors.on(t, bg)
			changed = true
		}
		if changed {
			links = appendTextRects(links, l, lo, hi, f.carets)
		}
	}
	if len(links) == 0 {
		p.Text.DrawRich(p.Canvas, l, x, y, c)
		return
	}
	var selRects []gfx.Rect
	if f.a < f.b {
		selRects = appendTextRects(nil, l, f.a, f.b, f.carets)
	}
	// Clip on whole device pixels, so that the clips neither overlap nor
	// leave a seam.
	m := p.Canvas.Transform()
	if m.B != 0 || m.C != 0 || m.A == 0 || m.D == 0 {
		m = gfx.Identity
	}
	origin := m.Apply(gfx.Pt(0, 0))
	device := func(rs []gfx.Rect) []image.Rectangle {
		out := make([]image.Rectangle, len(rs))
		for i, r := range rs {
			a, b := m.Apply(gfx.Pt(x+r.X, y+r.Y)), m.Apply(gfx.Pt(x+r.X+r.W, y+r.Y+r.H))
			out[i] = image.Rect(int(math.Round(a.X)), int(math.Round(a.Y)), int(math.Round(b.X)), int(math.Round(b.Y)))
		}
		return out
	}
	parts := splitRects([3][]image.Rectangle{device(f.hlRects), device(selRects), device(links)},
		func(kind int) bool { return spans[kind] != nil })
	for kind, rs := range parts {
		if len(rs) == 0 {
			continue
		}
		var path gfx.Path
		for _, r := range rs {
			x0, y0 := (float64(r.Min.X)-origin.X)/m.A, (float64(r.Min.Y)-origin.Y)/m.D
			x1, y1 := (float64(r.Max.X)-origin.X)/m.A, (float64(r.Max.Y)-origin.Y)/m.D
			path.Rect(gfx.Rect{X: min(x0, x1), Y: min(y0, y1), W: math.Abs(x1 - x0), H: math.Abs(y1 - y0)})
		}
		again := l
		if kind != unfilled {
			cp := *l // only colours differ, so the layout stands
			cp.Spans = spans[kind]
			again = &cp
		}
		p.Save()
		p.Canvas.ClipPath(&path)
		p.Text.DrawRich(p.Canvas, again, x, y, c)
		p.Restore()
	}
}

func byStart(a, b [2]int) int { return a[0] - b[0] }

// farOff is a device coordinate beyond any surface.
const farOff = 1 << 20

// splitRects cuts the plane into parts that do not overlap. sets are the
// boxes of the highlights, the selection and the links. Part inHighlight,
// inSelection or both is where a link's box lies on those fills, if used
// says that kind has a part of its own; part unfilled is all the rest.
func splitRects(sets [3][]image.Rectangle, used func(kind int) bool) (parts [4][]image.Rectangle) {
	type box struct {
		image.Rectangle
		set int
	}
	var boxes []box
	ys := []int{-farOff, farOff}
	for set, rs := range sets {
		for _, r := range rs {
			if !r.Empty() {
				boxes = append(boxes, box{r, set})
				ys = append(ys, r.Min.Y, r.Max.Y)
			}
		}
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	slices.SortFunc(boxes, func(a, b box) int { return a.Min.Y - b.Min.Y })
	var have [4]bool
	for kind := inHighlight; kind < len(have); kind++ {
		have[kind] = used(kind)
	}
	type edge struct{ x, set, d int }
	var active []box
	var edges []edge
	next := 0
	// Band by band, between the tops and bottoms of the boxes.
	for i := range len(ys) - 1 {
		top, bot := ys[i], ys[i+1]
		for ; next < len(boxes) && boxes[next].Min.Y <= top; next++ {
			active = append(active, boxes[next])
		}
		active = slices.DeleteFunc(active, func(b box) bool { return b.Max.Y <= top })
		edges = edges[:0]
		for _, b := range active {
			edges = append(edges, edge{b.Min.X, b.set, 1}, edge{b.Max.X, b.set, -1})
		}
		slices.SortFunc(edges, func(a, b edge) int { return a.x - b.x })
		var n [3]int // the boxes of each set over the current piece
		from, kind := -farOff, unfilled
		for _, e := range edges {
			n[e.set] += e.d
			k := unfilled
			if n[2] > 0 {
				if n[0] > 0 {
					k |= inHighlight
				}
				if n[1] > 0 {
					k |= inSelection
				}
			}
			if !have[k] {
				k = unfilled
			}
			if k != kind {
				if e.x > from {
					parts[kind] = append(parts[kind], image.Rect(from, top, e.x, bot))
				}
				from, kind = e.x, k
			}
		}
		parts[kind] = append(parts[kind], image.Rect(from, top, farOff, bot))
	}
	return parts
}

// over returns c painted over the opaque colour bg.
func over(c, bg gfx.Color) gfx.Color {
	a := float64(c.A) / 255
	c.A = 255
	return Mix(bg, c, a)
}
