package lsp

import (
	"encoding/json"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// CodeLens is a command a server suggests showing above a piece of code,
// such as "run test" or "3 references".
//
// To run it, pass Command to Client.ExecuteCommand; a command that
// changes files does so through Options.OnApplyEdit. A command that is not
// in Capabilities().ExecuteCommands is one the server expects the program
// to do itself, and one with an empty Command.Command is only text.
//
// Experimental: new in 0.6.
type CodeLens struct {
	// Range is what the lens is about, and Span is it as byte offsets in
	// the text of the Pending's Version.
	Range Range
	Span  Span
	// Command is nil until the lens is resolved
	// (Document.ResolveCodeLens).
	Command *Command
	Data    json.RawMessage

	raw     json.RawMessage // as received, sent back to resolve it
	version int32           // of the request
}

// UnmarshalJSON decodes a lens and keeps its JSON for resolving it.
//
// Experimental: new in 0.6.
func (l *CodeLens) UnmarshalJSON(b []byte) error {
	var w struct {
		Range   *Range          `json:"range"`
		Command *Command        `json:"command"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	if w.Range == nil {
		return errIncomplete
	}
	*l = CodeLens{Range: *w.Range, Command: w.Command, Data: w.Data}
	l.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON sends the lens as it was received, for resolve. Changes made
// to its fields are not in it.
//
// Experimental: new in 0.6.
func (l CodeLens) MarshalJSON() ([]byte, error) {
	if l.raw != nil {
		return l.raw, nil
	}
	return json.Marshal(map[string]any{"range": l.Range, "command": l.Command, "data": l.Data})
}

// CodeLenses asks for the document's code lenses (textDocument/codeLens),
// in the order the server gave them. A lens without a Command needs
// ResolveCodeLens before it can be shown; resolve those in view.
//
// Experimental: new in 0.6.
func (d *Document) CodeLenses() *Pending[[]CodeLens] {
	if !d.c.caps.CodeLens {
		return unsupported[[]CodeLens](d, "code lens")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/codeLens", params, func(raw json.RawMessage, t *docsync.Text, v int32) ([]CodeLens, error) {
		list, err := elements(raw, d.c.opt.MaxItems)
		if err != nil {
			return nil, err
		}
		out := make([]CodeLens, 0, len(list))
		for _, x := range list {
			var l CodeLens
			if json.Unmarshal(x, &l) != nil {
				continue // one bad lens does not spoil the list
			}
			l.version = v
			out = append(out, l)
		}
		jobs := make([]spanJob, len(out))
		for i := range out {
			jobs[i] = spanJob{out[i].Range, &out[i].Span}
		}
		fillSpans(t, jobs)
		return out, nil
	})
}

// ResolveCodeLens asks for a lens's Command (codeLens/resolve). The
// answer keeps the original's Range and Span, which refer to the text of
// the CodeLenses request, also when the Pending's Version is newer: map
// them from the Version of the CodeLenses request, not from this one. A
// lens that has a Command already, or a server that does not resolve
// lenses, gives a copy of l back, and the Pending's Version is that of
// the CodeLenses request. l is not used after the call returns.
//
// Experimental: new in 0.6.
func (d *Document) ResolveCodeLens(l *CodeLens) *Pending[*CodeLens] {
	orig := *l
	if !d.c.caps.CodeLensResolve || orig.Command != nil {
		return ready(d, orig.version, &orig)
	}
	body, err := json.Marshal(orig)
	if err != nil {
		return failed[*CodeLens](d.Version(), err)
	}
	params := func(func(int) Position) any { return json.RawMessage(body) }
	return requestWith(d, "codeLens/resolve", params, true, func(raw json.RawMessage, _ *docsync.Text, _ int32) (*CodeLens, error) {
		var r CodeLens
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		r.Range, r.Span, r.version = orig.Range, orig.Span, orig.version
		return &r, nil
	})
}

// ready returns a Pending that is already done with v, for the version
// that was asked at (the current one when zero).
func ready[T any](d *Document, version int32, v T) *Pending[T] {
	if version == 0 {
		version = d.Version()
	}
	p := newPending[T](version)
	p.finish(v, nil)
	return p
}
