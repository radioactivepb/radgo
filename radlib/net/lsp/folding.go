package lsp

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// Folding range kinds. A range may have none, or one of the server's own.
//
// Experimental: new in 0.6.
const (
	FoldComment = "comment"
	FoldImports = "imports"
	FoldRegion  = "region"
)

// FoldingRange is a part of a document that can be folded away.
//
// Experimental: new in 0.6.
type FoldingRange struct {
	// StartLine and EndLine are the first and last line of the fold,
	// counted from 0 as the buffer counts them (buffer.Snapshot.LineOf).
	// The usual way to fold keeps StartLine in view and hides the lines
	// after it up to EndLine. EndLine can hold text to keep, such as
	// "} else {" (the client does not ask for whole-line folds); a
	// program may then fold only up to the line before it.
	StartLine, EndLine int
	// Span is the same in byte offsets of the Pending's Version, to the
	// character where the server says one; without, from the end of
	// StartLine to the end of EndLine.
	Span Span
	// Kind is FoldComment, FoldImports, FoldRegion, another word, or
	// empty.
	Kind string
	// CollapsedText, if not empty, is what to show in place of the fold.
	CollapsedText string
}

// FoldingRanges asks for the parts of the document that can be folded
// (textDocument/foldingRange), ordered by where they start, the outer
// before the inner.
//
// Experimental: new in 0.6.
func (d *Document) FoldingRanges() *Pending[[]FoldingRange] {
	if !d.c.caps.FoldingRanges {
		return unsupported[[]FoldingRange](d, "folding ranges")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/foldingRange", params, func(raw json.RawMessage, t *docsync.Text, _ int32) ([]FoldingRange, error) {
		list, err := elements(raw, d.c.opt.MaxItems)
		if err != nil {
			return nil, err
		}
		out := make([]FoldingRange, 0, len(list))
		var ranges []Range
		for _, x := range list {
			var w struct {
				StartLine      *uint32 `json:"startLine"`
				StartCharacter *uint32 `json:"startCharacter"`
				EndLine        *uint32 `json:"endLine"`
				EndCharacter   *uint32 `json:"endCharacter"`
				Kind           string  `json:"kind"`
				CollapsedText  string  `json:"collapsedText"`
			}
			if json.Unmarshal(x, &w) != nil || w.StartLine == nil || w.EndLine == nil || *w.EndLine < *w.StartLine {
				continue
			}
			r := Range{Position{*w.StartLine, math.MaxUint32}, Position{*w.EndLine, math.MaxUint32}}
			if w.StartCharacter != nil {
				r.Start.Character = *w.StartCharacter
			}
			if w.EndCharacter != nil {
				r.End.Character = *w.EndCharacter
			}
			out = append(out, FoldingRange{Kind: w.Kind, CollapsedText: w.CollapsedText})
			ranges = append(ranges, r)
		}
		jobs := make([]spanJob, len(out))
		for i := range out {
			jobs[i] = spanJob{ranges[i], &out[i].Span}
		}
		fillSpans(t, jobs)
		s := t.Snapshot()
		for i := range out {
			out[i].StartLine, out[i].EndLine = s.LineOf(out[i].Span.Start), s.LineOf(out[i].Span.End)
		}
		slices.SortStableFunc(out, func(a, b FoldingRange) int {
			return cmp.Or(cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(b.Span.End, a.Span.End))
		})
		return out, nil
	})
}
