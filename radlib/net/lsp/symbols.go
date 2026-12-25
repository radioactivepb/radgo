package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// SymbolKind says what a symbol is. Zero means the server gave none, or
// one that could not be read.
//
// Experimental: new in 0.6.
type SymbolKind int

// Symbol kinds.
//
// Experimental: new in 0.6.
const (
	SymbolFile          SymbolKind = 1
	SymbolModule        SymbolKind = 2
	SymbolNamespace     SymbolKind = 3
	SymbolPackage       SymbolKind = 4
	SymbolClass         SymbolKind = 5
	SymbolMethod        SymbolKind = 6
	SymbolProperty      SymbolKind = 7
	SymbolField         SymbolKind = 8
	SymbolConstructor   SymbolKind = 9
	SymbolEnum          SymbolKind = 10
	SymbolInterface     SymbolKind = 11
	SymbolFunction      SymbolKind = 12
	SymbolVariable      SymbolKind = 13
	SymbolConstant      SymbolKind = 14
	SymbolString        SymbolKind = 15
	SymbolNumber        SymbolKind = 16
	SymbolBoolean       SymbolKind = 17
	SymbolArray         SymbolKind = 18
	SymbolObject        SymbolKind = 19
	SymbolKey           SymbolKind = 20
	SymbolNull          SymbolKind = 21
	SymbolEnumMember    SymbolKind = 22
	SymbolStruct        SymbolKind = 23
	SymbolEvent         SymbolKind = 24
	SymbolOperator      SymbolKind = 25
	SymbolTypeParameter SymbolKind = 26
)

// maxSymbolDepth is how deep a tree of document symbols may be.
const maxSymbolDepth = 64

// errIncomplete says a part of an answer lacks what it must have.
var errIncomplete = errors.New("lsp: a required field is missing")

// DocumentSymbol is a symbol of a document, for an outline: a type, a
// function, a field.
//
// Experimental: new in 0.6.
type DocumentSymbol struct {
	Name string
	// Detail says more, such as a signature. It may be empty.
	Detail     string
	Kind       SymbolKind
	Deprecated bool
	// Range is the whole symbol with its body, SelectionRange the part to
	// select when the symbol is picked, usually its name. Span and
	// SelectionSpan are the same in byte offsets of the Pending's Version.
	Range, SelectionRange Range
	Span, SelectionSpan   Span
	// Children are the symbols inside this one.
	Children []DocumentSymbol
	// ContainerName is set by servers that answer with a flat list
	// instead of a tree: the name of what holds the symbol. Such symbols
	// have no Children, and SelectionRange is Range.
	ContainerName string
}

// Bounds of the objects and commas of an answer with symbols, before it is
// decoded: a symbol has at most seven objects and some twenty commas, and
// its data may hold more. The commas bound the elements of lists that hold
// no objects, such as [0,0,0]: each would take the memory of a symbol.
const (
	bracesPerSymbol = 16
	commasPerSymbol = 48
)

// manySymbols reports whether raw, which is valid JSON, holds too much to
// decode. What is inside strings does not count.
func manySymbols(raw []byte, most int) bool {
	braces, commas, quoted := 0, 0, false
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{':
			braces++
		case c == ',':
			commas++
		}
	}
	return braces/bracesPerSymbol > most || commas/commasPerSymbol > most
}

// decodeSymbols decodes a list of symbols; a field of the wrong type is
// left empty and does not spoil the list.
func decodeSymbols(raw []byte) ([]symbolWire, error) {
	var list []symbolWire
	var te *json.UnmarshalTypeError
	if err := json.Unmarshal(raw, &list); err != nil && (!errors.As(err, &te) || list == nil) {
		return nil, err
	}
	return list, nil
}

// wireRange is a range that remembers that it did not decode:
// encoding/json would leave it at the start of the document.
type wireRange struct {
	Range
	bad bool
}

func (r *wireRange) UnmarshalJSON(b []byte) error {
	r.bad = json.Unmarshal(b, &r.Range) != nil
	return nil
}

func (r *wireRange) ok() bool { return r != nil && !r.bad }

// symbolWire is both a DocumentSymbol and a SymbolInformation (or
// WorkspaceSymbol) as servers send them.
type symbolWire struct {
	Name           string       `json:"name"`
	Detail         string       `json:"detail"`
	Kind           SymbolKind   `json:"kind"`
	Deprecated     bool         `json:"deprecated"`
	Tags           []int        `json:"tags"`
	Range          *wireRange   `json:"range"`
	SelectionRange *wireRange   `json:"selectionRange"`
	Children       []symbolWire `json:"children"`
	ContainerName  string       `json:"containerName"`
	Location       *struct {
		URI   URI        `json:"uri"`
		Range *wireRange `json:"range"`
	} `json:"location"`
	Data json.RawMessage `json:"data"`
}

