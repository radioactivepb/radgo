package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// SymbolKind says what a symbol is.
//
// Experimental: new in 0.6.
type SymbolKind int

// Symbol kinds. A server may send others.
//
// Experimental: new in 0.6.
const (
	SymbolFile SymbolKind = iota + 1
	SymbolModule
	SymbolNamespace
	SymbolPackage
	SymbolClass
	SymbolMethod
	SymbolProperty
	SymbolField
	SymbolConstructor
	SymbolEnum
	SymbolInterface
	SymbolFunction
	SymbolVariable
	SymbolConstant
	SymbolString
	SymbolNumber
	SymbolBoolean
	SymbolArray
	SymbolObject
	SymbolKey
	SymbolNull
	SymbolEnumMember
	SymbolStruct
	SymbolEvent
	SymbolOperator
	SymbolTypeParameter
)

// DocumentSymbol is a name that a document declares, such as a function
// or a type, for an outline or a jump list.
//
// Experimental: new in 0.6.
type DocumentSymbol struct {
	Name string
	// Detail says more, such as a signature.
	Detail     string
	Kind       SymbolKind
	Deprecated bool
	// Container names what the symbol is in, from servers that give a
	// flat list; it is empty when they give a tree (Children).
	Container string
	// Range is the whole declaration and SelectionRange the part to put
	// the caret on, usually the name; a server with a flat list gives
	// one range, which is both. Span and SelectionSpan are the same as
	// byte offsets in the text of the Pending's Version.
	Range, SelectionRange Range
	Span, SelectionSpan   Span
	// Children are the symbols declared inside, such as a type's fields.
	Children []DocumentSymbol
}

// wireSymbol is a DocumentSymbol or a SymbolInformation.
type wireSymbol struct {
	Name           string       `json:"name"`
	Detail         string       `json:"detail"`
	Kind           SymbolKind   `json:"kind"`
	Tags           []int        `json:"tags"`
	Deprecated     bool         `json:"deprecated"`
	ContainerName  string       `json:"containerName"`
	Range          *Range       `json:"range"`
	SelectionRange *Range       `json:"selectionRange"`
	Children       []wireSymbol `json:"children"`
	Location       *Location    `json:"location"`
}

// Symbols asks for the symbols the document declares
// (textDocument/documentSymbol). More than Options.MaxItems, children
// included, fail with ErrTooLarge. A server that gives a tree does not
// promise an order.
//
// Experimental: new in 0.6.
func (d *Document) Symbols() *Pending[[]DocumentSymbol] {
	if !d.c.caps.DocumentSymbol {
		return unsupported[[]DocumentSymbol](d, "document symbols")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/documentSymbol", params, d.decodeSymbols)
}

func (d *Document) decodeSymbols(raw json.RawMessage, t *docsync.Text, _ int32) ([]DocumentSymbol, error) {
	// A tree is decoded in one piece: decoding it level by level
	// would read a deep tree again for every level.
	if tooDense(raw, d.c.opt.MaxItems) {
		return nil, ErrTooLarge
	}
	var list []wireSymbol
	if err := json.Unmarshal(raw, &list); err != nil && !wrongType(err) {
		return nil, err
	}
	n := 0
	out, err := d.symbols(list, &n)
	if err != nil {
		return nil, err
	}
	var ps positions
	symbolSpans(&ps, out)
	ps.resolve(t)
	return out, nil
}

// wrongType reports whether err is only that some value had another type
// than expected: encoding/json then decodes the rest all the same.
func wrongType(err error) bool {
	var t *json.UnmarshalTypeError
	return errors.As(err, &t)
}

// symbols converts a level of the server's symbols, counting them in n.
func (d *Document) symbols(list []wireSymbol, n *int) ([]DocumentSymbol, error) {
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]DocumentSymbol, 0, len(list))
	for i := range list {
		w := &list[i]
		if *n++; *n > d.c.opt.MaxItems {
			return nil, ErrTooLarge
		}
		s := DocumentSymbol{Name: w.Name, Detail: w.Detail, Kind: w.Kind, Container: w.ContainerName,
			Deprecated: w.Deprecated || slices.Contains(w.Tags, 1)}
		switch {
		case w.Range != nil:
			s.Range, s.SelectionRange = *w.Range, *w.Range
			if w.SelectionRange != nil {
				s.SelectionRange = *w.SelectionRange
			}
		case w.Location != nil && w.Location.URI.Normalize() == d.key:
			s.Range, s.SelectionRange = w.Location.Range, w.Location.Range
		default:
			continue // nowhere in this document
		}
		var err error
		if s.Children, err = d.symbols(w.Children, n); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func symbolSpans(ps *positions, list []DocumentSymbol) {
	for i := range list {
		s := &list[i]
		ps.span(s.Range, &s.Span)
		ps.span(s.SelectionRange, &s.SelectionSpan)
		symbolSpans(ps, s.Children)
	}
}

// WorkspaceSymbol is a symbol found anywhere in the workspace.
//
// Experimental: new in 0.6.
type WorkspaceSymbol struct {
	Name       string
	Kind       SymbolKind
	Deprecated bool
	// Container names what the symbol is in, such as its type or
	// package; it may be empty.
	Container string
	// Location is where it is declared. Its Span is not set. HasRange is
	// false when the server has named only the file so far:
	// ResolveWorkspaceSymbol then asks for the Range.
	Location Location
	HasRange bool
	// Data is the server's own.
	Data json.RawMessage

	raw json.RawMessage // as received, sent back to resolve it
}

// WorkspaceSymbols asks for the symbols in the workspace that match
// query (workspace/symbol). How a query matches is up to the server; many
// match the letters in order, and many give nothing for an empty query.
// The request goes out after the document changes made before it, and ctx
// ending cancels it, as with Call. More than Options.MaxItems symbols
// fail with ErrTooLarge.
//
// Experimental: new in 0.6.
func (c *Client) WorkspaceSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error) {
	if !c.caps.WorkspaceSymbol {
		return nil, &unsupportedError{"workspace symbols"}
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "workspace/symbol", map[string]any{"query": query}, &raw); err != nil {
		return nil, err
	}
	if isNull(raw) {
		return nil, nil
	}
	out, err := decodeWorkspaceSymbols(raw, c.opt.MaxItems)
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return nil, fmt.Errorf("lsp: workspace/symbol: decoding the answer: %w", err)
	}
	return out, err
}

