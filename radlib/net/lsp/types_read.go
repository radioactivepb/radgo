package lsp

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// MarkupContent is text for a person: Kind is "markdown" or "plaintext".
// Older forms (MarkedString and lists of them) are converted to
// markdown.
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// UnmarshalJSON accepts MarkupContent, a string, a MarkedString
// ({language, value}) or a list of those.
func (m *MarkupContent) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*m = MarkupContent{Kind: "plaintext", Value: s}
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(b, &list) == nil {
		var parts []string
		for _, x := range list {
			if len(x) > 0 && x[0] == '[' {
				return errors.New("lsp: a list inside a list of MarkedStrings")
			}
			var p MarkupContent
			if err := p.UnmarshalJSON(x); err != nil {
				return err
			}
			parts = append(parts, p.Value)
		}
		*m = MarkupContent{Kind: "markdown", Value: strings.Join(parts, "\n\n")}
		return nil
	}
	var o struct {
		Kind     string `json:"kind"`
		Value    string `json:"value"`
		Language string `json:"language"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	switch {
	case o.Kind != "":
		*m = MarkupContent{Kind: o.Kind, Value: o.Value}
	default: // MarkedString {language, value}
		*m = MarkupContent{Kind: "markdown", Value: "```" + o.Language + "\n" + o.Value + "\n```"}
	}
	return nil
}

// CompletionTriggerKind says why completion was asked for.
type CompletionTriggerKind int

// Completion trigger kinds.
const (
	TriggerInvoked    CompletionTriggerKind = 1 // typed a word, or Ctrl+Space
	TriggerCharacter  CompletionTriggerKind = 2 // typed one of the server's trigger characters
	TriggerIncomplete CompletionTriggerKind = 3 // asked again for an incomplete list
)

// CompletionContext says why completion was asked for.
type CompletionContext struct {
	TriggerKind      CompletionTriggerKind `json:"triggerKind"`
	TriggerCharacter string                `json:"triggerCharacter,omitempty"`
}

// CompletionList is the answer to a completion request.
type CompletionList struct {
	// IsIncomplete says typing more should ask again
	// (TriggerIncomplete) rather than only filter the list.
	IsIncomplete bool
	Items        []CompletionItem
}

// CompletionItemKind says what a completion is, for an icon beside it. Zero
// means the server gave none.
type CompletionItemKind int

// Completion item kinds.
const (
	CompletionText          CompletionItemKind = 1
	CompletionMethod        CompletionItemKind = 2
	CompletionFunction      CompletionItemKind = 3
	CompletionConstructor   CompletionItemKind = 4
	CompletionField         CompletionItemKind = 5
	CompletionVariable      CompletionItemKind = 6
	CompletionClass         CompletionItemKind = 7
	CompletionInterface     CompletionItemKind = 8
	CompletionModule        CompletionItemKind = 9
	CompletionProperty      CompletionItemKind = 10
	CompletionUnit          CompletionItemKind = 11
	CompletionValue         CompletionItemKind = 12
	CompletionEnum          CompletionItemKind = 13
	CompletionKeyword       CompletionItemKind = 14
	CompletionSnippet       CompletionItemKind = 15
	CompletionColor         CompletionItemKind = 16
	CompletionFile          CompletionItemKind = 17
	CompletionReference     CompletionItemKind = 18
	CompletionFolder        CompletionItemKind = 19
	CompletionEnumMember    CompletionItemKind = 20
	CompletionConstant      CompletionItemKind = 21
	CompletionStruct        CompletionItemKind = 22
	CompletionEvent         CompletionItemKind = 23
	CompletionOperator      CompletionItemKind = 24
	CompletionTypeParameter CompletionItemKind = 25
)

// InsertTextFormat says how the text of a completion is written. Zero means
// the server gave none: plain text.
type InsertTextFormat int

// Insert text formats.
const (
	InsertPlainText InsertTextFormat = 1
	InsertSnippet   InsertTextFormat = 2 // with tab stops and placeholders: see ParseSnippet
)

// CompletionItem is one completion. Text gives what to insert.
type CompletionItem struct {
	Label string `json:"label"`
	// LabelDetail and LabelDescription are labelDetails' detail (shown
	// right after the label, such as a signature) and description.
	LabelDetail, LabelDescription string             `json:"-"`
	Kind                          CompletionItemKind `json:"kind,omitempty"`
	Detail                        string             `json:"detail,omitempty"`
	Documentation                 *MarkupContent
	Deprecated                    bool
	Preselect                     bool   `json:"preselect,omitempty"`
	SortText                      string `json:"sortText,omitempty"`
	FilterText                    string `json:"filterText,omitempty"`
	InsertText                    string `json:"insertText,omitempty"`
	// InsertTextFormat is InsertSnippet for a snippet, which servers send when
	// Options.Snippets asks for them (and some always): Text removes the
	// placeholders, Snippet keeps them as tab stops.
	InsertTextFormat InsertTextFormat `json:"insertTextFormat,omitempty"`
	// TextEdit replaces a range with its NewText; the client takes the
	// insert range of an InsertReplaceEdit.
	TextEdit            *TextEdit
	AdditionalTextEdits []TextEdit `json:"additionalTextEdits,omitempty"`
	CommitCharacters    []string   `json:"commitCharacters,omitempty"`
	Command             *Command   `json:"command,omitempty"`
	Data                json.RawMessage
	// Span is TextEdit's range as byte offsets in the text of the
	// request's version; HasSpan is false without a TextEdit.
	Span    Span `json:"-"`
	HasSpan bool `json:"-"`

	raw     json.RawMessage // as received, sent back to resolve it
	version int32           // of the completion request
}

// UnmarshalJSON decodes an item and keeps its JSON for resolving it.
func (it *CompletionItem) UnmarshalJSON(b []byte) error {
	type plain CompletionItem
	var w struct {
		plain
		LabelDetails *struct {
			Detail      string `json:"detail"`
			Description string `json:"description"`
		} `json:"labelDetails"`
		Documentation *MarkupContent  `json:"documentation"`
		Deprecated    bool            `json:"deprecated"`
		Tags          []int           `json:"tags"`
		TextEdit      json.RawMessage `json:"textEdit"`
		Data          json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*it = CompletionItem(w.plain)
	if d := w.LabelDetails; d != nil {
		it.LabelDetail, it.LabelDescription = d.Detail, d.Description
	}
	it.Documentation, it.Data = w.Documentation, w.Data
	it.Deprecated = w.Deprecated
	for _, t := range w.Tags {
		it.Deprecated = it.Deprecated || t == 1
	}
	if !isNull(w.TextEdit) {
		var e struct {
			Range   *Range `json:"range"`
			Insert  *Range `json:"insert"`
			NewText string `json:"newText"`
		}
		if err := json.Unmarshal(w.TextEdit, &e); err != nil {
			return err
		}
		r := e.Range
		if r == nil {
			r = e.Insert
		}
		if r != nil {
			it.TextEdit = &TextEdit{Range: *r, NewText: e.NewText}
		}
	}
	it.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON sends the item as it was received, for resolve.
func (it CompletionItem) MarshalJSON() ([]byte, error) {
	if it.raw != nil {
		return it.raw, nil
	}
	type plain CompletionItem
	return json.Marshal(plain(it))
}

// Text returns what accepting the item inserts: TextEdit's text, else
// InsertText, else Label, with snippet placeholders ($1, ${2:name})
// replaced by their default text.
func (it *CompletionItem) Text() string {
	s := it.Label
	switch {
	case it.TextEdit != nil:
		s = it.TextEdit.NewText
	case it.InsertText != "":
		s = it.InsertText
	}
	if it.InsertTextFormat == InsertSnippet {
		s = stripSnippet(s)
	}
	return s
}

// stripSnippet removes snippet syntax: tab stops go, placeholders keep
// their default text, choices their first choice, and \$ \} \\ escapes
// become the plain character.
func stripSnippet(s string) string {
	var b strings.Builder
	depth := 0 // open placeholders
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte(`$}\,|`, s[i+1]) >= 0:
			b.WriteByte(s[i+1])
			i += 2
		case c == '}' && depth > 0:
			depth--
			i++
		case c == '$' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			i++
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		case c == '$' && i+1 < len(s) && s[i+1] == '{':
			j := i + 2
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '_' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= 'a' && s[j] <= 'z') {
				j++
			}
			switch {
			case j < len(s) && s[j] == ':':
				depth++
				i = j + 1
			case j < len(s) && s[j] == '|':
				end := strings.IndexByte(s[j+1:], '|')
				if end < 0 {
					b.WriteString(s[i:])
					return b.String()
				}
				first, _, _ := strings.Cut(s[j+1:j+1+end], ",")
				b.WriteString(first)
				i = j + 1 + end + 1
				if i < len(s) && s[i] == '}' {
					i++
				}
			case j < len(s) && s[j] == '}':
				i = j + 1
			default:
				b.WriteByte(c)
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// Hover is hover text for a place in a document.
type Hover struct {
	Contents MarkupContent `json:"contents"`
	// Range, if the server gave one, is the text the hover is about;
	// Span is it as byte offsets in the request's version.
	Range   *Range `json:"range,omitempty"`
	Span    Span   `json:"-"`
	HasSpan bool   `json:"-"`
}

// SignatureHelpTriggerKind says why signature help was asked for.
type SignatureHelpTriggerKind int

// Signature help trigger kinds.
const (
	SignatureInvoked       SignatureHelpTriggerKind = 1
	SignatureTriggerChar   SignatureHelpTriggerKind = 2
	SignatureContentChange SignatureHelpTriggerKind = 3
)

// SignatureHelpContext says why signature help was asked for.
type SignatureHelpContext struct {
	TriggerKind      SignatureHelpTriggerKind `json:"triggerKind"`
	TriggerCharacter string                   `json:"triggerCharacter,omitempty"`
	IsRetrigger      bool                     `json:"isRetrigger"`
	// ActiveSignatureHelp is the help showing, if any.
	ActiveSignatureHelp *SignatureHelp `json:"activeSignatureHelp,omitempty"`
}

// SignatureHelp is the signatures of the call around a place.
type SignatureHelp struct {
	Signatures      []SignatureInformation `json:"signatures"`
	ActiveSignature int                    `json:"activeSignature"`
	ActiveParameter int                    `json:"activeParameter"`
}

// SignatureInformation is one signature.
type SignatureInformation struct {
	Label         string                 `json:"label"`
	Documentation *MarkupContent         `json:"documentation,omitempty"`
	Parameters    []ParameterInformation `json:"parameters,omitempty"`
	// ActiveParameter, if not negative, overrides SignatureHelp's.
	ActiveParameter int `json:"-"`
}

// UnmarshalJSON fills ActiveParameter (-1 when absent) and the
// parameters' byte offsets into Label.
func (s *SignatureInformation) UnmarshalJSON(b []byte) error {
	type plain SignatureInformation
	var w struct {
		plain
		ActiveParameter *int `json:"activeParameter"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*s = SignatureInformation(w.plain)
	s.ActiveParameter = -1
	if w.ActiveParameter != nil {
		s.ActiveParameter = *w.ActiveParameter
	}
	for i := range s.Parameters {
		s.Parameters[i].locate(s.Label)
	}
	return nil
}

