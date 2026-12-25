package lsp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// InlayHintKind says what an inlay hint shows.
//
// Experimental: new in 0.6.
type InlayHintKind int

// Inlay hint kinds. Zero means the server gave none.
//
// Experimental: new in 0.6.
const (
	InlayType      InlayHintKind = 1 // a type that was not written
	InlayParameter InlayHintKind = 2 // the name of an argument's parameter
)

// InlayHint is text a server suggests showing inside a line of code, such
// as a parameter's name or an inferred type. It is not part of the
// document.
//
// Experimental: new in 0.6.
type InlayHint struct {
	// Position is where the hint goes, and Offset is it as a byte offset
	// in the text of the Pending's Version.
	Position Position
	Offset   int
	// Label is the hint in parts; a hint with plain text has one. Text
	// joins them.
	Label []InlayHintPart
	Kind  InlayHintKind
	// Tooltip, if not nil, says more, for when the pointer is on the hint.
	Tooltip *MarkupContent
	// TextEdits, if any, write the hint into the document (pass them to
	// Document.Apply with the Pending's Version).
	TextEdits []TextEdit
	// PaddingLeft and PaddingRight ask for space before and after.
	PaddingLeft, PaddingRight bool
	Data                      json.RawMessage

	raw     json.RawMessage // as received, sent back to resolve it
	version int32           // of the request
}

// InlayHintPart is one piece of an inlay hint's text.
//
// Experimental: new in 0.6.
type InlayHintPart struct {
	Value   string         `json:"value"`
	Tooltip *MarkupContent `json:"tooltip,omitempty"`
	// Location, if not nil, is what the part names, such as a type's
	// definition.
	Location *Location `json:"location,omitempty"`
	Command  *Command  `json:"command,omitempty"`
}

// Text returns the hint's whole text.
//
// Experimental: new in 0.6.
func (h *InlayHint) Text() string {
	var b strings.Builder
	for _, p := range h.Label {
		b.WriteString(p.Value)
	}
	return b.String()
}

