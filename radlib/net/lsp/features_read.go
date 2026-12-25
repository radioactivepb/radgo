package lsp

import (
	"encoding/json"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// unsupported returns a Pending that failed with ErrUnsupported.
func unsupported[T any](d *Document, what string) *Pending[T] {
	return failed[T](d.Version(), &unsupportedError{what})
}

type unsupportedError struct{ what string }

func (e *unsupportedError) Error() string { return "lsp: the server does not support " + e.what }
func (e *unsupportedError) Unwrap() error { return ErrUnsupported }

// tooMany reports whether n items are over the client's limit.
func (d *Document) tooMany(n int) error {
	if n > d.c.opt.MaxItems {
		return ErrTooLarge
	}
	return nil
}

// Completion asks for the completions at byte offset off
// (textDocument/completion). A nil list with a nil error means none.
func (d *Document) Completion(off int, cc CompletionContext) *Pending[*CompletionList] {
	if !d.c.caps.Completion {
		return unsupported[*CompletionList](d, "completion")
	}
	return request(d, "textDocument/completion", d.posParams(off, map[string]any{"context": cc}), func(raw json.RawMessage, t *docsync.Text, v int32) (*CompletionList, error) {
		var l CompletionList
		list, editRange := raw, json.RawMessage(nil)
		if raw[0] != '[' {
			var w struct {
				IsIncomplete bool            `json:"isIncomplete"`
				Items        json.RawMessage `json:"items"`
				ItemDefaults *struct {
					EditRange json.RawMessage `json:"editRange"`
				} `json:"itemDefaults"`
			}
			if err := json.Unmarshal(raw, &w); err != nil {
				return nil, err
			}
			l.IsIncomplete, list = w.IsIncomplete, w.Items
			if w.ItemDefaults != nil {
				editRange = w.ItemDefaults.EditRange
			}
		}
		items, err := elements(list, d.c.opt.MaxItems)
		if err != nil {
			return nil, err
		}
		l.Items = make([]CompletionItem, 0, len(items))
		for _, x := range items {
			var it CompletionItem
			if json.Unmarshal(x, &it) != nil {
				continue // one bad item does not spoil the list
			}
			it.version = v
			l.Items = append(l.Items, it)
		}
		applyEditRange(&l, editRange)
		var with []*CompletionItem // those with a range
		for i := range l.Items {
			if it := &l.Items[i]; it.TextEdit != nil {
				with = append(with, it)
			}
		}
		for i, s := range offsetsOf(t, len(with), func(i int) Range { return with[i].TextEdit.Range }) {
			s.End = max(s.Start, s.End)
			with[i].Span, with[i].HasSpan = s, true
		}
		return &l, nil
	})
}

// applyEditRange gives items without a TextEdit the list's default edit
// range (CompletionList.itemDefaults.editRange).
func applyEditRange(l *CompletionList, raw json.RawMessage) {
	if isNull(raw) {
		return
	}
	var e struct {
		Insert *Range `json:"insert"`
	}
	var r Range
	if json.Unmarshal(raw, &e) == nil && e.Insert != nil {
		r = *e.Insert
	} else if json.Unmarshal(raw, &r) != nil {
		return
	}
	for i := range l.Items {
		it := &l.Items[i]
		if it.TextEdit == nil {
			text := it.InsertText
			if text == "" {
				text = it.Label
			}
			it.TextEdit = &TextEdit{Range: r, NewText: text}
		}
	}
}

// ResolveCompletion asks for the rest of an item (completionItem/resolve),
// such as its documentation and additionalTextEdits (an import). The
// answer is a new item made from the server's answer, except that it
// keeps the original's TextEdit, InsertText, InsertTextFormat and Span,
// which refer to the text of the completion request. Its
// AdditionalTextEdits' ranges refer to the text of the Pending's
// Version. When the server does not resolve items, a copy of the item
// comes back, and the Pending's Version is that of the completion
// request. it is not used after the call returns.
func (d *Document) ResolveCompletion(it *CompletionItem) *Pending[*CompletionItem] {
	orig := *it
	if !d.c.caps.CompletionResolve {
		v := orig.version
		if v == 0 {
			v = d.Version()
		}
		p := newPending[*CompletionItem](v)
		p.finish(&orig, nil)
		return p
	}
	body, err := json.Marshal(orig)
	if err != nil {
		return failed[*CompletionItem](d.Version(), err)
	}
	params := func(func(int) Position) any { return json.RawMessage(body) }
	return request(d, "completionItem/resolve", params, func(raw json.RawMessage, t *docsync.Text, _ int32) (*CompletionItem, error) {
		var r CompletionItem
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if err := d.tooMany(len(r.AdditionalTextEdits)); err != nil {
			return nil, err
		}
		r.TextEdit, r.Span, r.HasSpan = orig.TextEdit, orig.Span, orig.HasSpan
		r.InsertText, r.InsertTextFormat = orig.InsertText, orig.InsertTextFormat
		r.version = orig.version
		return &r, nil
	})
}

// Hover asks for hover text at byte offset off (textDocument/hover). A
// nil Hover with a nil error means none.
func (d *Document) Hover(off int) *Pending[*Hover] {
	if !d.c.caps.Hover {
		return unsupported[*Hover](d, "hover")
	}
	return request(d, "textDocument/hover", d.posParams(off, nil), func(raw json.RawMessage, t *docsync.Text, _ int32) (*Hover, error) {
		var h Hover
		if err := json.Unmarshal(raw, &h); err != nil {
			return nil, err
		}
		if h.Range != nil {
			h.Span, h.HasSpan = spanOf(t, *h.Range), true
		}
		if h.Contents.Value == "" {
			return nil, nil
		}
		return &h, nil
	})
}

// SignatureHelp asks for the signature of the call around byte offset off
// (textDocument/signatureHelp). A nil answer means none.
func (d *Document) SignatureHelp(off int, sc SignatureHelpContext) *Pending[*SignatureHelp] {
	if !d.c.caps.SignatureHelp {
		return unsupported[*SignatureHelp](d, "signature help")
	}
	return request(d, "textDocument/signatureHelp", d.posParams(off, map[string]any{"context": sc}), func(raw json.RawMessage, _ *docsync.Text, _ int32) (*SignatureHelp, error) {
		var h SignatureHelp
		if err := json.Unmarshal(raw, &h); err != nil {
			return nil, err
		}
		if err := d.tooMany(len(h.Signatures)); err != nil {
			return nil, err
		}
		if len(h.Signatures) == 0 {
			return nil, nil
		}
		h.ActiveSignature = max(0, min(h.ActiveSignature, len(h.Signatures)-1))
		return &h, nil
	})
}

// Definition asks where the symbol at byte offset off is defined
// (textDocument/definition). Declaration, TypeDefinition and
// Implementation ask the matching questions.
func (d *Document) Definition(off int) *Pending[[]Location] {
	return d.locations("textDocument/definition", d.c.caps.Definition, "definition", d.posParams(off, nil))
}

// Declaration asks where the symbol at off is declared.
func (d *Document) Declaration(off int) *Pending[[]Location] {
	return d.locations("textDocument/declaration", d.c.caps.Declaration, "declaration", d.posParams(off, nil))
}

// TypeDefinition asks where the type of the symbol at off is defined.
func (d *Document) TypeDefinition(off int) *Pending[[]Location] {
	return d.locations("textDocument/typeDefinition", d.c.caps.TypeDefinition, "type definition", d.posParams(off, nil))
}

// Implementation asks where the interface or method at off is
// implemented.
func (d *Document) Implementation(off int) *Pending[[]Location] {
	return d.locations("textDocument/implementation", d.c.caps.Implementation, "implementation", d.posParams(off, nil))
}

// References asks for the references to the symbol at off
// (textDocument/references); withDecl includes its declaration.
func (d *Document) References(off int, withDecl bool) *Pending[[]Location] {
	p := d.posParams(off, map[string]any{"context": map[string]bool{"includeDeclaration": withDecl}})
	return d.locations("textDocument/references", d.c.caps.References, "references", p)
}

// locations runs a request whose answer is Location, Location[] or
// LocationLink[]. Locations in this document get Spans.
func (d *Document) locations(method string, ok bool, what string, params func(func(int) Position) any) *Pending[[]Location] {
	if !ok {
		return unsupported[[]Location](d, what)
	}
	return request(d, method, params, func(raw json.RawMessage, t *docsync.Text, _ int32) ([]Location, error) {
		list := []json.RawMessage{raw}
		if raw[0] == '[' {
			var err error
			if list, err = elements(raw, d.c.opt.MaxItems); err != nil {
				return nil, err
			}
		}
		out := make([]Location, 0, len(list))
		var here []int // those in this document
		for _, x := range list {
			var l struct {
				URI                  URI    `json:"uri"`
				Range                *Range `json:"range"`
				TargetURI            URI    `json:"targetUri"`
				TargetSelectionRange *Range `json:"targetSelectionRange"`
				TargetRange          *Range `json:"targetRange"`
			}
			if json.Unmarshal(x, &l) != nil {
				continue
			}
			loc := Location{URI: l.URI}
			switch {
			case l.TargetURI != "" && l.TargetSelectionRange != nil:
				loc = Location{URI: l.TargetURI, Range: *l.TargetSelectionRange}
			case l.TargetURI != "" && l.TargetRange != nil:
				loc = Location{URI: l.TargetURI, Range: *l.TargetRange}
			case l.Range != nil:
				loc.Range = *l.Range
			default:
				continue
			}
			if loc.URI.Normalize() == d.key {
				here = append(here, len(out))
			}
			out = append(out, loc)
		}
		for i, s := range offsetsOf(t, len(here), func(i int) Range { return out[here[i]].Range }) {
			s.End = max(s.Start, s.End)
			out[here[i]].Span, out[here[i]].HasSpan = s, true
		}
		return out, nil
	})
}
