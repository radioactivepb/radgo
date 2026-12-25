package lsp

import "git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"

// offsetsOf converts n ranges to byte offsets in t, as fillOffsets does.
func offsetsOf(t *docsync.Text, n int, at func(int) Range) []Span {
	out := make([]Span, n)
	jobs := make([]spanJob, n)
	for i := range out {
		jobs[i] = spanJob{at(i), &out[i]}
	}
	fillOffsets(t, jobs)
	return out
}
