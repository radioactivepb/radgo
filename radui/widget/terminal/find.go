package terminal

import "git.radon.win/radon/radgo/radlib/text/vt"

// markSpan is a find match to highlight: the cells from a to b, b not
// included (column boundaries on stable lines); cur marks the match the
// FindBar has selected.
type markSpan struct {
	a, b vt.Pos
	cur  bool
}

// covers reports whether the span holds the cell at ln, col.
func (s markSpan) covers(ln int64, col int) bool {
	p := vt.Pos{Line: ln, Col: col}
	return !p.Less(s.a) && p.Less(s.b)
}

// findMarks are the highlighted matches, in order.
type findMarks struct {
	spans []markSpan
}

// line returns the spans that touch stable line ln.
func (m *findMarks) line(ln int64) []markSpan {
	var out []markSpan
	for _, s := range m.spans {
		if s.a.Line <= ln && s.b.Line >= ln {
			out = append(out, s)
		}
	}
	return out
}
