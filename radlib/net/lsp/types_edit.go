package lsp

import (
	"encoding/json"
	"errors"
	"math"
)

// FormattingOptions says how to format.
type FormattingOptions struct {
	TabSize                int  `json:"tabSize"`
	InsertSpaces           bool `json:"insertSpaces"`
	TrimTrailingWhitespace bool `json:"trimTrailingWhitespace,omitempty"`
	InsertFinalNewline     bool `json:"insertFinalNewline,omitempty"`
	TrimFinalNewlines      bool `json:"trimFinalNewlines,omitempty"`
}

// PrepareRename is the answer to a prepare-rename request: the text a
// rename at that place would change.
type PrepareRename struct {
	// Range and Span (byte offsets in the request's version) are the
	// text to rename. HasSpan is false when the server leaves that to
	// the client (DefaultBehavior), which then takes the word at the
	// place asked about.
	Range   Range
	Span    Span
	HasSpan bool
	// Placeholder, if not empty, is the text to offer as the new name.
	Placeholder     string
	DefaultBehavior bool
}

// UnmarshalJSON accepts a Range, {range, placeholder} or
// {defaultBehavior}.
func (p *PrepareRename) UnmarshalJSON(b []byte) error {
	var o struct {
		Range           *Range    `json:"range"`
		Placeholder     string    `json:"placeholder"`
		DefaultBehavior bool      `json:"defaultBehavior"`
		Start           *Position `json:"start"`
		End             *Position `json:"end"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*p = PrepareRename{Placeholder: o.Placeholder, DefaultBehavior: o.DefaultBehavior}
	switch {
	case o.Range != nil:
		p.Range, p.HasSpan = *o.Range, true
	case o.Start != nil && o.End != nil:
		p.Range, p.HasSpan = Range{*o.Start, *o.End}, true
	}
	return nil
}

// CodeAction is a fix or refactoring the server offers. Either Edit or
// Command, or both, says what it does; when both are nil and the server
// resolves actions, ResolveCodeAction fills in Edit.
type CodeAction struct {
	Title string `json:"title"`
	// Kind is a dotted kind such as "quickfix" or
	// "source.organizeImports"; empty for a bare command.
	Kind        string       `json:"kind,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	IsPreferred bool         `json:"isPreferred,omitempty"`
	// Disabled, if not empty, is why the action cannot be used now.
	Disabled string          `json:"-"`
	Edit     *WorkspaceEdit  `json:"edit,omitempty"`
	Command  *Command        `json:"command,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`

	raw     json.RawMessage // as received, sent back to resolve it
	version int32           // of the code action request
	bare    bool            // a bare Command, which is not resolved
}

// UnmarshalJSON accepts a CodeAction or a bare Command. An action whose
// edit creates, renames or deletes files comes with Disabled set.
func (a *CodeAction) UnmarshalJSON(b []byte) error { return a.decode(b, math.MaxInt) }

// decode is UnmarshalJSON for an action of at most limit edits; for more
// it fails with ErrTooLarge.
func (a *CodeAction) decode(b []byte, limit int) error {
	var probe struct {
		Command json.RawMessage `json:"command"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	if len(probe.Command) > 0 && probe.Command[0] == '"' {
		var c Command
		if err := json.Unmarshal(b, &c); err != nil {
			return err
		}
		*a = CodeAction{Title: c.Title, Command: &c, bare: true}
		return nil
	}
	type plain CodeAction
	var w struct {
		plain
		Disabled *struct {
			Reason string `json:"reason"`
		} `json:"disabled"`
		Edit json.RawMessage `json:"edit"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*a = CodeAction(w.plain)
	if !isNull(w.Edit) {
		var e WorkspaceEdit
		switch err := e.decode(w.Edit, limit); {
		case errors.Is(err, ErrUnsupported):
			w.Disabled = &struct {
				Reason string `json:"reason"`
			}{"it creates, renames or deletes files"}
		case err != nil:
			return err
		default:
			a.Edit = &e
		}
	}
	if w.Disabled != nil {
		a.Disabled = w.Disabled.Reason
		if a.Disabled == "" {
			a.Disabled = "disabled"
		}
	}
	a.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON sends the action as it was received, for resolve.
func (a CodeAction) MarshalJSON() ([]byte, error) {
	if a.raw != nil {
		return a.raw, nil
	}
	type plain CodeAction
	return json.Marshal(plain(a))
}

// edits counts the text edits in a workspace edit.
func (w *WorkspaceEdit) edits() int {
	if w == nil {
		return 0
	}
	n := 0
	for _, es := range w.Changes {
		n += len(es)
	}
	return n
}
