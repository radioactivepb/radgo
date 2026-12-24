package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// DiagnosticReport is the answer to Document.PullDiagnostics. Keep it to
// ask for the next one.
//
// Experimental: new in 0.6.
type DiagnosticReport struct {
	// Diagnostics are the document's diagnostics, with Spans in the text
	// of the Pending's Version, at most Options.MaxItems of them.
	Diagnostics []Diagnostic
	// Unchanged says that the server's diagnostics are the same as in
	// the report passed to PullDiagnostics; Diagnostics holds them all
	// the same.
	Unchanged bool

	doc      *Document
	resultID string
}

// PullDiagnostics asks for the document's diagnostics
// (textDocument/diagnostic), for servers whose
// Capabilities().PullDiagnostics is set; many offer it only with
// Options.PullDiagnostics. prev is the last report for this document, or
// nil: with it a server can answer that nothing changed, without sending
// everything again. prev is not modified, and not used after the call
// returns. A nil report with a nil error means the server gave none.
//
// A server that is not ready may answer with an error that matches
// ErrCancelled: ask again after the next change or
// DocumentOptions.OnDiagnosticsRefresh. Diagnostics that the server
// sends on its own still arrive at DocumentOptions.OnDiagnostics; a
// server that does both may report different things in the two, so keep
// them apart. Related documents are not asked for.
//
// Experimental: new in 0.6.
func (d *Document) PullDiagnostics(prev *DiagnosticReport) *Pending[*DiagnosticReport] {
	if !d.c.caps.PullDiagnostics {
		return unsupported[*DiagnosticReport](d, "pull diagnostics")
	}
	p := map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	if id := d.c.caps.diagnosticID; id != "" {
		p["identifier"] = id
	}
	var before []Diagnostic
	sent := prev != nil && prev.doc == d && prev.resultID != ""
	if sent {
		p["previousResultId"] = prev.resultID
		before = slices.Clone(prev.Diagnostics)
	}
	params := func(func(int) Position) any { return p }
	return request(d, "textDocument/diagnostic", params, func(raw json.RawMessage, t *docsync.Text, _ int32) (*DiagnosticReport, error) {
		return d.decodeReport(raw, t, sent, before)
	})
}

// decodeReport decodes a diagnostic report about the text t. sent says
// that a previous report was named, whose diagnostics are before.
func (d *Document) decodeReport(raw json.RawMessage, t *docsync.Text, sent bool, before []Diagnostic) (*DiagnosticReport, error) {
	var w struct {
		Kind     string          `json:"kind"`
		ResultID string          `json:"resultId"`
		Items    json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	r := &DiagnosticReport{doc: d, resultID: w.ResultID}
	switch {
	case w.Kind == "unchanged" && sent:
		r.Unchanged, r.Diagnostics = true, before
	case w.Kind == "full" || w.Kind == "" && !isNull(w.Items):
		// gopls sends a full report with an empty kind.
		var list []json.RawMessage
		if !isNull(w.Items) {
			var err error
			// Diagnostics over the limit are cut, as pushed ones are.
			if list, err = elements(w.Items, d.c.opt.MaxItems); err != nil && !errors.Is(err, ErrTooLarge) {
				return nil, err
			}
		}
		r.Diagnostics = make([]Diagnostic, 0, len(list))
		for _, x := range list {
			var g Diagnostic
			if json.Unmarshal(x, &g) == nil {
				r.Diagnostics = append(r.Diagnostics, g)
			}
		}
	default:
		return nil, fmt.Errorf("a diagnostic report of kind %q", w.Kind)
	}
	var ps positions
	for i := range r.Diagnostics {
		ps.span(r.Diagnostics[i].Range, &r.Diagnostics[i].Span)
	}
	ps.resolve(t)
	return r, nil
}
