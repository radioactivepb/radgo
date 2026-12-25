package dock

import (
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
)

// A Dock replaced in its window gives back what it has on loan: nothing
// stays in a Dock nobody sees.
func TestLinkedReplacedReturnsLoans(t *testing.T) {
	one, two := twoWindows(t)
	if !one.d.Move("x", "a", Tab) {
		t.Fatal("move")
	}
	ps, _ := linkedPanels("c")
	one.r.SetContent(New(ps, Layout{Root: lay(t, "[c]")}, &Options{Group: one.d.group}))
	one.frame(t)
	two.frame(t)
	if !two.d.Shown("x") || two.field["x"].Root() != two.r {
		t.Errorf("x is not back in window Two: shown %v, content root %p, want %p", two.d.Shown("x"), two.field["x"].Root(), two.r)
	}
	if one.d.Shown("x") && two.d.Panel("x") == nil {
		t.Error("the replaced Dock still holds x")
	}
}

// Another window naming the ID of a replaced Dock's panel gets its own.
func TestLinkedReplacedNotAHome(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	ps, _ := linkedPanels("a", "b")
	old := New(ps, Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	one := (&linkedWin{d: old}).show(t, "One")
	ps2, _ := linkedPanels("a", "b")
	d2 := New(ps2, Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	one.r.SetContent(d2)
	one.frame(t)
	two := newLinked(t, g, "H(C [x])", "x").show(t, "Two")
	if err := two.d.SetLayout(Layout{Root: lay(t, "H(C [x a])")}); err != nil {
		t.Fatal(err)
	}
	one.frame(t)
	two.frame(t)
	if two.d.Panel("a") != ps2[0] {
		t.Errorf("window Two took the Panel of the replaced Dock: %p, want %p", two.d.Panel("a"), ps2[0])
	}
}

// A replaced Dock's layout still waiting for a panel does not take a
// later window's own.
func TestLinkedReplacedWaitsNoMore(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	one := newLinked(t, g, "[a]", "a").show(t, "One")
	if err := one.d.SetLayout(Layout{Root: lay(t, "H([a z] C)")}); err != nil {
		t.Fatal(err)
	}
	ps, _ := linkedPanels("b")
	one.r.SetContent(New(ps, Layout{Root: lay(t, "[b]")}, &Options{Group: g}))
	one.frame(t)
	two := newLinked(t, g, "H(C [z])", "z").show(t, "Two")
	one.frame(t)
	two.frame(t)
	if !two.d.Shown("z") || two.field["z"].Root() != two.r {
		t.Errorf("window Two's panel z is shown in no window (content root %p)", two.field["z"].Root())
	}
}

// A Dock taken out and shown again links again.
func TestLinkedReplacedRejoins(t *testing.T) {
	one, two := twoWindows(t)
	one.r.SetContent(widget.NewLabel("elsewhere"))
	one.frame(t)
	if two.d.Move("x", "a", Tab) || len(two.d.group.docks) != 1 {
		t.Fatalf("the Dock that was taken out is still linked (%d docks)", len(two.d.group.docks))
	}
	one.r.SetContent(one.d)
	one.frame(t)
	if len(two.d.group.docks) != 2 || !two.d.Move("a", "x", Tab) || two.d.Panel("a") == nil {
		t.Errorf("the Dock shown again is not linked (%d docks)", len(two.d.group.docks))
	}
}

// A hidden page of Tabs is still in its window: it keeps its loans.
func TestLinkedHiddenPageKeepsLoans(t *testing.T) {
	one, two := twoWindows(t)
	tabs := widget.NewTabs().AddTab("Dock", one.d).AddTab("Other", widget.NewLabel("other"))
	one.r.SetContent(tabs)
	one.frame(t)
	if !one.d.Move("x", "a", Tab) {
		t.Fatal("move")
	}
	tabs.Select(1)
	one.frame(t)
	two.frame(t)
	if len(one.d.group.docks) != 2 || !one.d.Shown("x") || one.d.Panel("x") == nil {
		t.Errorf("a hidden page gave x back (%d docks, one holds %v)", len(one.d.group.docks), one.d.Panel("x") != nil)
	}
}
