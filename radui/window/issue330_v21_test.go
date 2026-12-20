package window

import (
	"math"
	"testing"
)

// #330 on the 2.1 size calls: SetSize, SetMinSize and SetMaxSize cap at
// maxWindowSide as NewWindow does, so no backend sees a size that wraps.
func TestSetSizeCaps330(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetSize(32768, math.MaxInt32); err != nil {
		t.Fatal(err)
	}
	if gw, gh := w.Size(); gw != maxWindowSide || gh != maxWindowSide {
		t.Errorf("SetSize: size %dx%d, want %d", gw, gh, maxWindowSide)
	}
	fw := w.be.(*fakeWindow)
	if err := w.SetMinSize(math.MaxInt32, 100); err != nil {
		t.Fatal(err)
	}
	if err := w.SetMaxSize(1<<30, 0); err != nil {
		t.Fatal(err)
	}
	if want := [4]int{maxWindowSide, 100, maxWindowSide, 0}; fw.limits != want {
		t.Errorf("limits %v, want %v", fw.limits, want)
	}
	// A min limit at the cap cannot push SetSize past it.
	if err := w.SetSize(1<<20, 1<<20); err != nil {
		t.Fatal(err)
	}
	if gw, gh := w.Size(); gw != maxWindowSide || gh != maxWindowSide {
		t.Errorf("SetSize with capped min: size %dx%d", gw, gh)
	}
}
