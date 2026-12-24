package lsp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
)

// elements returns the elements of the JSON array raw, each still
// encoded. Past limit elements it stops and returns the first limit with
// ErrTooLarge, so a hostile answer is not decoded in full first.
func elements(raw json.RawMessage, limit int) ([]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('[') {
		return nil, errors.New("not a list")
	}
	var out []json.RawMessage
	for dec.More() {
		if len(out) >= limit {
			return out, ErrTooLarge
		}
		var x json.RawMessage
		if err := dec.Decode(&x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// valuesPerItem is how many commas and arrays one item of an answer may
// take on average before tooDense refuses it; a document symbol with all
// its fields takes about 16.
const valuesPerItem = 32

// tooDense reports whether raw holds far more values than items items
// need. It is checked before an answer is decoded in one piece, as a
// tree must be, so that millions of tiny elements are never allocated.
func tooDense(raw []byte, items int) bool {
	n, str := 0, false
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case str && c == '\\':
			i++
		case c == '"':
			str = !str
		case !str && (c == ',' || c == '['):
			n++
		}
	}
	return n/valuesPerItem > items
}

// positions collects the positions of an answer and converts them all at
// once, reading each line of the text once. (Text.Offset would read a
// line from its start for every position, which costs too much for many
// positions on one long line.)
type positions struct {
	at    []Position
	off   []*int
	spans []*Span
}

// add has resolve store the byte offset of p in off.
func (ps *positions) add(p Position, off *int) {
	ps.at = append(ps.at, p)
	ps.off = append(ps.off, off)
}

// span has resolve store the byte offsets of r in s, with End not before
// Start.
func (ps *positions) span(r Range, s *Span) {
	ps.add(r.Start, &s.Start)
	ps.add(r.End, &s.End)
	ps.spans = append(ps.spans, s)
}

// resolve converts the collected positions in t, clamped to the text.
func (ps *positions) resolve(t *docsync.Text) {
	order := make([]int, len(ps.at))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		p, q := ps.at[a], ps.at[b]
		return cmp.Or(cmp.Compare(p.Line, q.Line), cmp.Compare(p.Character, q.Character))
	})
	w := t.Walk()
	for _, i := range order {
		p := ps.at[i]
		if w.Line(int64(p.Line)) {
			*ps.off[i] = w.Offset(uint64(p.Character))
		} else {
			*ps.off[i] = t.Snapshot().Len()
		}
	}
	for _, s := range ps.spans {
		s.End = max(s.Start, s.End)
	}
}
