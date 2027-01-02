package lsp

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// PrepareRename asks whether the symbol at byte offset off can be renamed
// (textDocument/prepareRename). A nil answer with a nil error means it
// cannot. When the server does not support it, the answer is a
// PrepareRename with DefaultBehavior set, so the caller can go on.
func (d *Document) PrepareRename(off int) *Pending[*PrepareRename] {
	if !d.c.caps.Rename {
		return unsupported[*PrepareRename](d, "rename")
	}
	if !d.c.caps.PrepareRename {
		p := newPending[*PrepareRename](d.Version())
		p.finish(&PrepareRename{DefaultBehavior: true}, nil)
		return p
	}
	return request(d, "textDocument/prepareRename", d.posParams(off, nil), func(raw json.RawMessage, t *docsync.Text, _ int32) (*PrepareRename, error) {
		var r PrepareRename
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.HasSpan {
			r.Span = spanOf(t, r.Range)
		}
		return &r, nil
	})
}

// Rename asks for the edits that rename the symbol at byte offset off to
// newName (textDocument/rename). The edits for this document without a
// version in the answer's Versions refer to the text of the Pending's
// Version; pass them to Apply with it.
func (d *Document) Rename(off int, newName string) *Pending[*WorkspaceEdit] {
	if !d.c.caps.Rename {
		return unsupported[*WorkspaceEdit](d, "rename")
	}
	return request(d, "textDocument/rename", d.posParams(off, map[string]any{"newName": newName}), d.decodeWorkspaceEdit)
}

func (d *Document) decodeWorkspaceEdit(raw json.RawMessage, _ *docsync.Text, _ int32) (*WorkspaceEdit, error) {
	var w WorkspaceEdit
	if err := w.decode(raw, d.c.opt.MaxItems); err != nil {
		if errors.Is(err, ErrUnsupported) {
			return nil, &unsupportedError{"file operations in workspace edits"}
		}
		return nil, err
	}
	return &w, nil
}

// Format asks for the edits that format the whole document
// (textDocument/formatting). They refer to the text of the Pending's
// Version; pass them to Apply with it.
func (d *Document) Format(fo FormattingOptions) *Pending[[]TextEdit] {
	if !d.c.caps.Formatting {
		return unsupported[[]TextEdit](d, "formatting")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}, "options": fo}
	}
	return request(d, "textDocument/formatting", params, d.decodeEdits)
}

// FormatRange asks for the edits that format the text from byte offset
// start to end (textDocument/rangeFormatting).
func (d *Document) FormatRange(start, end int, fo FormattingOptions) *Pending[[]TextEdit] {
	if !d.c.caps.RangeFormatting {
		return unsupported[[]TextEdit](d, "range formatting")
	}
	params := func(at func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri},
			"range": Range{at(start), at(end)}, "options": fo}
	}
	return request(d, "textDocument/rangeFormatting", params, d.decodeEdits)
}

func (d *Document) decodeEdits(raw json.RawMessage, _ *docsync.Text, _ int32) ([]TextEdit, error) {
	es, err := decodeList[TextEdit](raw, d.c.opt.MaxItems)
	if err != nil {
		return nil, err
	}
	return es, nil
}

// CodeActionTriggerKind says why code actions were asked for.
type CodeActionTriggerKind int

// Code action trigger kinds.
const (
	CodeActionInvoked   CodeActionTriggerKind = 1 // the user asked
	CodeActionAutomatic CodeActionTriggerKind = 2 // the program asked, as to show a mark where there are any
)

// CodeActionContext says what code actions are wanted for.
type CodeActionContext struct {
	// Diagnostics are those of the range, as OnDiagnostics gave them.
	Diagnostics []Diagnostic
	// Only, if not empty, limits the kinds, such as to "quickfix".
	Only []string
	// TriggerKind says why they are asked for. Zero means
	// CodeActionInvoked.
	TriggerKind CodeActionTriggerKind
}

// CodeActions asks for the fixes and refactorings for the text from byte
// offset start to end (textDocument/codeAction). Edits in the answer for
// this document without a version refer to the text of the Pending's
// Version.
func (d *Document) CodeActions(start, end int, cc CodeActionContext) *Pending[[]CodeAction] {
	if !d.c.caps.CodeAction {
		return unsupported[[]CodeAction](d, "code actions")
	}
	diags := append([]Diagnostic{}, cc.Diagnostics...) // never null: the field is required
	only := slices.Clone(cc.Only)
	why := cmp.Or(cc.TriggerKind, CodeActionInvoked)
	params := func(at func(int) Position) any {
		ctx := map[string]any{"diagnostics": diags, "triggerKind": why}
		if len(only) > 0 {
			ctx["only"] = only
		}
		return map[string]any{"textDocument": map[string]any{"uri": d.uri},
			"range": Range{at(start), at(end)}, "context": ctx}
	}
	return request(d, "textDocument/codeAction", params, func(raw json.RawMessage, _ *docsync.Text, v int32) ([]CodeAction, error) {
		list, err := elements(raw, d.c.opt.MaxItems)
		if err != nil {
			return nil, err
		}
		out := make([]CodeAction, 0, len(list))
		left := d.c.opt.MaxItems // edits
		for _, x := range list {
			var a CodeAction
			if err := a.decode(x, left); errors.Is(err, ErrTooLarge) {
				return nil, err
			} else if err != nil {
				continue // one bad action does not spoil the list
			}
			a.version = v
			left -= a.Edit.edits()
			out = append(out, a)
		}
		return out, nil
	})
}

// ResolveCodeAction asks for the rest of an action (codeAction/resolve),
// usually its Edit, whose edits then refer to the text of the Pending's
// Version. An action that has an Edit already, or a server that does not
// resolve actions, gives a copy of a back, and the Pending's Version is
// that of the code action request. a is not used after the call returns.
func (d *Document) ResolveCodeAction(a *CodeAction) *Pending[*CodeAction] {
	orig := *a
	if !d.c.caps.CodeActionResolve || orig.Edit != nil || orig.Disabled != "" || orig.bare {
		v := orig.version
		if v == 0 {
			v = d.Version()
		}
		p := newPending[*CodeAction](v)
		p.finish(&orig, nil)
		return p
	}
	body, err := json.Marshal(orig)
	if err != nil {
		return failed[*CodeAction](d.Version(), err)
	}
	params := func(func(int) Position) any { return json.RawMessage(body) }
	return request(d, "codeAction/resolve", params, func(raw json.RawMessage, _ *docsync.Text, _ int32) (*CodeAction, error) {
		var r CodeAction
		if err := r.decode(raw, d.c.opt.MaxItems); err != nil {
			return nil, err
		}
		return &r, nil
	})
}
