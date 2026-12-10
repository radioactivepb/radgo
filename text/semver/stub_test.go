package semver

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can give a silent wrong answer. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	v := New(1, 2, 3)
	w := New(1, 3, 0)
	var r Range
	var c Comparator
	panics := map[string]func(){
		"Compare":                       func() { Compare(v, w) },
		"CompareBuild":                  func() { CompareBuild(v, w) },
		"Sort":                          func() { Sort([]Version{w, v}) },
		"IsValid":                       func() { IsValid("1.2.3") },
		"Version.String":                func() { _ = v.String() },
		"Version.PrereleaseIdentifiers": func() { v.PrereleaseIdentifiers() },
		"Version.BuildIdentifiers":      func() { v.BuildIdentifiers() },
		"Version.Compare":               func() { v.Compare(w) },
		"Version.Less":                  func() { v.Less(w) },
		"Version.Equal":                 func() { v.Equal(w) },
		"Version.Tag":                   func() { v.Tag() },
		"Comparator.Matches":            func() { c.Matches(v) },
		"Comparator.String":             func() { _ = c.String() },
		"Range.Contains":                func() { r.Contains(v) },
		"Range.MaxSatisfying":           func() { r.MaxSatisfying([]Version{v}) },
		"Range.MinSatisfying":           func() { r.MinSatisfying([]Version{v}) },
		"Range.Sets":                    func() { r.Sets() },
		"Range.String":                  func() { _ = r.String() },
		"Part.String":                   func() { _ = Major.String() },
		"Dialect.String":                func() { _ = Strict.String() },
		"Op.String":                     func() { _ = OpEQ.String() },
		"MustParse":                     func() { MustParse("1.2.3") },
		"MustParseRange":                func() { MustParseRange("^1.2.3") },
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

	errs := map[string]func() error{
		"Parse":                  func() error { _, err := Parse("1.2.3"); return err },
		"ParseWith":              func() error { _, err := ParseWith("1.2.3", nil); return err },
		"ParseRange":             func() error { _, err := ParseRange("^1.2.3", nil); return err },
		"Version.Inc":            func() error { _, err := v.Inc(Minor, ""); return err },
		"Version.IncMajor":       func() error { _, err := v.IncMajor(); return err },
		"Version.IncMinor":       func() error { _, err := v.IncMinor(); return err },
		"Version.IncPatch":       func() error { _, err := v.IncPatch(); return err },
		"Version.WithPrerelease": func() error { _, err := v.WithPrerelease("rc", "1"); return err },
		"Version.WithBuild":      func() error { _, err := v.WithBuild("abc"); return err },
		"Version.UnmarshalText":  func() error { var u Version; return u.UnmarshalText([]byte("1.2.3")) },
		"Version.MarshalText":    func() error { _, err := v.MarshalText(); return err },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}
}

// TestErrUnsupportedWrapsStd checks that this package's ErrUnsupported
// matches the standard library's errors.ErrUnsupported, so callers can
// test for either, and that its text starts with the package name.
func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("errors.Is(ErrUnsupported, errors.ErrUnsupported) = false")
	}
	if errors.Is(errors.ErrUnsupported, ErrUnsupported) {
		t.Fatal("errors.ErrUnsupported matches this package's ErrUnsupported")
	}
	wrapped := fmt.Errorf("context: %w", ErrUnsupported)
	if !errors.Is(wrapped, ErrUnsupported) || !errors.Is(wrapped, errors.ErrUnsupported) {
		t.Fatalf("wrapped %v does not match both sentinels", wrapped)
	}
	if got, want := ErrUnsupported.Error(), "semver: "; !strings.HasPrefix(got, want) {
		t.Fatalf("ErrUnsupported.Error() = %q, want prefix %q", got, want)
	}
}
