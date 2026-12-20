package jsonpatch

import (
	"errors"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function returns an
// error matching errors.ErrUnsupported, so that no stub can silently
// succeed. Remove a case when its function is written.
func TestStubsFailLoudly(t *testing.T) {
	doc := []byte(`{"a":1}`)
	patch := []byte(`[{"op":"add","path":"/b","value":2}]`)
	var docV any = map[string]any{"a": 1.0}
	var p Patch
	errs := map[string]func() error{
		"DecodePatch":          func() error { _, err := DecodePatch(patch, nil); return err },
		"ApplyJSON":            func() error { _, err := ApplyJSON(doc, patch, nil); return err },
		"Equal":                func() error { _, err := Equal(docV, docV, nil); return err },
		"Diff":                 func() error { _, err := Diff(docV, docV, nil); return err },
		"DiffJSON":             func() error { _, err := DiffJSON(doc, doc, nil); return err },
		"MergePatch":           func() error { _, err := MergePatch(docV, docV, nil); return err },
		"MergePatchJSON":       func() error { _, err := MergePatchJSON(doc, doc, nil); return err },
		"CreateMergePatch":     func() error { _, err := CreateMergePatch(docV, docV, nil); return err },
		"CreateMergePatchJSON": func() error { _, err := CreateMergePatchJSON(doc, doc, nil); return err },
		"Patch.Apply":          func() error { _, err := p.Apply(docV, nil); return err },
		"Patch.ApplyJSON":      func() error { _, err := p.ApplyJSON(doc, nil); return err },
		"Patch.Validate":       func() error { return p.Validate(nil) },
		"Patch.MarshalJSON":    func() error { _, err := p.MarshalJSON(); return err },
		"Patch.UnmarshalJSON":  func() error { return p.UnmarshalJSON(patch) },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}
}