// UnmarshalJSON decodes a hint and keeps its JSON for resolving it.
//
// Experimental: new in 0.6.
func (h *InlayHint) UnmarshalJSON(b []byte) error {
	var w struct {
		Position     *Position       `json:"position"`
		Label        json.RawMessage `json:"label"`
		Kind         InlayHintKind   `json:"kind"`
		Tooltip      *MarkupContent  `json:"tooltip"`
		TextEdits    []TextEdit      `json:"textEdits"`
		PaddingLeft  bool            `json:"paddingLeft"`
		PaddingRight bool            `json:"paddingRight"`
		Data         json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	if w.Position == nil || isNull(w.Label) {
		return errIncomplete
	}
	*h = InlayHint{Position: *w.Position, Kind: w.Kind, Tooltip: w.Tooltip, TextEdits: w.TextEdits,
		PaddingLeft: w.PaddingLeft, PaddingRight: w.PaddingRight, Data: w.Data}
	var s string
	if json.Unmarshal(w.Label, &s) == nil {
		h.Label = []InlayHintPart{{Value: s}}
	} else if err := json.Unmarshal(w.Label, &h.Label); err != nil {
		return err
	}
	h.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON sends the hint as it was received, for resolve. Changes made
// to its fields are not in it.
//
// Experimental: new in 0.6.
func (h InlayHint) MarshalJSON() ([]byte, error) {
	if h.raw != nil {
		return h.raw, nil
	}
	return json.Marshal(map[string]any{"position": h.Position, "label": h.Label, "kind": h.Kind, "data": h.Data})
}

// partsPerItem bounds the label parts and text edits of a whole list of
// inlay hints: this many per allowed item. Some servers repeat one edit
// list on several hints.
const partsPerItem = 8

// spanJobs returns the conversions a hint needs, but for its own place.
func (h *InlayHint) spanJobs(d *Document, jobs []spanJob) []spanJob {
	for i := range h.Label {
		if l := h.Label[i].Location; l != nil && l.URI.Normalize() == d.key {
			l.HasSpan = true
			jobs = append(jobs, spanJob{l.Range, &l.Span})
		}
	}
	return jobs
}

// InlayHints asks for the inlay hints from byte offset start to end
// (textDocument/inlayHint), such as the lines in view, in the order the
// server gave them. Many servers give none until a setting asks for them
// (Options.Settings).
//
// Some servers, gopls among them, answer with hints outside the range too.
// Those are left out when there are more than Options.MaxItems in all.
//
// Experimental: new in 0.6.
func (d *Document) InlayHints(start, end int) *Pending[[]InlayHint] {
	if !d.c.caps.InlayHints {
		return unsupported[[]InlayHint](d, "inlay hints")
	}
	var asked Range // set before the request is sent, read once it is answered
	params := func(at func(int) Position) any {
		asked = Range{at(start), at(end)}
		return map[string]any{"textDocument": map[string]any{"uri": d.uri}, "range": asked}
	}
	return request(d, "textDocument/inlayHint", params, func(raw json.RawMessage, t *docsync.Text, v int32) ([]InlayHint, error) {
		list, err := elements(raw, d.c.opt.MaxItems)
		if errors.Is(err, ErrTooLarge) {
			list, err = elementsIf(raw, d.c.opt.MaxItems, func(x json.RawMessage) bool {
				var h struct {
					Position *Position `json:"position"`
				}
				return json.Unmarshal(x, &h) == nil && h.Position != nil &&
					!h.Position.before(asked.Start) && !asked.End.before(*h.Position)
			})
		}
		if err != nil {
			return nil, err
		}
		out := make([]InlayHint, 0, len(list))
		parts := 0
		for _, x := range list {
			var h InlayHint
			if json.Unmarshal(x, &h) != nil {
				continue // one bad hint does not spoil the list
			}
			h.version = v
			if parts += len(h.Label) + len(h.TextEdits); parts/partsPerItem > d.c.opt.MaxItems {
				return nil, ErrTooLarge
			}
			out = append(out, h)
		}
		at := make([]Span, len(out))
		var jobs []spanJob
		for i := range out {
			jobs = append(jobs, spanJob{Range{out[i].Position, out[i].Position}, &at[i]})
			jobs = out[i].spanJobs(d, jobs)
		}
		fillSpans(t, jobs)
		for i := range out {
			out[i].Offset = at[i].Start
		}
		return out, nil
	})
}

// before reports whether p comes before q.
func (p Position) before(q Position) bool {
	return p.Line < q.Line || p.Line == q.Line && p.Character < q.Character
}

// ResolveInlayHint asks for the rest of a hint (inlayHint/resolve), such
// as its tooltip or text edits. The answer keeps the original's Position
// and Offset, which refer to the text of the InlayHints request; its
// TextEdits refer to the text of the Pending's Version. Those that h had
// already are moved to that text, and left out when a change since has
// touched their place. When the server does not resolve hints, a copy of h comes back, and the Pending's
// Version is that of the InlayHints request. h is not used after the
// call returns.
//
// Experimental: new in 0.6.
func (d *Document) ResolveInlayHint(h *InlayHint) *Pending[*InlayHint] {
	orig := *h
	if !d.c.caps.InlayHintResolve {
		return ready(d, orig.version, &orig)
	}
	body, err := json.Marshal(orig)
	if err != nil {
		return failed[*InlayHint](d.Version(), err)
	}
	params := func(func(int) Position) any { return json.RawMessage(body) }
	return requestWith(d, "inlayHint/resolve", params, true, func(raw json.RawMessage, t *docsync.Text, v int32) (*InlayHint, error) {
		var r InlayHint
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if (len(r.Label)+len(r.TextEdits))/partsPerItem > d.c.opt.MaxItems {
			return nil, ErrTooLarge
		}
		if len(orig.TextEdits) > 0 && (len(r.TextEdits) == 0 || slices.Equal(r.TextEdits, orig.TextEdits)) {
			r.TextEdits = d.moveEdits(orig.TextEdits, orig.version, v, t)
		}
		r.Position, r.Offset, r.version = orig.Position, orig.Offset, orig.version
		fillSpans(t, r.spanJobs(d, nil))
		return &r, nil
	})
}

// moveEdits returns edits, which refer to the text of version from, for
// the text t of version to; nil when that text is not kept or a change in
// between touched the place of one. A hint made by the caller has no
// version (0): its edits stay as they are.
func (d *Document) moveEdits(edits []TextEdit, from, to int32, t *docsync.Text) []TextEdit {
	if from == 0 || from == to {
		return edits
	}
	old, ok := d.textAt(from)
	if !ok {
		return nil
	}
	at := make([]Span, len(edits))
	jobs := make([]spanJob, len(edits))
	for i := range edits {
		jobs[i] = spanJob{edits[i].Range, &at[i]}
	}
	fillSpans(old, jobs)
	for i := range at {
		start, end, ok := d.sync.MapRangeTo(from, to, at[i].Start, at[i].End)
		if !ok {
			return nil
		}
		at[i] = Span{start, end}
	}
	out := make([]TextEdit, len(edits))
	for i, r := range rangesOf(t, at) {
		out[i] = TextEdit{Range: r, NewText: edits[i].NewText}
	}
	return out
}
