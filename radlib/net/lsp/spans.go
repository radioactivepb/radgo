package lsp

import (
	"cmp"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// spanJob is a range to convert to byte offsets, and where they go.
type spanJob struct {
	r   Range
	out *Span
}

// fillSpans converts the ranges of jobs to byte offsets in t, as spanOf
// does, but in time of the jobs and the text also when a long answer is
// all on one long line.
func fillSpans(t *docsync.Text, jobs []spanJob) {
	fillOffsets(t, jobs)
	for _, j := range jobs {
		j.out.End = max(j.out.Start, j.out.End)
	}
}

// fillOffsets is fillSpans that converts each end by itself: a range
// that ends before it starts stays so.
func fillOffsets(t *docsync.Text, jobs []spanJob) {
	type end struct {
		p   Position
		out *int
	}
	ends := make([]end, 0, 2*len(jobs))
	for _, j := range jobs {
		ends = append(ends, end{j.r.Start, &j.out.Start}, end{j.r.End, &j.out.End})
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
}

// rangesOf returns the ranges of spans in t: fillSpans the other way, as
// cheap on one long line.
func rangesOf(t *docsync.Text, spans []Span) []Range {
	type end struct {
		off int
		out *Position
	}
	out := make([]Range, len(spans))
	ends := make([]end, 0, 2*len(spans))
	for i, s := range spans {
		ends = append(ends, end{s.Start, &out[i].Start}, end{s.End, &out[i].End})
	}
	slices.SortFunc(ends, func(a, b end) int { return cmp.Compare(a.off, b.off) })
	w := t.Walk()
	for _, e := range ends {
		*e.out = Position(w.Pos(e.off))
	}
	return out
}
