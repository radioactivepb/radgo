package lsp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// SemanticToken is one piece of a document that the server gave a
// meaning: a name, usually. It never holds a line break.
//
// Experimental: new in 0.4.
type SemanticToken struct {
	// Span is where it is, in the text of the Pending's Version.
	Span Span
	// Type is what it is, such as "function", "parameter" or "type". The
	// server names its types (ServerCapabilities.SemanticTokenTypes);
	// most use the names of the LSP specification.
	Type string
	// Modifiers say more about it, such as "declaration", "readonly" or
	// "defaultLibrary". Tokens share these slices: do not modify them.
	Modifiers []string
}

// SemanticTokens is an answer to Document.SemanticTokens,
// SemanticTokensDelta or SemanticTokensRange. Keep it to ask for the next
// one with SemanticTokensDelta.
//
// Experimental: new in 0.4.
type SemanticTokens struct {
	// Tokens are in text order and do not overlap.
	Tokens []SemanticToken

	doc      *Document
	resultID string
	data     []uint32 // as the server encodes them, when a delta can follow
}

const (
	// semanticFields is how many numbers encode one token.
	semanticFields = 5
	// maxModifierSets is how many different sets of modifiers one answer
	// may use; tokens with others have none. Real servers use some tens.
	maxModifierSets = 4096
)

// SemanticTokens asks for the semantic tokens of the whole document
// (textDocument/semanticTokens/full). A nil answer with a nil error means
// the server has none. More than Options.MaxSemanticTokens fail with
// ErrTooLarge; SemanticTokensRange may still work then.
//
// Experimental: new in 0.4.
func (d *Document) SemanticTokens() *Pending[*SemanticTokens] {
	return d.SemanticTokensDelta(nil)
}

// SemanticTokensDelta asks as SemanticTokens does, but gets only what
// changed since prev, the last answer for the whole document
// (textDocument/semanticTokens/full/delta). The answer holds all the
// tokens all the same. It asks for the whole when prev is nil, is not
// from this Document or cannot be built on, or when the server gives no
// deltas, so it can be used for every request but the first. When it
// fails with an error other than ErrCancelled or ErrContentModified, ask
// with SemanticTokens next: the server and the client may no longer
// agree on what prev was. prev is not modified.
//
// Experimental: new in 0.4.
func (d *Document) SemanticTokensDelta(prev *SemanticTokens) *Pending[*SemanticTokens] {
	if !d.c.caps.SemanticTokens {
		return unsupported[*SemanticTokens](d, "semantic tokens")
	}
	method := "textDocument/semanticTokens/full"
	p := map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	var base []uint32
	delta := false
	if d.c.caps.SemanticTokensDelta && prev != nil && prev.doc == d && prev.resultID != "" {
		method += "/delta"
		p["previousResultId"] = prev.resultID
		base, delta = prev.data, true
	}
	return request(d, method, func(func(int) Position) any { return p }, func(raw json.RawMessage, t *docsync.Text, _ int32) (*SemanticTokens, error) {
		return d.decodeSemanticTokens(raw, delta, base, t)
	})
}

// SemanticTokensRange asks for the semantic tokens from byte offset start
// to end (textDocument/semanticTokens/range), such as the lines in view.
// The server may also give tokens near the range. The answer cannot be
// used for SemanticTokensDelta.
//
// Experimental: new in 0.4.
func (d *Document) SemanticTokensRange(start, end int) *Pending[*SemanticTokens] {
	if !d.c.caps.SemanticTokensRange {
		return unsupported[*SemanticTokens](d, "semantic tokens for a range")
	}
	params := func(at func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}, "range": Range{at(start), at(end)}}
	}
	return request(d, "textDocument/semanticTokens/range", params, func(raw json.RawMessage, t *docsync.Text, _ int32) (*SemanticTokens, error) {
		r, err := d.decodeSemanticTokens(raw, false, nil, t)
		if err != nil {
			return nil, err
		}
		r.resultID, r.data = "", nil
		return r, nil
	})
}

// decodeSemanticTokens decodes an answer about the text t; with delta it
// may be edits of base.
func (d *Document) decodeSemanticTokens(raw json.RawMessage, delta bool, base []uint32, t *docsync.Text) (*SemanticTokens, error) {
	caps := d.c.caps
	id, data, err := semanticData(raw, delta, base, d.c.opt.MaxSemanticTokens)
	if err != nil {
		return nil, err
	}
	r := &SemanticTokens{doc: d, Tokens: semanticTokens(data, t, caps.SemanticTokenTypes, caps.SemanticTokenModifiers)}
	if caps.SemanticTokensDelta && id != "" {
		r.resultID, r.data = id, data
	}
	return r, nil
}

