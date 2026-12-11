package fuzzy

import (
	"errors"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can give a silent wrong answer. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	p := &Pattern{src: "ab"}
	m := p.NewMatcher()
	panics := map[string]func(){
		"Pattern.Empty":          func() { p.Empty() },
		"Pattern.Refines":        func() { p.Refines(&Pattern{src: "a"}) },
		"Pattern.Match":          func() { p.Match("abc") },
		"Matcher.Match":          func() { m.Match("abc") },
		"Matcher.MatchPositions": func() { m.MatchPositions("abc", nil) },
		"AppendSpans":            func() { AppendSpans(nil, "abc", []int{0, 1}) },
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

	errs := map[string]func() error{
		"Compile":        func() error { _, err := Compile("ab", nil); return err },
		"WithinDistance": func() error { _, err := WithinDistance("ab", "ba", 1, true); return err },
		"Matcher.Rank":   func() error { _, err := m.Rank([]string{"abc"}, nil); return err },
		"Matcher.RankFunc": func() error {
			_, err := m.RankFunc(1, func(int) string { return "abc" }, nil)
			return err
		},
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}
}
