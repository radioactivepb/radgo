package lsp

import (
	"encoding/json"
	"math"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// Kinds of folding ranges. A server may send others, or none.
//
// Experimental: new in 0.6.
const (
	FoldComment = "comment"
	FoldImports = "imports"
	FoldRegion  = "region" // such as between #region and #endregion
)

// FoldingRange is a part of a document that can be folded away.
//
// Experimental: new in 0.6.
type FoldingRange struct {
	// StartLine and EndLine are the first and last line of the part,
	// counted from zero. An editor that folds whole lines keeps
	// StartLine in view and hides those after it, through EndLine.
	StartLine, EndLine uint32
	// Kind is FoldComment, FoldImports, FoldRegion, another word of the
	// server's, or empty.
	Kind string
	// CollapsedText, if not empty, is what to show for the folded part.
	CollapsedText string
	// Span is the part to the character, as byte offsets in the text of
	// the Pending's Version. Where the server named no character, it
	// starts at the end of StartLine and ends at the end of EndLine.
	Span Span
}

// FoldingRanges asks for the parts of the document that can be folded
// (textDocument/foldingRange). More than Options.MaxItems fail with
// ErrTooLarge.
//
// Experimental: new in 0.6.
func (d *Document) FoldingRanges() *Pending[[]FoldingRange] {
	if !d.c.caps.FoldingRange {
		return unsupported[[]FoldingRange](d, "folding ranges")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/foldingRange", params, d.decodeFoldingRanges)
}

func (d *Document) decodeFoldingRanges(raw json.RawMessage, t *docsync.Text, _ int32) ([]FoldingRange, error) {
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
		ranges = append(ranges, r)
		out = append(out, FoldingRange{StartLine: *w.StartLine, EndLine: *w.EndLine, Kind: w.Kind, CollapsedText: w.CollapsedText})
	}
	var ps positions
	for i := range out {
		ps.span(ranges[i], &out[i].Span)
	}
	ps.resolve(t)
	return out, nil
}
