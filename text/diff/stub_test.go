package diff

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported (or this
// package's ErrUnsupported), so that no stub can silently do nothing.
// Remove a case when its function is written.
func TestStubsFailLoudly(t *testing.T) {
	a, b := []byte("a\n"), []byte("b\n")
	fp := &FilePatch{}
	panics := map[string]func(){
		"Script.Group":        func() { Script{}.Group(3) },
		"SplitLines":          func() { SplitLines("a\nb\n") },
		"SplitWords":          func() { SplitWords("a b") },
		"SplitGraphemes":      func() { SplitGraphemes("ab") },
		"FilePatch.Path":      func() { fp.Path(1) },
		"FilePatch.Reverse":   func() { fp.Reverse() },
		"FilePatch.String":    func() { _ = fp.String() },
		"Patch.String":        func() { _ = (&Patch{}).String() },
		"ApplyResult.Rejects": func() { (&ApplyResult{}).Rejects(fp) },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("did not panic")
				}
			}()
			f()
		})
	}

	errs := map[string]func() error{
		"Slices":            func() error { _, err := Slices([]int{1}, []int{2}, nil); return err },
		"Text":              func() error { _, err := Text(a, b, Lines, nil); return err },
		"Unified":           func() error { _, err := Unified("a", "b", a, b, nil); return err },
		"Parse":             func() error { _, err := Parse([]byte("--- a\n+++ b\n"), nil); return err },
		"ParseTimestamp":    func() error { _, err := ParseTimestamp(FormatTimestamp(time.Unix(0, 0))); return err },
		"Apply":             func() error { _, err := Apply(a, fp, nil); return err },
		"Patch.WriteTo":     func() error { _, err := (&Patch{}).WriteTo(new(bytes.Buffer)); return err },
		"FilePatch.WriteTo": func() error { _, err := fp.WriteTo(new(bytes.Buffer)); return err },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}

	sentinel := map[string]func() error{
		"Merge3": func() error { _, err := Merge3([]int{1}, []int{2}, []int{3}, nil); return err },
		"Merge":  func() error { _, err := Merge(a, a, b, nil); return err },
	}
	for name, f := range sentinel {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want one matching ErrUnsupported", err)
			}
		})
	}
}
