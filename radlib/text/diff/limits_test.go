package diff

import (
	"errors"
	"math"
	"testing"
)

// A negative limit means no limit, as in most packages; zero stays the
// default (#220).
func TestNegativeLimits(t *testing.T) {
	n := DefaultMaxElements + 1
	a := make([]byte, n)
	var le *LimitError
	if _, err := Slices(a, a, nil); !errors.As(err, &le) {
		t.Fatalf("default limit: %v", err)
	}
	if _, err := Slices(a, a, &Options{MaxElements: -1}); err != nil {
		t.Errorf("MaxElements -1: %v", err)
	}
	r, err := (&Options{MaxElements: -1, MaxCost: -1, MaxWork: -1}).resolve()
	if err != nil || r.MaxElements != math.MaxInt || r.MaxCost != math.MaxInt || r.MaxWork != math.MaxInt64 {
		t.Errorf("resolve: %+v, %v", r, err)
	}
	text := make([]byte, n)
	for i := range text {
		text[i] = '\n'
	}
	f, err := Unified("a", "b", []byte("x\n"), []byte("y\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	copy(text, "x\n")
	if _, err := Apply(text, f, &ApplyOptions{MaxElements: -1, MaxWork: -1}); err != nil {
		t.Errorf("Apply with no limits: %v", err)
	}
}

// LimitError.Limit is the bare field name (#220).
func TestLimitErrorFieldName(t *testing.T) {
	f, err := Unified("a", "b", []byte("x\n"), []byte("y\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	patch := []byte("--- a\n+++ b\n@@ -1 +1 @@\n-x\n+y\n")
	_, e1 := Slices([]int{1, 2}, nil, &Options{MaxElements: 1})
	_, e2 := Text([]byte("a\nb\n"), nil, Lines, &Options{MaxElements: 1})
	_, e3 := Unified("a", "b", []byte("a\nb\n"), nil, &UnifiedOptions{Options: Options{MaxElements: 1}})
	_, e4 := Apply([]byte("x\ny\n"), f, &ApplyOptions{MaxElements: 1})
	_, e5 := Apply([]byte("q\nq\nq\nx\n"), f, &ApplyOptions{MaxWork: 1})
	_, e6 := Parse(patch, &ParseOptions{MaxSize: 1})
	for i, c := range []struct {
		err   error
		limit string
	}{{e1, "MaxElements"}, {e2, "MaxElements"}, {e3, "MaxElements"}, {e4, "MaxElements"}, {e5, "MaxWork"}, {e6, "MaxSize"}} {
		var le *LimitError
		if !errors.As(c.err, &le) || le.Limit != c.limit {
			t.Errorf("case %d: %v, want Limit %q", i+1, c.err, c.limit)
		}
	}
}
