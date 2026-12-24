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
