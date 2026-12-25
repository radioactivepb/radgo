package lsp

import (
	"cmp"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// offsetsOf converts n ranges to byte offsets in t. It goes through them
// in text order, so many on one long line cost no more than the line,
// which Text.Offset would read from its start for each. The end of a range
// that ends before it starts stays before its start.
func offsetsOf(t *docsync.Text, n int, at func(int) Range) []Span {
	type end struct {
		p   Position
		out *int
	}
	out := make([]Span, n)
	ends := make([]end, 0, 2*n)
	for i := range out {
		r := at(i)
		ends = append(ends, end{r.Start, &out[i].Start}, end{r.End, &out[i].End})
	}
	slices.SortFunc(ends, func(a, b end) int {
		return cmp.Or(cmp.Compare(a.p.Line, b.p.Line), cmp.Compare(a.p.Character, b.p.Character))
	})
	w := t.Walk()
	for _, e := range ends {
		if w.Line(int64(e.p.Line)) {
			*e.out = w.Offset(uint64(e.p.Character))
		} else {
			*e.out = t.Snapshot().Len()
		}
	}
	return out
}
