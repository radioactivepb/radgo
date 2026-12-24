package lsp

import (
	"encoding/json"
	"errors"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// CodeLens is a command that a server offers at a place in a document,
// to be shown above its line, such as "run test".
//
// Experimental: new in 0.6.
type CodeLens struct {
	// Range is the code the lens belongs to, and Span the same as byte
	// offsets in the text of the version the lenses were asked for.
	Range Range
	Span  Span
	// Command is what to show (its Title) and run (with
	// Client.ExecuteCommand). Nil until ResolveCodeLens. An empty
	// Command.Command is text only; some name a command that the editor
	// itself is meant to know, and not the server
	// (ServerCapabilities.ExecuteCommands lists the server's).
	Command *Command
	// Data is the server's own.
	Data json.RawMessage

	raw     json.RawMessage // as received, sent back to resolve it
	version int32
}

// CodeLenses asks for the document's code lenses
// (textDocument/codeLens). More than Options.MaxItems fail with
// ErrTooLarge.
//
// Experimental: new in 0.6.
func (d *Document) CodeLenses() *Pending[[]CodeLens] {
	if !d.c.caps.CodeLens {
		return unsupported[[]CodeLens](d, "code lenses")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/codeLens", params, d.decodeCodeLenses)
}

func (d *Document) decodeCodeLenses(raw json.RawMessage, t *docsync.Text, v int32) ([]CodeLens, error) {
	list, err := elements(raw, d.c.opt.MaxItems)
	if err != nil {
		return nil, err
	}
	out := make([]CodeLens, 0, len(list))
	for _, x := range list {
		l, err := decodeCodeLens(x)
		if err != nil {
			continue // one bad lens does not spoil the list
		}
		l.version = v
		out = append(out, l)
	}
	var ps positions
	for i := range out {
		ps.span(out[i].Range, &out[i].Span)
	}
	ps.resolve(t)
	return out, nil
}

func decodeCodeLens(raw json.RawMessage) (CodeLens, error) {
	var w struct {
		Range   *Range          `json:"range"`
		Command *Command        `json:"command"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return CodeLens{}, err
	}
	if w.Range == nil {
		return CodeLens{}, errors.New("a code lens without a range")
	}
	return CodeLens{Range: *w.Range, Command: w.Command, Data: w.Data, raw: raw}, nil
}

// ResolveCodeLens asks for a lens's Command (codeLens/resolve). A lens
// that has one, or a server that does not resolve lenses, gives a copy
// of l back. The answer's Range and Span stay those of l, which refer to
// the text of the CodeLenses request. l is not used after the call
// returns.
//
// Experimental: new in 0.6.
func (d *Document) ResolveCodeLens(l *CodeLens) *Pending[*CodeLens] {
	orig := *l
	if !d.c.caps.CodeLensResolve || orig.Command != nil || orig.raw == nil {
		v := orig.version
		if v == 0 {
			v = d.Version()
		}
		p := newPending[*CodeLens](v)
		p.finish(&orig, nil)
		return p
	}
	params := func(func(int) Position) any { return orig.raw }
	return request(d, "codeLens/resolve", params, func(raw json.RawMessage, _ *docsync.Text, _ int32) (*CodeLens, error) {
		r, err := decodeCodeLens(raw)
		if err != nil {
			return nil, err
		}
		r.Range, r.Span, r.version = orig.Range, orig.Span, orig.version
		return &r, nil
	})
}
