package textenc

import (
	"errors"
	"testing"
)

// In streaming use, Err tells a fatal error from the end of the input.
func TestDecoderErr(t *testing.T) {
	d := UTF8.NewDecoder()
	d.Fatal = true
	out := d.Decode(nil, []byte("ab"), false)
	if err := d.Err(); err != nil || string(out) != "ab" {
		t.Fatalf("valid chunk: %q, %v", out, err)
	}
	out = d.Decode(out, []byte("c\xffd"), false)
	if err := d.Err(); !errors.Is(err, ErrDecode) {
		t.Fatalf("malformed chunk: Err = %v", err)
	}
	if string(out) != "abc" {
		t.Errorf("output up to the error = %q, want %q", out, "abc")
	}
	if got := d.Decode(out, []byte("efg"), true); string(got) != "abc" {
		t.Errorf("after the error Decode appended: %q", got)
	}
	if !errors.Is(d.Err(), ErrDecode) {
		t.Error("Err cleared")
	}

	// An incomplete sequence is an error only once final is set.
	d = UTF8.NewDecoder()
	d.Fatal = true
	d.Decode(nil, []byte("\xe2\x82"), false)
	if err := d.Err(); err != nil {
		t.Errorf("incomplete, not final: %v", err)
	}
	d.Decode(nil, nil, true)
	if !errors.Is(d.Err(), ErrDecode) {
		t.Error("incomplete at end: no error")
	}

	// Replacement mode never fails.
	d = UTF8.NewDecoder()
	if out := d.Decode(nil, []byte("\xff"), true); string(out) != "�" || d.Err() != nil {
		t.Errorf("replacement mode: %q, %v", out, d.Err())
	}
}
