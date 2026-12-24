package lsp

import (
	"encoding/json"
	"errors"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// InlayHintKind says what an inlay hint shows. Zero means the server
// gave no kind.
//
// Experimental: new in 0.6.
type InlayHintKind int

// Inlay hint kinds.
//
// Experimental: new in 0.6.
const (
	HintType      InlayHintKind = 1 // a type, such as of a new variable
	HintParameter InlayHintKind = 2 // a parameter's name before an argument
)

// InlayHint is a short text that a server wants shown inside the code,
// such as a parameter's name before an argument. It is not part of the
// document.
//
// Experimental: new in 0.6.
type InlayHint struct {
	// Position is where the hint goes, and Offset the same as a byte
	// offset in the text of the version the hints were asked for.
	Position Position
	Offset   int
	// Label is the text to show, the Parts joined when there are any.
	Label string
	// Parts is the label in pieces that have their own tooltips, places
	// or commands; nil when the server sent one string.
	Parts []InlayHintPart
	Kind  InlayHintKind
	// TextEdits, when accepting the hint writes it into the code, do
	// that: pass them to Document.Apply with the Pending's Version.
	TextEdits []TextEdit
	Tooltip   *MarkupContent
	// PaddingLeft and PaddingRight ask for a space before and after.
	PaddingLeft, PaddingRight bool

	raw     json.RawMessage // as received, sent back to resolve it
	doc     *Document
	version int32
}

// InlayHintPart is one piece of an inlay hint's label.
//
// Experimental: new in 0.6.
type InlayHintPart struct {
	Value   string         `json:"value"`
	Tooltip *MarkupContent `json:"tooltip,omitempty"`
	// Location, if not nil, is the code the piece names, such as the
	// declaration of a type.
	Location *Location `json:"location,omitempty"`
	// Command, if not nil, is run with Client.ExecuteCommand when the
	// piece is clicked.
	Command *Command `json:"command,omitempty"`
}

// InlayHints asks for the inlay hints from byte offset start to end
// (textDocument/inlayHint), such as for the lines in view. More than
// Options.MaxItems hints fail with ErrTooLarge. Some servers give none
// until a setting turns them on.
//
// Experimental: new in 0.6.
func (d *Document) InlayHints(start, end int) *Pending[[]InlayHint] {
	if !d.c.caps.InlayHint {
		return unsupported[[]InlayHint](d, "inlay hints")
	}
	params := func(at func(int) Position) any {
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}, "range": Range{at(start), at(end)}}
	}
	return request(d, "textDocument/inlayHint", params, d.decodeInlayHints)
}

func (d *Document) decodeInlayHints(raw json.RawMessage, t *docsync.Text, v int32) ([]InlayHint, error) {
	list, err := elements(raw, d.c.opt.MaxItems)
	if err != nil {
		return nil, err
	}
	out := make([]InlayHint, 0, len(list))
	for _, x := range list {
		h, err := d.decodeInlayHint(x)
		if errors.Is(err, ErrTooLarge) {
			return nil, err
		}
		if err != nil {
			continue // one bad hint does not spoil the list
		}
		h.doc, h.version = d, v
		out = append(out, h)
	}
	var ps positions
	for i := range out {
		ps.add(out[i].Position, &out[i].Offset)
		d.partSpans(&ps, out[i].Parts)
	}
	ps.resolve(t)
	return out, nil
}

// partSpans gives the parts' locations in this document their Spans.
func (d *Document) partSpans(ps *positions, parts []InlayHintPart) {
	for i := range parts {
		if l := parts[i].Location; l != nil && l.URI.Normalize() == d.key {
			l.HasSpan = true
			ps.span(l.Range, &l.Span)
		}
	}
}

func (d *Document) decodeInlayHint(raw json.RawMessage) (InlayHint, error) {
	var w struct {
		Position     *Position       `json:"position"`
		Label        json.RawMessage `json:"label"`
		Kind         InlayHintKind   `json:"kind"`
		TextEdits    []TextEdit      `json:"textEdits"`
		Tooltip      *MarkupContent  `json:"tooltip"`
		PaddingLeft  bool            `json:"paddingLeft"`
		PaddingRight bool            `json:"paddingRight"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return InlayHint{}, err
	}
	if w.Position == nil || isNull(w.Label) {
		return InlayHint{}, errors.New("an inlay hint without a position or label")
	}
	if err := d.tooMany(len(w.TextEdits)); err != nil {
		return InlayHint{}, err
	}
	h := InlayHint{Position: *w.Position, Kind: w.Kind, TextEdits: w.TextEdits, Tooltip: w.Tooltip,
		PaddingLeft: w.PaddingLeft, PaddingRight: w.PaddingRight, raw: raw}
	if json.Unmarshal(w.Label, &h.Label) == nil {
		return h, nil
	}
	list, err := elements(w.Label, d.c.opt.MaxItems)
	if err != nil {
		return InlayHint{}, err
	}
	var b strings.Builder
	h.Parts = make([]InlayHintPart, len(list))
	for i, x := range list {
		if err := json.Unmarshal(x, &h.Parts[i]); err != nil {
			return InlayHint{}, err
		}
		b.WriteString(h.Parts[i].Value)
	}
	h.Label = b.String()
	return h, nil
}

// ResolveInlayHint asks for the rest of a hint (inlayHint/resolve), such
// as its tooltip, the places of its parts or its edits. When the server
// does not resolve hints, a copy of h comes back. A hint is resolved for
// the text it was made for: when the document changed since, or h is
// from another Document, the answer is ErrContentModified, so ask for
// the hints again. h is not used after the call returns.
//
// Experimental: new in 0.6.
func (d *Document) ResolveInlayHint(h *InlayHint) *Pending[*InlayHint] {
	orig := *h
	if !d.c.caps.InlayHintResolve || orig.raw == nil {
		v := orig.version
		if v == 0 {
			v = d.Version()
		}
		p := newPending[*InlayHint](v)
		p.finish(&orig, nil)
		return p
	}
	if orig.doc != d || orig.version != d.Version() {
		return failed[*InlayHint](d.Version(), ErrContentModified)
	}
	params := func(func(int) Position) any { return orig.raw }
	return request(d, "inlayHint/resolve", params, func(raw json.RawMessage, t *docsync.Text, v int32) (*InlayHint, error) {
		if v != orig.version {
			return nil, ErrContentModified
		}
		r, err := d.decodeInlayHint(raw)
		if err != nil {
			return nil, err
		}
		// The hint stays where it was.
		r.Position, r.Offset, r.doc, r.version = orig.Position, orig.Offset, d, v
		var ps positions
		d.partSpans(&ps, r.Parts)
		ps.resolve(t)
		return &r, nil
	})
}
