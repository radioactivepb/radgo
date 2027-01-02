package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
)

// Position is a place in a document as LSP counts it: a zero-based line
// and a zero-based offset in UTF-16 code units within the line.
type Position struct {
	Line      uint32 `json:"line"`
	Character uint32 `json:"character"`
}

// Range is the text between two positions, End not included.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Span is a range of an open document as byte offsets [Start, End) in
// the text of one document version (the Pending's Version, or the
// version given with diagnostics).
type Span struct {
	Start, End int
}

// Location is a range in a document, such as a definition.
type Location struct {
	URI   URI   `json:"uri"`
	Range Range `json:"range"`
	// Span is Range as byte offsets when URI is the document the
	// request was made on; otherwise it is zero and HasSpan is false.
	Span    Span `json:"-"`
	HasSpan bool `json:"-"`
}

// TextEdit replaces the text of Range with NewText.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// Command is a server command, run with Client.ExecuteCommand.
type Command struct {
	Title     string            `json:"title"`
	Command   string            `json:"command"`
	Arguments []json.RawMessage `json:"arguments,omitempty"`
}

// WorkspaceEdit is a set of edits to several documents. Changes maps a
// document to its edits; the client folds the protocol's documentChanges
// form into it, keeping the version a server gave in Versions.
// Resource operations (create, rename, delete files) are not supported:
// a workspace edit holding one fails to decode with an error that matches
// ErrUnsupported (but not errors.ErrUnsupported, which encoding/json
// replaces since Go 1.27).
type WorkspaceEdit struct {
	Changes map[URI][]TextEdit
	// Versions holds, for documents the server named with a version,
	// the version its edits are for.
	Versions map[URI]int32
}

// fileOpError is WorkspaceEdit.UnmarshalJSON's error for a file operation.
// It matches ErrUnsupported without wrapping it: an UnmarshalJSON method
// may not return an error that matches errors.ErrUnsupported, and since Go
// 1.27 encoding/json puts an error of its own in the place of one.
type fileOpError struct{}

func (fileOpError) Error() string { return "lsp: the edit creates, renames or deletes files" }

// Is reports whether target is ErrUnsupported.
func (fileOpError) Is(target error) bool { return target == ErrUnsupported }

// UnmarshalJSON decodes both the changes and the documentChanges form.
func (w *WorkspaceEdit) UnmarshalJSON(b []byte) error { return w.decode(b, math.MaxInt) }

// decode is UnmarshalJSON for at most limit edits in all; for more it
// fails with ErrTooLarge, without decoding the others.
func (w *WorkspaceEdit) decode(b []byte, limit int) error {
	var raw struct {
		Changes         map[URI]json.RawMessage `json:"changes"`
		DocumentChanges json.RawMessage         `json:"documentChanges"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*w = WorkspaceEdit{Changes: map[URI][]TextEdit{}}
	if isNull(raw.DocumentChanges) {
		// documentChanges, when present, replaces changes (the client
		// supports it).
		for u, r := range raw.Changes {
			es, err := decodeList[TextEdit](r, limit)
			if err != nil {
				return err
			}
			limit -= len(es)
			w.Changes[u] = es
		}
		return nil
	}
	docs, err := elements(raw.DocumentChanges, limit)
	if err != nil {
		return err
	}
	for _, dc := range docs {
		var d struct {
			Kind         string `json:"kind"`
			TextDocument struct {
				URI     URI    `json:"uri"`
				Version *int32 `json:"version"`
			} `json:"textDocument"`
			Edits json.RawMessage `json:"edits"`
		}
		if err := json.Unmarshal(dc, &d); err != nil {
			return err
		}
		if d.Kind != "" {
			return fileOpError{} // create, rename or delete
		}
		u := d.TextDocument.URI
		if _, twice := w.Changes[u]; twice {
			// Later entries refer to the text after earlier ones, which
			// one list of edits cannot say.
			return errors.New("lsp: a workspace edit names one document twice")
		}
		es, err := decodeList[TextEdit](d.Edits, limit)
		if err != nil {
			return err
		}
		limit -= len(es)
		w.Changes[u] = es
		if d.TextDocument.Version != nil {
			if w.Versions == nil {
				w.Versions = map[URI]int32{}
			}
			w.Versions[u] = *d.TextDocument.Version
		}
	}
	return nil
}

// MarshalJSON encodes the changes form.
func (w WorkspaceEdit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Changes map[URI][]TextEdit `json:"changes"`
	}{w.Changes})
}

// WorkspaceFolder is one root folder of the workspace.
type WorkspaceFolder struct {
	URI  URI    `json:"uri"`
	Name string `json:"name"`
}

// ServerInfo is the server's name and version from initialize.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// MessageType is the kind of a window message.
type MessageType int

// Message types.
const (
	MessageError   MessageType = 1
	MessageWarning MessageType = 2
	MessageInfo    MessageType = 3
	MessageLog     MessageType = 4
	MessageDebug   MessageType = 5
)

// Message is a window/logMessage or window/showMessage from the server.
type Message struct {
	Type    MessageType `json:"type"`
	Message string      `json:"message"`
	// Show is true for window/showMessage and showMessageRequest (meant
	// for the user), false for window/logMessage.
	Show bool `json:"-"`
}

// Progress is one work-done progress report ($/progress).
type Progress struct {
	// Token is the progress token as JSON text.
	Token string
	// Kind is "begin", "report" or "end".
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Message     string `json:"message,omitempty"`
	Percentage  *uint  `json:"percentage,omitempty"`
	Cancellable bool   `json:"cancellable,omitempty"`
}

// DiagnosticSeverity is how serious a diagnostic is.
type DiagnosticSeverity int

// Diagnostic severities. Zero means the server gave none.
const (
	SeverityError       DiagnosticSeverity = 1
	SeverityWarning     DiagnosticSeverity = 2
	SeverityInformation DiagnosticSeverity = 3
	SeverityHint        DiagnosticSeverity = 4
)

// DiagnosticTag marks a diagnostic as unnecessary code or deprecated.
type DiagnosticTag int

// Diagnostic tags.
const (
	TagUnnecessary DiagnosticTag = 1
	TagDeprecated  DiagnosticTag = 2
)

// CodeDescription points to what explains a diagnostic's code.
type CodeDescription struct {
	// Href is the address of a page. It comes from the server: check its
	// scheme before opening it.
	Href string `json:"href"`
}

// Diagnostic is an error, warning or hint about a range of a document.
type Diagnostic struct {
	Range    Range              `json:"range"`
	Severity DiagnosticSeverity `json:"severity,omitempty"`
	// Code is the diagnostic's code as JSON text (a number or a
	// string), or empty.
	Code    json.RawMessage `json:"code,omitempty"`
	Source  string          `json:"source,omitempty"`
	Message string          `json:"message"`
	Tags    []DiagnosticTag `json:"tags,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	// CodeDescription, if not nil, says where Code is explained.
	CodeDescription *CodeDescription `json:"codeDescription,omitempty"`
	// Span is Range as byte offsets in the text of the version the
	// diagnostics were given for; zero for documents not open.
	Span Span `json:"-"`
}

// isNull reports whether b is JSON null or empty.
func isNull(b []byte) bool {
	b = bytes.TrimSpace(b)
	return len(b) == 0 || bytes.Equal(b, []byte("null"))
}