// ParameterInformation is one parameter of a signature.
type ParameterInformation struct {
	// Label is the parameter's text; Start and End are its byte offsets
	// in the signature's label (both zero when it is not found there).
	Label         string
	Start, End    int
	Documentation *MarkupContent
	offsets       *[2]int // UTF-16 offsets, when the server sent them
}

// UnmarshalJSON accepts a string label or UTF-16 offsets into the
// signature's label.
func (p *ParameterInformation) UnmarshalJSON(b []byte) error {
	var w struct {
		Label         json.RawMessage `json:"label"`
		Documentation *MarkupContent  `json:"documentation"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*p = ParameterInformation{Documentation: w.Documentation}
	var off [2]int
	if json.Unmarshal(w.Label, &off) == nil {
		p.offsets = &off
		return nil
	}
	return json.Unmarshal(w.Label, &p.Label)
}

// MarshalJSON sends the parameter with a string label.
func (p ParameterInformation) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Label         string         `json:"label"`
		Documentation *MarkupContent `json:"documentation,omitempty"`
	}{p.Label, p.Documentation})
}

func (p *ParameterInformation) locate(sig string) {
	if p.offsets != nil {
		p.Start, p.End = utf16ToByte(sig, p.offsets[0]), utf16ToByte(sig, p.offsets[1])
		if p.End < p.Start {
			p.End = p.Start
		}
		p.Label = sig[p.Start:p.End]
		return
	}
	if i := strings.Index(sig, p.Label); i >= 0 && p.Label != "" {
		p.Start, p.End = i, i+len(p.Label)
	}
}

// utf16ToByte returns the byte offset of UTF-16 offset n in s, clamped.
func utf16ToByte(s string, n int) int {
	u := 0
	for i, r := range s {
		if u >= n {
			return i
		}
		if r == utf8.RuneError {
			u++
		} else {
			u += utf16.RuneLen(r)
		}
	}
	return len(s)
}