// semanticEdit is one SemanticTokensEdit: Data replaces DeleteCount
// numbers from Start on, in the numbers of the previous result.
type semanticEdit struct {
	Start       uint32   `json:"start"`
	DeleteCount uint32   `json:"deleteCount"`
	Data        []uint32 `json:"data"`
}

// semanticData returns the numbers of an answer: its own, or, for a delta
// answered with edits, base with them made. base is not modified. More
// than maxTokens tokens are ErrTooLarge.
func semanticData(raw json.RawMessage, delta bool, base []uint32, maxTokens int) (id string, data []uint32, err error) {
	// Look at how many numbers there can be before decoding them. An edit
	// has two more than its data.
	if bytes.Count(raw, []byte{','})/(semanticFields+3)-2 > maxTokens {
		return "", nil, ErrTooLarge
	}
	var x struct {
		ResultID string         `json:"resultId"`
		Data     []uint32       `json:"data"`
		Edits    []semanticEdit `json:"edits"`
	}
	if err := json.Unmarshal(raw, &x); err != nil {
		return "", nil, err
	}
	data = x.Data
	if delta && data == nil {
		if data, err = applySemanticEdits(base, x.Edits, maxTokens); err != nil {
			return "", nil, err
		}
	}
	switch {
	case len(data)%semanticFields != 0:
		return "", nil, fmt.Errorf("%d numbers do not make whole tokens", len(data))
	case len(data)/semanticFields > maxTokens:
		return "", nil, ErrTooLarge
	}
	return x.ResultID, data, nil
}

// applySemanticEdits returns base with edits made, at most maxTokens
// tokens. The edits' places are all in base, in any order.
func applySemanticEdits(base []uint32, edits []semanticEdit, maxTokens int) ([]uint32, error) {
	if len(edits) == 0 {
		return base, nil
	}
	slices.SortStableFunc(edits, func(a, b semanticEdit) int { return cmp.Compare(a.Start, b.Start) })
	n, at := uint64(len(base)), uint64(0)
	for _, e := range edits {
		if uint64(e.Start) < at || uint64(e.Start)+uint64(e.DeleteCount) > uint64(len(base)) {
			return nil, errors.New("semantic token edits overlap or are outside the previous result")
		}
		at = uint64(e.Start) + uint64(e.DeleteCount)
		n += uint64(len(e.Data)) - uint64(e.DeleteCount)
	}
	if n/semanticFields > uint64(maxTokens) {
		return nil, ErrTooLarge
	}
	out := make([]uint32, 0, n)
	from := 0
	for _, e := range edits {
		out = append(append(out, base[from:e.Start]...), e.Data...)
		from = int(e.Start) + int(e.DeleteCount)
	}
	return append(out, base[from:]...), nil
}

// semanticTokens decodes whole tokens: for each, how many lines after the
// one before it starts, how many UTF-16 units after the one before it (on
// the same line) or the line's start, its length, its type and a bit per
// modifier. Lengths are cut at the line's end and at the next token's
// start; tokens outside the text, empty ones and those of a type with no
// name are left out. It takes time in the numbers and the text's length.
func semanticTokens(data []uint32, t *docsync.Text, types, mods []string) []SemanticToken {
	out := make([]SemanticToken, 0, len(data)/semanticFields)
	named := map[uint32][]string{0: nil}
	known := uint32(1<<min(len(mods), 32) - 1)
	w := t.Walk()
	line, col := int64(0), uint64(0)
	for ; len(data) >= semanticFields; data = data[semanticFields:] {
		if data[0] > 0 {
			line, col = line+int64(data[0]), 0
		}
		col += uint64(data[1])
		if !w.Line(line) {
			break // so are all after it
		}
		end := col + uint64(data[2])
		if len(data) >= 2*semanticFields && data[semanticFields] == 0 {
			end = min(end, col+uint64(data[semanticFields+1]))
		}
		tok := SemanticToken{Span: Span{Start: w.Offset(col)}}
		tok.Span.End = w.Offset(end)
		if tok.Span.End <= tok.Span.Start || uint64(data[3]) >= uint64(len(types)) || types[data[3]] == "" {
			continue
		}
		tok.Type = types[data[3]]
		bits := data[4] & known
		names, ok := named[bits]
		if !ok && len(named) < maxModifierSets {
			for i, m := range mods[:min(len(mods), 32)] {
				if bits&(1<<i) != 0 && m != "" {
					names = append(names, m)
				}
			}
			named[bits] = names
		}
		tok.Modifiers = names
		out = append(out, tok)
	}
	return out
}
