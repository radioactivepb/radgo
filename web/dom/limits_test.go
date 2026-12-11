package dom

import "testing"

// Issue #108 (DECISIONS.md, 2026-12-09): WithDefaults replaces zero
// fields with the defaults and keeps negative fields, which mean no
// limit.
func TestLimitsWithDefaults(t *testing.T) {
	want := Limits{MaxDepth: DefaultMaxDepth, MaxAttributes: DefaultMaxAttributes, MaxNodes: DefaultMaxNodes, MaxListeners: DefaultMaxListeners}
	if got := (Limits{}).WithDefaults(); got != want {
		t.Errorf("Limits{}.WithDefaults() = %+v, want %+v", got, want)
	}
	neg := Limits{MaxDepth: -1, MaxAttributes: -1, MaxNodes: -1, MaxListeners: -1}
	if got := neg.WithDefaults(); got != neg {
		t.Errorf("%+v.WithDefaults() = %+v, want it unchanged", neg, got)
	}
	set := Limits{MaxDepth: 1, MaxAttributes: 2, MaxNodes: 3, MaxListeners: 4}
	if got := set.WithDefaults(); got != set {
		t.Errorf("%+v.WithDefaults() = %+v, want it unchanged", set, got)
	}
}
