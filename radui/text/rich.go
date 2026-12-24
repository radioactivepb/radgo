package text

import (
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Style is how a span of rich text looks.
type Style struct {
	// Face sets the font and size. Spans without one use the layout's
	// first face.
	Face *Face
	// Color paints the text. A zero colour means the paint given to
	// DrawRich.
	Color gfx.Color
	// Background, if not transparent, fills behind the span on each line
	// it covers (inline code, highlights).
	Background gfx.Color
	// Underline and Strikethrough draw lines in the text colour.
	Underline, Strikethrough bool
	// Position raises the span as superscript or lowers it as subscript,
	// in a smaller size; the zero value keeps it on the baseline. Size
	// and offset come from the face's primary font (its OS/2 superscript
	// and subscript metrics) or are synthesized when the font gives
	// none. A line holding a raised or lowered span grows, if needed, so
	// that the span fits.
	Position Position
	// Data is the application's own, such as a link's destination. Hit
	// tests return the span so it can be read back.
	Data any
	// Inline, if not nil, makes the span a box laid out with the text,
	// such as an inline picture: one unbreakable character of
	// Inline.Width, with lines breaking before and after it as they may
	// around U+FFFC, and the line growing to hold it. The span's Text is
	// not laid out: Layout.Text holds ObjectReplacement in its place, so
	// carets, selections and hit tests treat the box as one character.
	// DrawRich fills Background behind the box and draws nothing in it;
	// the caller draws the content at RichLayout.InlineRect. Color,
	// Underline, Strikethrough and Position do not apply to it.
	Inline *Inline
}

// ObjectReplacement is U+FFFC OBJECT REPLACEMENT CHARACTER, which
// stands in Layout.Text for each span with a Style.Inline. Like the
// character, an inline box is neutral for bidi ordering and has a line
// break opportunity on each side (UAX #14 class CB).
const ObjectReplacement = "\uFFFC"

// Inline is the size of a box laid out inside rich text (Style.Inline).
// The zero Inline is an empty box on the baseline.
type Inline struct {
	// Width and Height are the box's size in logical pixels. Negative,
	// infinite and NaN values mean 0.
	Width, Height float64
	// Descent is how far the box reaches below the baseline, in logical
	// pixels. Zero sets its bottom on the baseline, as browsers set
	// images; Height/2 centres it on the baseline; a negative Descent
	// raises the box off the baseline. It is clamped to [-Height,
	// Height]: at most the box hangs entirely below the baseline or
	// floats its own height above it. Infinite and NaN mean 0.
	Descent float64
}

// size returns the box's sanitized width, height and descent.
func (b *Inline) size() (w, h, d float64) {
	pos := func(v float64) float64 {
		if v > 0 && !math.IsInf(v, 1) {
			return v
		}
		return 0
	}
	w, h, d = pos(b.Width), pos(b.Height), b.Descent
	if math.IsNaN(d) || math.IsInf(d, 0) {
		d = 0
	}
	return w, h, min(max(d, -h), h)
}

// Span is a piece of rich text and its style.
type Span struct {
	// Text is the span's text and Style how it looks.
	Text  string
	Style Style
}

// RichLayout is text with several styles broken into lines. The
// embedded Layout covers the concatenated text, so caret placement,
// hit testing and line queries work as for plain text; each Run's Span
// says which span it came from.
type RichLayout struct {
	*Layout
	// Spans are the spans given to LayoutRich.
	Spans  []Span
	starts []int      // byte offset of each span in Text
	lens   []int      // byte length of each span in Text
	boxes  []gfx.Rect // where each inline span's box is, relative to the layout's top left
	faces  []*Face    // face each span is shaped with (Position applied)
	rises  []float64  // baseline rise of each span, logical pixels
}

// SpanOf returns the index of the span holding byte offset i of Text,
// or -1 if there is none.
func (l *RichLayout) SpanOf(i int) int {
	k := sort.Search(len(l.starts), func(k int) bool { return l.starts[k] > i }) - 1
	if k < 0 || i >= l.starts[k]+l.spanLen(k) {
		return -1
	}
	return k
}

// SpanStart returns the byte offset in Text where span k starts. A
// span with a Style.Inline covers len(ObjectReplacement) bytes there.
// k must be in range [0, number of spans); SpanStart panics otherwise.
func (l *RichLayout) SpanStart(k int) int { return l.starts[k] }

// spanLen returns the byte length of span k in Text.
func (l *RichLayout) spanLen(k int) int {
	if k < len(l.lens) {
		return l.lens[k]
	}
	return len(l.Spans[k].Text)
}

// InlineRect returns where span k's box is, relative to the layout's
// top left, when span k has a Style.Inline; ok is false otherwise. The
// box is laid out on one line; DrawRich leaves it for the caller to
// fill.
func (l *RichLayout) InlineRect(k int) (r gfx.Rect, ok bool) {
	if k < 0 || k >= len(l.Spans) || l.Spans[k].Style.Inline == nil || k >= len(l.boxes) {
		return gfx.Rect{}, false
	}
	return l.boxes[k], true
}

// SpanAt returns the index of the span drawn at (x, y), relative to the
// layout's top left, or -1 where there is no text (between lines, past
// the end of a line).
func (l *RichLayout) SpanAt(x, y float64) int {
	for k := range l.Lines {
		ln := &l.Lines[k]
		if y < ln.Y-ln.Ascent || y >= ln.Y+ln.Descent {
			continue
		}
		for _, r := range ln.Runs {
			x0 := ln.X + r.X
			if x >= x0 && x < x0+r.Advance {
				return r.Span
			}
		}
		return -1
	}
	return -1
}

// LayoutRich lays out spans as one text: shaped run by run in each
// span's face, wrapped at o.MaxWidth across span edges, with lines as
// tall as their tallest face or inline box. Truncate is ignored.
func LayoutRich(spans []Span, o Options) *RichLayout {
	var b strings.Builder
	rl := &RichLayout{Spans: spans, starts: make([]int, len(spans)), lens: make([]int, len(spans)),
		faces: make([]*Face, len(spans)), rises: make([]float64, len(spans))}
	var base *Face
	hasInline := false
	for i, sp := range spans {
		rl.starts[i] = b.Len()
		if sp.Style.Inline != nil {
			b.WriteString(ObjectReplacement)
			hasInline = true
		} else {
			b.WriteString(sp.Text)
		}
		rl.lens[i] = b.Len() - rl.starts[i]
		if base == nil && sp.Style.Face != nil {
			base = sp.Style.Face
		}
	}
	for i, sp := range spans {
		f := sp.Style.Face
		if f == nil {
			f = base
		}
		if sp.Style.Inline != nil {
			rl.faces[i] = f // the box is not raised or lowered
			continue
		}
		rl.faces[i], rl.rises[i] = positioned(f, sp.Style.Position)
	}
	// inline returns span k's box, or nil for text.
	inline := func(k int) *Inline {
		if k >= 0 && k < len(spans) {
			return spans[k].Style.Inline
		}
		return nil
	}
	s := b.String()
	l := &Layout{Text: s, face: base}
	rl.Layout = l
	face := func(k int) *Face {
		if k >= 0 && k < len(spans) {
			return rl.faces[k]
		}
		return base
	}
	rise := func(k int) float64 {
		if k >= 0 && k < len(spans) {
			return rl.rises[k]
		}
		return 0
	}
	if base == nil {
		l.Lines = []Line{{}}
		return rl
	}
	// spanEnd returns the end of span k in s.
	spanEnd := func(k int) int { return rl.starts[k] + rl.lens[k] }
	// pieces calls fn for the parts of [a, b) in each span, in order,
	// until fn returns false.
	pieces := func(a, b int, fn func(k, a, b int) bool) {
		if a >= b {
			return
		}
		k := rl.SpanOf(a)
		for k < 0 && a < b { // empty spans have no bytes
			a++
			k = rl.SpanOf(a)
		}
		for a < b && k >= 0 && k < len(spans) {
			e := min(spanEnd(k), b)
			if e > a && !fn(k, a, e) {
				return
			}
			a = e
			k++
		}
	}
	// shapeWidth is the width of s[a:b], each span's part shaped on its own.
	shapeWidth := func(a, b int) float64 {
		w := 0.0
		pieces(a, b, func(k, a, b int) bool {
			if in := inline(k); in != nil {
				bw, _, _ := in.size()
				w += bw
			} else {
				w += face(k).Shape(s[a:b], false).Advance
			}
			return true
		})
		return w
	}
	// Breaking measures through one measurer per span, which shapes the
	// span once, left to right and only as far as the queries reach, so
	// an over-wide word is not reshaped after every break it gets
	// (radui-go issue #106). Measurers behind the line start are dropped.
	var meas []*measurer
	low := 0 // spans before low are behind the line start
	if o.MaxWidth > 0 {
		meas = make([]*measurer, len(spans))
	}
	measure := func(k int) *measurer {
		if meas[k] == nil {
			meas[k] = newMeasurer(face(k), spans[k].Text)
		}
		return meas[k]
	}
	width := func(a, b int) float64 {
		w := 0.0
		pieces(a, b, func(k, a, b int) bool {
			if in := inline(k); in != nil {
				bw, _, _ := in.size()
				w += bw
			} else {
				w += measure(k).width(a-rl.starts[k], b-rl.starts[k])
			}
			return true
		})
		return w
	}
	// over reports whether lineW plus the width of s[a:b] is more than
	// maxW. It measures only about a line of s[a:b]: a part that does not
	// fit in what is left settles it; the parts before it are summed as
	// width does.
	over := func(lineW, maxW float64, a, b int) bool {
		const slack = 1e-6 // rounding; the exact sum decides close calls
		w, cut := 0.0, false
		pieces(a, b, func(k, a, b int) bool {
			if in := inline(k); in != nil {
				bw, _, _ := in.size()
				if lineW+w+bw > maxW+slack {
					cut = true
					return false
				}
				w += bw
				return true
			}
			m, o := measure(k), rl.starts[k]
			if _, all := m.fit(a-o, b-o, maxW-lineW-w+slack); !all {
				cut = true
				return false
			}
			w += m.width(a-o, b-o)
			return true
		})
		return cut || lineW+w > maxW
	}
	// newLine drops the measurements behind a line that starts at p.
	newLine := func(p int) {
		if meas == nil {
			return
		}
		for low < len(spans) && spanEnd(low) <= p {
			meas[low] = nil
			low++
		}
		if low < len(spans) && meas[low] != nil {
			meas[low].startLine(p - rl.starts[low])
		}
	}

	res := resolve(s, o.Dir)
	var paras []bidi.Paragraph
	if res != nil {
		paras = res.Paragraphs()
	}
	// shapeLine shapes line [start, end) as it is drawn: in its bidi
	// runs, each cut where the spans change face.
	shapeLine := func(start, end int) shapedLine {
		ln := shapedLine{Line: Line{Start: start, End: end}}
		// The line is as tall as the faces of the spans it holds (an
		// empty line takes the face at its start), with raised and
		// lowered spans moved by their rise.
		metric := func(f *Face, rise float64) {
			m := f.Metrics()
			ln.Ascent, ln.Descent, ln.LineGap = max(ln.Ascent, m.Ascent+rise), max(ln.Descent, m.Descent-rise), max(ln.LineGap, m.LineGap)
		}
		if k := rl.SpanOf(min(start, max(len(s)-1, 0))); k >= 0 {
			metric(face(k), rise(k))
		} else {
			metric(base, 0)
		}
		vis := trimNewline(s, start, end)
		ink := trimSpace(s, start, vis)
		x := 0.0
		if vis > start {
			runs := []bidi.Run{{Start: start, End: vis}}
			if res != nil {
				runs = res.VisualRuns(start, vis)
			}
			for _, br := range runs {
				rtl := res != nil && br.RTL()
				var parts []Run
				pieces(br.Start, br.End, func(k, a, b int) bool {
					f, up := face(k), rise(k)
					metric(f, up)
					if in := inline(k); in != nil {
						// A box: one character with no glyphs, as wide as
						// the box, its top Height-Descent above the
						// baseline.
						bw, bh, bd := in.size()
						ln.Ascent, ln.Descent = max(ln.Ascent, bh-bd), max(ln.Descent, bd)
						parts = append(parts, Run{Start: a, End: b, RTL: rtl, Size: f.Size, Advance: bw, Span: k})
						return true
					}
					run := f.shape(s, a, b, rtl, nil)
					run.Span = k
					if up != 0 {
						for g := range run.Glyphs {
							run.Glyphs[g].Y -= up
						}
					}
					var lastFont *Font
					for _, g := range run.Glyphs {
						if g.Cluster >= ink {
							ln.trailing += g.Advance
						}
						if g.Font != lastFont {
							lastFont = g.Font
							fm := f.lineMetrics(g.Font)
							ln.Ascent, ln.Descent = max(ln.Ascent, fm.Ascent+up), max(ln.Descent, fm.Descent-up)
						}
					}
					parts = append(parts, run)
					return true
				})
				if rtl { // spans in visual order
					for a, b := 0, len(parts)-1; a < b; a, b = a+1, b-1 {
						parts[a], parts[b] = parts[b], parts[a]
					}
				}
				for _, run := range parts {
					run.X = x
					x += run.Advance
					ln.Runs = append(ln.Runs, run)
				}
			}
		}
		ln.Width = x - ln.trailing
		return ln
	}

	// Line breaking: greedy over break opportunities, see wrap.
	maxW := o.MaxWidth
	slack := 0.0 // half an em of the largest face
	for k := range spans {
		slack = max(slack, face(k).Size/2)
	}
	lineW := 0.0 // estimated width of the line up to the segment being placed
	lines := wrap(s, maxW, wrapper{
		over:  func(start, pos, ink int, w float64) bool { return over(lineW, w, pos, ink) },
		slack: slack,
		forced: func(pos, ink int) int {
			c, w := pos, 0.0
			for c < ink {
				n := c + max(1, firstGrapheme(s[c:ink]))
				gw := shapeWidth(c, n)
				if w+gw > maxW && c > pos {
					break
				}
				w += gw
				c = n
			}
			return c
		},
		advance: func(pos, vis int) { lineW += width(pos, vis) },
		newLine: func(p int) {
			lineW = 0
			newLine(p)
		},
		shape: shapeLine,
	})

	spacing := o.LineSpacing
	if spacing <= 0 {
		spacing = 1
	}
	y, prevGap := 0.0, 0.0
	pi := 0
	for i, sl := range lines {
		ln := sl.Line
		se := [2]int{ln.Start, ln.End}
		gap := ln.LineGap
		for pi+1 < len(paras) && se[0] >= paras[pi].End {
			pi++
		}
		if len(paras) > 0 && (se[0] < paras[pi].End || se[0] == len(s) && se[0] > 0) {
			ln.RTL = paras[pi].Level&1 == 1
		} else if s == "" && o.Dir == bidi.RightToLeft {
			ln.RTL = true // empty text has no paragraph; the forced direction still holds
		}
		if ln.RTL {
			for k := range ln.Runs {
				ln.Runs[k].X -= sl.trailing
			}
		}
		if i == 0 {
			y = ln.Ascent
		} else {
			prev := l.Lines[i-1]
			y += (prev.Descent + max(gap, prevGap) + ln.Ascent) * spacing
		}
		prevGap = gap
		ln.Y = y
		l.Width = max(l.Width, ln.Width)
		l.Lines = append(l.Lines, ln)
	}
	if o.MaxWidth > 0 && o.Align != AlignLeft && !(o.Align == AlignStart && allLTR(l.Lines)) {
		l.Width = max(l.Width, o.MaxWidth)
	}
	for i := range l.Lines {
		ln := &l.Lines[i]
		free := l.Width - ln.Width
		switch o.Align {
		case AlignCenter:
			ln.X = free / 2
		case AlignRight:
			ln.X = free
		case AlignStart:
			if ln.RTL {
				ln.X = free
			}
		case AlignEnd:
			if !ln.RTL {
				ln.X = free
			}
		}
	}
	last := l.Lines[len(l.Lines)-1]
	l.Height = last.Y + last.Descent
	if hasInline {
		rl.boxes = make([]gfx.Rect, len(spans))
		for _, ln := range l.Lines {
			for _, r := range ln.Runs {
				if in := inline(r.Span); in != nil {
					bw, bh, bd := in.size()
					rl.boxes[r.Span] = gfx.Rect{X: ln.X + r.X, Y: ln.Y + bd - bh, W: bw, H: bh}
				}
			}
		}
	}
	return rl
}

// DrawRich draws a rich layout with its top left at (x, y): span
// backgrounds, then the text, then underlines and strikethroughs. Spans
// without a colour use paint. Backgrounds and lines of superscript and
// subscript spans follow the raised or lowered text.
func (r *Renderer) DrawRich(c gfx.Canvas, l *RichLayout, x, y float64, paint gfx.Paint) {
	r.DrawRichColors(c, l, x, y, paint, nil)
}

// ColorRange is a colour for bytes [Start, End) of a layout's text, for
// [Renderer.DrawRichColors]. Experimental: new in 0.4.
type ColorRange struct {
	Start, End int
	Color      gfx.Color
}

// DrawRichColors is DrawRich with the text in ranges, and its underlines
// and strikethroughs, in the ranges' colours in place of the spans' own,
// as for links on a selection. The layout stays as it is and each glyph
// is drawn once, so text in a PDF stays whole. A glyph has one colour,
// that of the first byte it shows: a range that ends inside a ligature
// does not cut it. ranges must be in order and not overlap; a zero
// colour changes nothing. Experimental: new in 0.4.
func (r *Renderer) DrawRichColors(c gfx.Canvas, l *RichLayout, x, y float64, paint gfx.Paint, ranges []ColorRange) {
	style := func(run Run) *Style {
		if run.Span >= 0 && run.Span < len(l.Spans) {
			return &l.Spans[run.Span].Style
		}
		return &Style{}
	}
	// spanFace returns the face a run was shaped with and its rise.
	spanFace := func(run Run) (*Face, float64) {
		if run.Span >= 0 && run.Span < len(l.faces) && l.faces[run.Span] != nil {
			return l.faces[run.Span], l.rises[run.Span]
		}
		return l.face, 0
	}
	for _, ln := range l.Lines {
		for _, run := range ln.Runs {
			if st := style(run); st.Background.A > 0 {
				if box, ok := l.InlineRect(run.Span); ok {
					c.FillRect(gfx.Rect{X: x + box.X, Y: y + box.Y, W: box.W, H: box.H}, st.Background)
					continue
				}
				f, up := spanFace(run)
				m := f.Metrics()
				pad := m.Ascent * 0.12
				c.FillRect(gfx.Rect{X: x + ln.X + run.X - pad, Y: y + ln.Y - up - m.Ascent - pad/2, W: run.Advance + 2*pad, H: m.Ascent + m.Descent + pad}, st.Background)
			}
		}
	}
	for _, ln := range l.Lines {
		for _, run := range ln.Runs {
			st := style(run)
			if st.Inline != nil {
				continue // the caller draws the box's content
			}
			p := paint
			if st.Color.A > 0 {
				p = st.Color
			}
			rx, by := x+ln.X+run.X, y+ln.Y
			up := 0.0 // of the run's own baseline
			if st.Underline || st.Strikethrough {
				_, up = spanFace(run)
			}
			parts, one := colorParts(run, p, ranges)
			if parts == nil {
				r.drawRun(c, run, l.Text, rx, by, one)
				drawLines(c, st, run.Size, rx, by-up, run.Advance, one)
				continue
			}
			for _, pt := range parts {
				r.drawRun(c, pt.run, l.Text, rx, by, pt.paint)
			}
			if st.Underline || st.Strikethrough {
				drawPartLines(c, st, parts, rx, by-up, run.Advance)
			}
		}
	}
}

// drawLines draws st's underline and strikethrough, w wide, for text of
// the given size with its baseline at (x, y).
func drawLines(c gfx.Canvas, st *Style, size, x, y, w float64, p gfx.Paint) {
	thick := max(1, size/14)
	if st.Underline {
		c.FillRect(gfx.Rect{X: x, Y: y + size*0.12, W: w, H: thick}, p)
	}
	if st.Strikethrough {
		c.FillRect(gfx.Rect{X: x, Y: y - size*0.3, W: w, H: thick}, p)
	}
}

// drawPartLines is drawLines for a run in parts, w wide in all.
func drawPartLines(c gfx.Canvas, st *Style, parts []colorPart, x, y, w float64) {
	// Two edges that share a pixel would let the background through, so
	// parts meet on whole device pixels. On a rotated canvas they
	// cannot, and a part reaches a pixel under the next one instead.
	m := c.Transform()
	straight := m.B == 0 && m.C == 0 && m.A != 0
	_, vector := c.(GlyphDrawer) // has no pixels
	under := 0.0
	if d := math.Hypot(m.A, m.B); !straight && d > 0 {
		under = 1 / d
	}
	from, end := x, x+w
	for i, pt := range parts {
		to, over := end, 0.0
		if i+1 < len(parts) {
			to = x + parts[i+1].x
			if straight && !vector {
				to = (math.Round(to*m.A+m.E) - m.E) / m.A
			}
			to = min(max(to, from), end)
			if fg, ok := pt.paint.(gfx.Color); ok && fg.A == 255 {
				over = min(under, end-to)
			}
		}
		if to > from {
			drawLines(c, st, pt.run.Size, from, y, to-from+over, pt.paint)
		}
		from = to
	}
}

// colorPart is the part of a run in one paint. Its glyphs keep their
// places relative to the whole run; x is where its first one starts.
type colorPart struct {
	run   Run
	x     float64
	paint gfx.Paint
}

// colorParts cuts run where ranges change its paint p. A run in one
// paint gives no parts but that paint.
func colorParts(run Run, p gfx.Paint, ranges []ColorRange) ([]colorPart, gfx.Paint) {
	k := sort.Search(len(ranges), func(k int) bool { return ranges[k].End > run.Start })
	ranges = ranges[k:]
	ranges = ranges[:sort.Search(len(ranges), func(k int) bool { return ranges[k].Start >= run.End })]
	if len(ranges) == 0 || len(run.Glyphs) == 0 {
		return nil, p
	}
	at := func(g *Glyph) gfx.Paint {
		k := sort.Search(len(ranges), func(k int) bool { return ranges[k].End > g.Cluster })
		if k < len(ranges) && ranges[k].Start <= g.Cluster && ranges[k].Color != (gfx.Color{}) {
			return ranges[k].Color
		}
		return nil // p, which may not be comparable
	}
	var parts []colorPart
	add := func(i, j int, x float64, c gfx.Paint) {
		if c == nil {
			c = p
		}
		pt := colorPart{run: run, x: x, paint: c}
		pt.run.Glyphs = run.Glyphs[i:j]
		parts = append(parts, pt)
	}
	first, x, pen := 0, 0.0, 0.0
	cur := at(&run.Glyphs[0])
	for i := range run.Glyphs {
		if c := at(&run.Glyphs[i]); c != cur {
			add(first, i, x, cur)
			first, x, cur = i, pen, c
		}
		pen += run.Glyphs[i].Advance
	}
	if parts == nil {
		if cur == nil {
			cur = p
		}
		return nil, cur
	}
	add(first, len(run.Glyphs), x, cur)
	// Each part shows the bytes from its first cluster to the next part's.
	for i := range parts {
		pt := &parts[i].run
		lo, hi := pt.Glyphs[0].Cluster, pt.Glyphs[len(pt.Glyphs)-1].Cluster
		pt.Start = min(lo, hi)
		if run.RTL {
			if i > 0 {
				pt.End = parts[i-1].run.Start
			}
		} else if i > 0 {
			parts[i-1].run.End = pt.Start
		}
	}
	return parts, nil
}
