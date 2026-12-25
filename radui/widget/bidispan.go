package widget

import "git.radon.win/radon/radgo/radui/text"

// xSpan is a stretch of a line, from its left edge to its right one.
type xSpan struct{ lo, hi float64 }

// addSpan appends s to out, spans from left to right, joined with the last
// one where they meet.
func addSpan(out []xSpan, s xSpan) []xSpan {
	const near = 1.0 / 64
	switch n := len(out); {
	case s.hi <= s.lo:
	case n > 0 && s.lo <= out[n-1].hi+near:
		out[n-1].hi = max(out[n-1].hi, s.hi)
	default:
		out = append(out, s)
	}
	return out
}

// lineSpans returns where the text [a, b) of line ln is drawn, from left to
// right: one span in text of one direction, several where a and b are in
// runs of different ones. caret gives the x of the caret before a byte; it
// is asked only for bytes inside a run, where that is the edge between two
// characters.
func lineSpans(ln *text.Line, a, b int, caret func(i int) float64) []xSpan {
	var out []xSpan
	for k := range ln.Runs {
		r := &ln.Runs[k]
		s, e := max(a, r.Start), min(b, r.End)
		if s >= e {
			continue
		}
		sp := xSpan{ln.X + r.X, ln.X + r.X + r.Advance}
		from, to := &sp.lo, &sp.hi
		if r.RTL {
			from, to = to, from
		}
		if s > r.Start {
			*from = caret(s)
		}
		if e < r.End {
			*to = caret(e)
		}
		out = addSpan(out, sp)
	}
	return out
}
