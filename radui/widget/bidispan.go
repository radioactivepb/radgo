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

// Where runs of different directions meet, and at the end of a line, the
// edge after a character and the edge before the next one are in different
// places. A caret there belongs to one of the two characters: by default to
// the one after it (or the end of the line, in the line's direction), as
// text.Layout.Caret has it; after typing, and wherever else the user came
// from the character before, to that one, so that what was typed stays next
// to it.

// afterEdge returns the x of the edge after the character that ends at byte
// i of line ln, if i is where a run ends. Elsewhere in the line that is
// where the caret before i is.
func afterEdge(ln *text.Line, i int) (x float64, ok bool) {
	for k := range ln.Runs {
		if r := &ln.Runs[k]; r.Start < i && i == r.End {
			if r.RTL {
				return ln.X + r.X, true
			}
			return ln.X + r.X + r.Advance, true
		}
	}
	return 0, false
}

// CaretAfter is Caret for a caret that belongs to the character before
// offset i.
func (l *paraLayout) CaretAfter(i int) (x, top, bottom float64) {
	x, top, bottom = l.Caret(i)
	p := &l.paras[l.paraAt(i)]
	for k := range p.lay.Lines {
		if ln := &p.lay.Lines[k]; i-p.start < ln.End || k == len(p.lay.Lines)-1 {
			if e, ok := afterEdge(ln, i-p.start); ok {
				x = p.x + e
			}
			break
		}
	}
	return x, top, bottom
}

// caretAfter is caretAt for a caret that belongs to the character before
// display offset d.
func (r *codeRow) caretAfter(d int) float64 {
	lay, x := r.lay, 0.0
	at := d
	if r.pieces != nil {
		p := r.pieces[r.piece(d-1)]
		lay, x, at = p.layout(), p.x, d-p.at
	}
	if e, ok := afterEdge(&lay.Lines[0], at); ok {
		return x + e
	}
	return r.caretAt(d)
}
