package a11y

import "testing"

// TestUIATrampolines: the assembly of this architecture provides exactly
// the trampolines that trampSlots lists for it, and fillVtables puts
// them in the right slots, each with its thunk (UIA_DESIGN.md section
// 10.1a). No architecture tag: go vet and go test -c type-check it for
// windows/386, amd64 and arm64. That the register moves deliver the
// right doubles only a C caller can show: gate A0.
func TestUIATrampolines(t *testing.T) {
	slots := trampSlots[hostABI]
	if len(trampThunks) != len(slots) {
		t.Fatalf("%d thunk words in the assembly's Go side, %d trampoline slots in the table", len(trampThunks), len(slots))
	}
	vtablesOnce.Do(fillVtables)
	seen := map[uintptr]bool{}
	for k, ts := range slots {
		e := trampEntry(k)
		if e == 0 || seen[e] {
			t.Errorf("trampoline %d (%s) has entry %#x", k, comIfaces[ts.i].methods[ts.slot].name, e)
		}
		seen[e] = true
		if vtables[ts.i][ts.slot] != e {
			t.Errorf("%s.%s: vtable holds %#x, trampoline is %#x", comIfaces[ts.i].name, comIfaces[ts.i].methods[ts.slot].name, vtables[ts.i][ts.slot], e)
		}
		if trampThunks[k] == 0 || trampThunks[k] == e {
			t.Errorf("trampoline %d jumps through %#x", k, trampThunks[k])
		}
	}
	for i := range nIfaces {
		for s := range comIfaces[i].methods {
			if vtables[i][s] == 0 {
				t.Errorf("%s.%s has no vtable entry", comIfaces[i].name, comIfaces[i].methods[s].name)
			}
			if !needsTrampoline(hostABI, comIfaces[i].methods[s].ps) && seen[vtables[i][s]] {
				t.Errorf("%s.%s points at a trampoline it does not need", comIfaces[i].name, comIfaces[i].methods[s].name)
			}
		}
	}
}
