package a11y

import (
	"slices"
	"testing"
)

// TestUIATrampSlots: for every architecture, the slots that get an
// assembly trampoline are exactly those whose parameters need one
// (UIA_DESIGN.md section 10.1a). Runs on any host; the Windows side is
// uiatramp_windows_test.go.
func TestUIATrampSlots(t *testing.T) {
	for a := range nABI {
		var want []trampSlot
		for i := range nIfaces {
			for s := range comIfaces[i].methods {
				if needsTrampoline(a, comIfaces[i].methods[s].ps) {
					want = append(want, trampSlot{i, s})
				}
			}
		}
		got := slices.Clone(trampSlots[a])
		cmp := func(x, y trampSlot) int {
			if x.i != y.i {
				return int(x.i) - int(y.i)
			}
			return x.slot - y.slot
		}
		slices.SortFunc(got, cmp)
		if !slices.Equal(got, want) {
			t.Errorf("%s: trampSlots %v, needsTrampoline %v", abiNames[a], got, want)
		}
		for k, ts := range trampSlots[a] {
			if trampIndex(a, ts.i, ts.slot) != k {
				t.Errorf("%s: trampIndex of %v is not %d", abiNames[a], ts, k)
			}
		}
	}
	if trampIndex(abiAMD64, uiText, 6) != -1 {
		t.Error("amd64 RangeFromPoint must not use a trampoline: its UiaPoint comes by pointer")
	}
}
