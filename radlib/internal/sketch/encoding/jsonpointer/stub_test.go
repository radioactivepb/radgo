package jsonpointer

import (
	"errors"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can give a silent wrong answer. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	p := New("a", "0")
	panics := map[string]func(){
		"Escape":              func() { Escape("a/b") },
		"Pointer.String":      func() { _ = p.String() },
		"Pointer.Fragment":    func() { p.Fragment() },
		"Pointer.Parent":      func() { p.Parent() },
		"Pointer.Last":        func() { p.Last() },
		"Pointer.Append":      func() { p.Append("b") },
		"Pointer.AppendIndex": func() { p.AppendIndex(1) },
		"Pointer.Equal":       func() { p.Equal(New("a")) },
		"Pointer.HasPrefix":   func() { p.HasPrefix(New("a")) },
		"MustParse":           func() { MustParse("/a/0") },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != unimplemented {
					// Must* functions panic with an error instead.
					if err, ok := r.(error); !ok || !errors.Is(err, errors.ErrUnsupported) {
						t.Fatalf("panic = %v, want %q or an error matching errors.ErrUnsupported", r, unimplemented)
					}
				}
			}()
			f()
		})
	}

	doc := map[string]any{"a": []any{1.0}}
	errs := map[string]func() error{
		"Parse":                 func() error { _, err := Parse("/a/0"); return err },
		"ParseFragment":         func() error { _, err := ParseFragment("#/a/0"); return err },
		"Unescape":              func() error { _, err := Unescape("a~1b"); return err },
		"ParseIndex":            func() error { _, err := ParseIndex("0"); return err },
		"Get":                   func() error { _, err := Get(doc, "/a/0"); return err },
		"Pointer.Get":           func() error { _, err := p.Get(doc); return err },
		"Pointer.GetJSON":       func() error { _, err := p.GetJSON([]byte(`{"a":[1]}`), nil); return err },
		"Pointer.MarshalText":   func() error { _, err := p.MarshalText(); return err },
		"Pointer.UnmarshalText": func() error { var q Pointer; return q.UnmarshalText([]byte("/a")) },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}

	// EvalError.Error must not panic: it is called by anything that
	// prints the error.
	if got := (&EvalError{Err: ErrNotFound}).Error(); got != evalErrorText {
		t.Errorf("EvalError.Error() = %q, want %q", got, evalErrorText)
	}
}
