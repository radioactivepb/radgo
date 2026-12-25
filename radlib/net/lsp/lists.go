package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
)

// elements returns the elements of the JSON array raw, at most limit of
// them: past that it stops with ErrTooLarge and returns those it has.
// Decoding the whole list first would cost many times the answer's size
// before the limit was looked at.
func elements(raw json.RawMessage, limit int) ([]json.RawMessage, error) {
	return elementsIf(raw, limit, nil)
}

// scanPerItem bounds the elements that elementsIf looks at.
const scanPerItem = 20

// elementsIf is elements for those that keep reports true for; the others
// do not count, but it looks at no more than scanPerItem elements per
// allowed one. A nil keep takes all.
func elementsIf(raw json.RawMessage, limit int, keep func(json.RawMessage) bool) ([]json.RawMessage, error) {
	if isNull(raw) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('[') {
		return nil, errors.New("not a list")
	}
	var out []json.RawMessage
	for seen := 0; dec.More(); seen++ {
		if keep == nil && len(out) >= limit || seen/scanPerItem >= limit {
			return out, ErrTooLarge // without decoding one more
		}
		var x json.RawMessage
		if err := dec.Decode(&x); err != nil {
			return nil, err
		}
		if keep != nil && !keep(x) {
			continue
		}
		if len(out) >= limit {
			return out, ErrTooLarge
		}
		out = append(out, x)
	}
	return out, nil
}