func decodeWorkspaceSymbols(raw json.RawMessage, limit int) ([]WorkspaceSymbol, error) {
	list, err := elements(raw, limit)
	if err != nil {
		return nil, err
	}
	out := make([]WorkspaceSymbol, 0, len(list))
	for _, x := range list {
		s, err := decodeWorkspaceSymbol(x)
		if err != nil {
			continue // one bad symbol does not spoil the list
		}
		out = append(out, s)
	}
	return out, nil
}

func decodeWorkspaceSymbol(raw json.RawMessage) (WorkspaceSymbol, error) {
	var w struct {
		Name          string     `json:"name"`
		Kind          SymbolKind `json:"kind"`
		Tags          []int      `json:"tags"`
		Deprecated    bool       `json:"deprecated"`
		ContainerName string     `json:"containerName"`
		Location      struct {
			URI   URI    `json:"uri"`
			Range *Range `json:"range"`
		} `json:"location"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return WorkspaceSymbol{}, err
	}
	if w.Location.URI == "" {
		return WorkspaceSymbol{}, errors.New("a symbol without a location")
	}
	s := WorkspaceSymbol{Name: w.Name, Kind: w.Kind, Container: w.ContainerName, Data: w.Data, raw: raw,
		Deprecated: w.Deprecated || slices.Contains(w.Tags, 1), Location: Location{URI: w.Location.URI}}
	if w.Location.Range != nil {
		s.Location.Range, s.HasRange = *w.Location.Range, true
	}
	return s, nil
}

// ResolveWorkspaceSymbol asks for the Range of a symbol that has none
// (workspaceSymbol/resolve). A symbol that has one, or a server that
// does not resolve symbols, gives s back.
//
// Experimental: new in 0.6.
func (c *Client) ResolveWorkspaceSymbol(ctx context.Context, s WorkspaceSymbol) (WorkspaceSymbol, error) {
	if !c.caps.WorkspaceSymbolResolve || s.HasRange || s.raw == nil {
		return s, nil
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "workspaceSymbol/resolve", s.raw, &raw); err != nil {
		return s, err
	}
	r, err := decodeWorkspaceSymbol(raw)
	if err != nil {
		return s, fmt.Errorf("lsp: workspaceSymbol/resolve: decoding the answer: %w", err)
	}
	return r, nil
}
