package text

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
)

// oldRichBreakLines is LayoutRich's line breaker before radui-go issue
// #106, which reshaped the rest of an over-wide word after every forced
// break (quadratic). It is kept as the reference for
// TestRichBreakLinesMatchesOld and returns the byte ranges of the lines of
// the spans' concatenated text.
func oldRichBreakLines(spans []Span, maxW float64) [][2]int {
	var b strings.Builder
	rl := &RichLayout{Spans: spans, starts: make([]int, len(spans))}
	var base *Face
	for i, sp := range spans {
		rl.starts[i] = b.Len()
		b.WriteString(sp.Text)
		if base == nil && sp.Style.Face != nil {
			base = sp.Style.Face
		}
	}
	s := b.String()
	face := func(k int) *Face {
		if k >= 0 && k < len(spans) && spans[k].Style.Face != nil {
			return spans[k].Style.Face
		}
		return base
	}
	spanEnd := func(k int) int { return rl.starts[k] + len(spans[k].Text) }
	pieces := func(a, b int, fn func(k, a, b int)) {
		if a >= b {
			return
		}
		k := rl.SpanOf(a)
		for k < 0 && a < b {
			a++
			k = rl.SpanOf(a)
		}
		for a < b && k >= 0 && k < len(spans) {
			e := min(spanEnd(k), b)
			if e > a {
				fn(k, a, e)
			}
			a = e
			k++
		}
	}
	width := func(a, b int) float64 {
		w := 0.0
		pieces(a, b, func(k, a, b int) { w += face(k).Shape(s[a:b], false).Advance })
		return w
	}
	var lines [][2]int
	start, lineW := 0, 0.0
	pos := 0
	for seg := range linebreak.SegmentsOptions(s, &lbOptions) {
		end := pos + len(seg.Text)
		vis := trimNewline(s, pos, end)
		ink := trimSpace(s, pos, vis)
		if maxW > 0 {
			inkW := width(pos, ink)
			if pos > start && lineW+inkW > maxW && ink > pos {
				lines = append(lines, [2]int{start, pos})
				start, lineW = pos, 0
			}
			for pos == start && ink > pos && inkW > maxW {
				c, w := pos, 0.0
				for c < ink {
					n := c + max(1, firstGrapheme(s[c:ink]))
					gw := width(c, n)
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
				inkW = width(pos, ink)
			}
			lineW += width(pos, vis)
		}
		pos = end
		if seg.Mandatory && (pos < len(s) || trimNewline(s, start, pos) != pos) {
			lines = append(lines, [2]int{start, pos})
			start, lineW = pos, 0
		}
	}
	return append(lines, [2]int{start, len(s)})
}
