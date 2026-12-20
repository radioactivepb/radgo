package main

import (
	"slices"
	"testing"
)

// TestB4InterfaceBecomesSealed: an exported interface that gains an
// unexported method can no longer be implemented outside its package, so
// every external implementer breaks (#307).
func TestB4InterfaceBecomesSealed(t *testing.T) {
	r := checkDirs(t, "sealed", "")
	if r.Failing != 1 {
		t.Fatalf("interface I gained unexported method m: %d breaks, want 1; changes: %v", r.Failing, summarize(r))
	}
	if !slices.ContainsFunc(summarize(r), func(s string) bool { return s == "p I sealed break" }) {
		t.Errorf("no sealed break for p.I: %v", summarize(r))
	}
}