func (w *symbolWire) deprecated() bool { return w.Deprecated || slices.Contains(w.Tags, 1) }

// symbols converts a list of symbols and their children; left counts down
// the symbols still allowed.
func symbols(list []symbolWire, depth int, left *int) ([]DocumentSymbol, error) {
	if len(list) == 0 {
		return nil, nil
	}
	if depth > maxSymbolDepth || len(list) > *left {
		return nil, ErrTooLarge
	}
	*left -= len(list)
	out := make([]DocumentSymbol, 0, len(list))
	for i := range list {
		w := &list[i]
		s := DocumentSymbol{Name: w.Name, Detail: w.Detail, Kind: w.Kind, Deprecated: w.deprecated(), ContainerName: w.ContainerName}
		switch {
		case w.Range.ok():
			s.Range, s.SelectionRange = w.Range.Range, w.Range.Range
			if w.SelectionRange.ok() {
				s.SelectionRange = w.SelectionRange.Range
			}
		case w.Location != nil && w.Location.Range.ok():
			s.Range, s.SelectionRange = w.Location.Range.Range, w.Location.Range.Range
		default:
			continue // it has no place
		}
		var err error
		if s.Children, err = symbols(w.Children, depth+1, left); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func symbolJobs(list []DocumentSymbol, jobs []spanJob) []spanJob {
	for i := range list {
		s := &list[i]
		jobs = append(jobs, spanJob{s.Range, &s.Span}, spanJob{s.SelectionRange, &s.SelectionSpan})
		jobs = symbolJobs(s.Children, jobs)
	}
	return jobs
}

// Symbols asks for the symbols of the document
// (textDocument/documentSymbol), in the order the server gave them. Most
// servers give a tree; some give a flat list (see
// DocumentSymbol.ContainerName). More than Options.MaxItems symbols in
// all, or a tree deeper than 64, fail with ErrTooLarge.
//
// Experimental: new in 0.6.
func (d *Document) Symbols() *Pending[[]DocumentSymbol] {
	if !d.c.caps.DocumentSymbols {
		return unsupported[[]DocumentSymbol](d, "document symbols")
	}
	params := func(func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	}
	return request(d, "textDocument/documentSymbol", params, func(raw json.RawMessage, t *docsync.Text, _ int32) ([]DocumentSymbol, error) {
		if manySymbols(raw, d.c.opt.MaxItems) {
			return nil, ErrTooLarge
		}
		list, err := decodeSymbols(raw)
		if err != nil {
			return nil, err
		}
		left := d.c.opt.MaxItems
		out, err := symbols(list, 1, &left)
		if err != nil {
			return nil, err
		}
		fillSpans(t, symbolJobs(out, nil))
		return out, nil
	})
}

// WorkspaceSymbol is a symbol found anywhere in the workspace.
//
// Experimental: new in 0.6.
type WorkspaceSymbol struct {
	Name       string
	Kind       SymbolKind
	Deprecated bool
	// ContainerName is what holds the symbol, such as its package or
	// class, for showing beside the name. It may be empty.
	ContainerName string
	// Location is where the symbol is. Its HasSpan is false also for an
	// open document: its Range refers to the text the server has. The
	// Range is zero when the server named the file only.
	Location Location
	Data     json.RawMessage
}

// WorkspaceSymbols asks for the symbols in the workspace that match query
// (workspace/symbol); how they match, and what an empty query gives, is
// the server's choice. It waits for the answer, after the messages sent
// before it. More than Options.MaxItems fail with ErrTooLarge.
//
// Experimental: new in 0.6.
func (c *Client) WorkspaceSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error) {
	if !c.caps.WorkspaceSymbols {
		return nil, &unsupportedError{"workspace symbols"}
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "workspace/symbol", map[string]any{"query": query}, &raw); err != nil {
		return nil, err
	}
	if isNull(raw) {
		return nil, nil
	}
	if manySymbols(raw, c.opt.MaxItems) {
		return nil, ErrTooLarge
	}
	list, err := decodeSymbols(raw)
	if err != nil {
		return nil, fmt.Errorf("lsp: workspace/symbol: decoding the answer: %w", err)
	}
	if len(list) > c.opt.MaxItems {
		return nil, ErrTooLarge
	}
	out := make([]WorkspaceSymbol, 0, len(list))
	for _, w := range list {
		if w.Location == nil || w.Location.URI == "" {
			continue
		}
		s := WorkspaceSymbol{Name: w.Name, Kind: w.Kind, Deprecated: w.deprecated(), ContainerName: w.ContainerName,
			Location: Location{URI: w.Location.URI}, Data: w.Data}
		if w.Location.Range.ok() {
			s.Location.Range = w.Location.Range.Range
		}
		out = append(out, s)
	}
	return out, nil
}
