package text

import (
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/unicode/bidi"
	"git.radon.win/radon/radlib-go/unicode/linebreak"
	"git.radon.win/radon/radui-go/gfx"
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
	starts []int     // byte offset of each span in Text
	faces  []*Face   // face each span is shaped with (Position applied)
	rises  []float64 // baseline rise of each span, logical pixels
}

// SpanOf returns the index of the span holding byte offset i of Text,
// or -1 if there is none.
func (l *RichLayout) SpanOf(i int) int {
	k := sort.Search(len(l.starts), func(k int) bool { return l.starts[k] > i }) - 1
	if k < 0 || i >= l.starts[k]+len(l.Spans[k].Text) {
		return -1
	}
	return k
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
// tall as their tallest face. Truncate is ignored.
func LayoutRich(spans []Span, o Options) *RichLayout {
	var b strings.Builder
	rl := &RichLayout{Spans: spans, starts: make([]int, len(spans)),
		faces: make([]*Face, len(spans)), rises: make([]float64, len(spans))}
	var base *Face
	for i, sp := range spans {
		rl.starts[i] = b.Len()
		b.WriteString(sp.Text)
		if base == nil && sp.Style.Face != nil {
			base = sp.Style.Face
		}
	}
	for i, sp := range spans {
		f := sp.Style.Face
		if f == nil {
			f = base
		}
		rl.faces[i], rl.rises[i] = positioned(f, sp.Style.Position)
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
	spanEnd := func(k int) int { return rl.starts[k] + len(spans[k].Text) }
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
			w += face(k).Shape(s[a:b], false).Advance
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
			w += measure(k).width(a-rl.starts[k], b-rl.starts[k])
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

	// Line breaking: greedy over break opportunities.
	var lines [][2]int
	start, lineW := 0, 0.0
	maxW := o.MaxWidth
	pos := 0
	for seg := range linebreak.Segments(s) {
		end := pos + len(seg.Text)
		vis := trimNewline(s, pos, end)
		ink := trimSpace(s, pos, vis)
		if maxW > 0 {
			if pos > start && ink > pos && over(lineW, maxW, pos, ink) {
				lines = append(lines, [2]int{start, pos})
				start, lineW = pos, 0
				newLine(start)
			}
			// A segment wider than the line breaks between clusters.
			for pos == start && ink > pos && over(0, maxW, pos, ink) {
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
				if c >= ink {
					break
				}
				lines = append(lines, [2]int{start, c})
				pos, start = c, c
				newLine(start)
			}
			lineW += width(pos, vis)
		}
		pos = end
		if seg.Mandatory && (pos < len(s) || trimNewline(s, start, pos) != pos) {
			lines = append(lines, [2]int{start, pos})
			start, lineW = pos, 0
			newLine(start)
		}
	}
	lines = append(lines, [2]int{start, len(s)})

	var res *bidi.Result
	var paras []bidi.Paragraph
	if o.Dir == bidi.RightToLeft || !belowHebrew(s) {
		res = bidi.Resolve(s, o.Dir)
		paras = res.Paragraphs()
	}
	spacing := o.LineSpacing
	if spacing <= 0 {
		spacing = 1
	}
	y, prevGap := 0.0, 0.0
	pi := 0
	for i, se := range lines {
		ln := Line{Start: se[0], End: se[1]}
		gap := 0.0
		// The line is as tall as the faces of the spans it holds (an
		// empty line takes the face at its start), with raised and
		// lowered spans moved by their rise.
		metric := func(f *Face, rise float64) {
			m := f.Metrics()
			ln.Ascent, ln.Descent, gap = max(ln.Ascent, m.Ascent+rise), max(ln.Descent, m.Descent-rise), max(gap, m.LineGap)
		}
		if k := rl.SpanOf(min(se[0], max(len(s)-1, 0))); k >= 0 {
			metric(face(k), rise(k))
		} else {
			metric(base, 0)
		}
		for pi+1 < len(paras) && se[0] >= paras[pi].End {
			pi++
		}
		if len(paras) > 0 && (se[0] < paras[pi].End || se[0] == len(s) && se[0] > 0) {
			ln.RTL = paras[pi].Level&1 == 1
		}
		vis := trimNewline(s, se[0], se[1])
		ink := trimSpace(s, se[0], vis)
		x, trailing := 0.0, 0.0
		if vis > se[0] {
			runs := []bidi.Run{{Start: se[0], End: vis}}
			if res != nil {
				runs = res.VisualRuns(se[0], vis)
			}
			for _, br := range runs {
				rtl := res != nil && br.RTL()
				var parts []Run
				pieces(br.Start, br.End, func(k, a, b int) bool {
					f, up := face(k), rise(k)
					metric(f, up)
					run := f.shape(s, a, b, rtl, nil)
					run.Span = k
					if up != 0 {
						for g := range run.Glyphs {
							run.Glyphs[g].Y -= up
						}
					}
					for _, g := range run.Glyphs {
						if g.Cluster >= ink {
							trailing += g.Advance
						}
					}
					var lastFont *Font
					for _, g := range run.Glyphs {
						if g.Font != lastFont {
							lastFont = g.Font
							fm := f.fontMetrics(g.Font)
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
		ln.Width = x - trailing
		if ln.RTL {
			for k := range ln.Runs {
				ln.Runs[k].X -= trailing
			}
		}
		if i == 0 {
			y = ln.Ascent
		} else {
			prev := l.Lines[i-1]
			y += (prev.Descent + max(gap, prevGap) + ln.Ascent) * spacing
		}
		prevGap = gap
		ln.LineGap = gap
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
	return rl
}

// DrawRich draws a rich layout with its top left at (x, y): span
// backgrounds, then the text, then underlines and strikethroughs. Spans
// without a colour use paint. Backgrounds and lines of superscript and
// subscript spans follow the raised or lowered text.
func (r *Renderer) DrawRich(c gfx.Canvas, l *RichLayout, x, y float64, paint gfx.Paint) {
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
			p := paint
			if st.Color.A > 0 {
				p = st.Color
			}
			rx, by := x+ln.X+run.X, y+ln.Y
			r.drawRun(c, run, l.Text, rx, by, p)
			if st.Underline || st.Strikethrough {
				_, up := spanFace(run)
				by -= up // the run's own baseline
				thick := max(1, run.Size/14)
				if st.Underline {
					c.FillRect(gfx.Rect{X: rx, Y: by + run.Size*0.12, W: run.Advance, H: thick}, p)
				}
				if st.Strikethrough {
					c.FillRect(gfx.Rect{X: rx, Y: by - run.Size*0.3, W: run.Advance, H: thick}, p)
				}
			}
		}
	}
}
