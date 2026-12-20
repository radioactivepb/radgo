package jsonc

import (
	"errors"
	"strings"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can give a silent wrong answer. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	src := []byte(`{"a": 1, // c
}`)
	panics := map[string]func(){
		"Valid":         func() { Valid(src) },
		"Options.Valid": func() { (&Options{}).Valid(src) },
		"Decoder.More":  func() { NewDecoder(strings.NewReader("1"), nil).More() },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != unimplemented {
					t.Fatalf("panic = %v, want %q", r, unimplemented)
				}
			}()
			f()
		})
	}

	var v any
	errs := map[string]func() error{
		"Standardize":                func() error { _, err := Standardize(src); return err },
		"StandardizeInPlace":         func() error { return StandardizeInPlace(append([]byte(nil), src...)) },
		"Unmarshal":                  func() error { return Unmarshal(src, &v) },
		"Options.Standardize":        func() error { _, err := (&Options{}).Standardize(src); return err },
		"Options.StandardizeInPlace": func() error { return (&Options{}).StandardizeInPlace(append([]byte(nil), src...)) },
		"Options.Unmarshal":          func() error { return (&Options{}).Unmarshal(src, &v) },
		"Decoder.Decode":             func() error { return NewDecoder(strings.NewReader("1"), nil).Decode(&v) },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}

	// A zero Decoder keeps its documented behavior: More reports true so
	// that Decode reports the misuse.
	var d Decoder
	if !d.More() {
		t.Error("zero Decoder: More = false, want true")
	}
	if err := d.Decode(&v); err != errNoReader {
		t.Errorf("zero Decoder: Decode = %v, want errNoReader", err)
	}
}
