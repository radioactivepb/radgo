package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// checkTreeKids is a small hierarchy: 0 holds 1 and 2, 1 holds 3 and 4.
var checkTreeKids = map[int][]int{0: {1, 2}, 1: {3, 4}}

// checkTreeNew returns a checkable tree of checkTreeKids, counting the
// Children calls in *calls when calls is not nil.
func checkTreeNew(calls *int) *Tree[int] {
	tr := NewTree([]int{0}, func(n int) []int {
		if calls != nil {
			*calls++
		}
		return checkTreeKids[n]
	}, func(n int) string { return string(rune('a' + n)) })
	tr.HasChildren = func(n int) bool { return len(checkTreeKids[n]) > 0 }
	tr.Checkable = true
	return tr
}

func checkTreeState(t *testing.T, tr *Tree[int], want map[int]CheckState) {
	t.Helper()
	for n, w := range want {
		got, ok := tr.CheckState(n)
		if !ok || got != w {
			t.Errorf("CheckState(%d) = %v, %v; want %v", n, got, ok, w)
		}
	}
}

func TestTreeCheckPropagates(t *testing.T) {
	tr := checkTreeNew(nil)
	newTestRoot(t, 300, 200, tr)
	tr.SetExpanded(0, true)
	tr.SetExpanded(1, true)

	tr.SetChecked(3, true)
	checkTreeState(t, tr, map[int]CheckState{0: CheckMixed, 1: CheckMixed, 2: CheckOff, 3: CheckOn, 4: CheckOff})
	tr.SetChecked(4, true)
	checkTreeState(t, tr, map[int]CheckState{0: CheckMixed, 1: CheckOn, 2: CheckOff})
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{1}) {
		t.Fatalf("CheckedNodes = %v, want [1]", got)
	}
	tr.SetChecked(2, true)
	checkTreeState(t, tr, map[int]CheckState{0: CheckOn, 1: CheckOn, 2: CheckOn})
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{0}) {
		t.Fatalf("CheckedNodes = %v, want [0]", got)
	}
	tr.SetChecked(3, false)
	checkTreeState(t, tr, map[int]CheckState{0: CheckMixed, 1: CheckMixed, 3: CheckOff, 4: CheckOn})
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{4, 2}) {
		t.Fatalf("CheckedNodes = %v, want [4 2]", got)
	}
	// Unchecking the rest unchecks the parents as they empty.
	tr.SetChecked(4, false)
	tr.SetChecked(2, false)
	checkTreeState(t, tr, map[int]CheckState{0: CheckOff, 1: CheckOff})
	if got := tr.CheckedNodes(); got != nil {
		t.Fatalf("CheckedNodes = %v, want none", got)
	}
	if len(tr.checks.marks) != 0 {
		t.Fatalf("marks left: %v", tr.checks.marks)
	}
	// A mixed child keeps its marks when a sibling's check reaches the
	// parent: 1 is mixed (3 off, 4 on), so checking 2 does not make 0
	// agree, and 3 stays off.
	tr.SetChecked(1, true)
	tr.SetChecked(3, false)
	tr.SetChecked(2, true)
	checkTreeState(t, tr, map[int]CheckState{0: CheckMixed, 1: CheckMixed, 2: CheckOn, 3: CheckOff, 4: CheckOn})
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{4, 2}) {
		t.Fatalf("CheckedNodes = %v, want [4 2]", got)
	}
}

// Checking a collapsed node checks what is inside it without loading it.
func TestTreeCheckCollapsedIsLazy(t *testing.T) {
	calls := 0
	tr := checkTreeNew(&calls)
	newTestRoot(t, 300, 200, tr)
	calls = 0 // NewTree flattened before HasChildren was set
	if !tr.SetChecked(0, true) {
		t.Fatal("root not found")
	}
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{0}) {
		t.Fatalf("CheckedNodes = %v, want [0]", got)
	}
	if calls != 0 {
		t.Fatalf("Children called %d times for a collapsed check", calls)
	}
	if _, ok := tr.CheckState(3); ok {
		t.Fatal("CheckState of a hidden node reported ok")
	}
	tr.SetExpanded(0, true)
	tr.SetExpanded(1, true)
	checkTreeState(t, tr, map[int]CheckState{1: CheckOn, 3: CheckOn, 2: CheckOn})
	tr.SetChecked(3, false)
	tr.SetExpanded(1, false)
	tr.SetExpanded(0, false)
	checkTreeState(t, tr, map[int]CheckState{0: CheckMixed})
	if got := tr.CheckedNodes(); !slices.Equal(got, []int{4, 2}) {
		t.Fatalf("CheckedNodes = %v, want [4 2]", got)
	}
	tr.ClearChecks()
	if got := tr.CheckedNodes(); got != nil {
		t.Fatalf("CheckedNodes after ClearChecks = %v", got)
	}
}

func TestTreeCheckClickAndSpace(t *testing.T) {
	tr := checkTreeNew(nil)
	var got []int
	tr.OnCheck = func(n int, on bool) {
		if !on {
			n = -n - 1
		}
		got = append(got, n)
	}
	r, _ := newTestRoot(t, 300, 200, tr)
	tr.SetExpanded(0, true)
	tr.SetExpanded(1, true)
	r.Layout()
	h := tr.rowH()
	th := tr.Theme()
	// Row 2 is node 3, at depth 2: its box follows the indent and arrow.
	x := th.Padding*0.5 + 2*tr.indent + 18 + 5
	click(r, x, 2*h+h/2)
	if st, _ := tr.CheckState(3); st != CheckOn {
		t.Fatalf("click on the box: %v", st)
	}
	if s := tr.SelectedNodes(); !slices.Equal(s, []int{3}) {
		t.Fatalf("selected %v, want [3]", s)
	}
	// A click on the label selects without toggling.
	click(r, 250, 4*h+h/2)
	if st, _ := tr.CheckState(2); st != CheckOff {
		t.Fatalf("click on the label toggled: %v", st)
	}
	// Space on the mixed parent checks it, again unchecks it.
	tr.SelectNode(1)
	tr.cursor = 1
	tr.Focus()
	press(r, window.KeySpace, 0)
	if st, _ := tr.CheckState(1); st != CheckOn {
		t.Fatalf("Space on mixed: %v", st)
	}
	press(r, window.KeySpace, 0)
	if st, _ := tr.CheckState(4); st != CheckOff {
		t.Fatalf("second Space: child %v", st)
	}
	if want := []int{3, 1, -2}; !slices.Equal(got, want) {
		t.Fatalf("OnCheck %v, want %v", got, want)
	}
	// Not checkable: Space and the box do nothing.
	tr.Checkable = false
	press(r, window.KeySpace, 0)
	if len(got) != 3 {
		t.Fatal("Space toggled a tree that is not checkable")
	}
}

func TestTreeCheckRTLClick(t *testing.T) {
	tr := checkTreeNew(nil)
	r, _ := newTestRoot(t, 300, 200, tr)
	r.SetDirection(DirRTL)
	r.Layout()
	h := tr.rowH()
	x := tr.Theme().Padding*0.5 + 18 + 5
	click(r, tr.Bounds().W-x, h/2)
	if st, _ := tr.CheckState(0); st != CheckOn {
		t.Fatalf("RTL click on the box: %v", st)
	}
}

func TestTreeCheckAccess(t *testing.T) {
	tr := checkTreeNew(nil)
	r, _ := newTestRoot(t, 300, 200, tr)
	tr.SetExpanded(0, true)
	tr.SetChecked(2, true)
	r.Layout()
	at := r.AccessTree("t")
	for name, want := range map[string]a11y.State{"a": a11y.Mixed, "c": a11y.Checked} {
		n := find(at, a11y.RoleTreeItem, name)
		if n == nil {
			t.Fatalf("no item %q:\n%s", name, dump(at))
		}
		if n.States&a11y.Checkable == 0 || n.States&want == 0 {
			t.Errorf("item %q states %v, want Checkable and %v", name, n.States, want)
		}
	}
	if n := find(at, a11y.RoleTreeItem, "b"); n == nil || n.States&(a11y.Checked|a11y.Mixed) != 0 {
		t.Errorf("item b: %+v", n)
	}
}

// A node that is its own ancestor must not hang CheckedNodes.
func TestTreeCheckCycle(t *testing.T) {
	kids := func(n int) []int { return []int{n + 1, 0} }
	tr := NewTree([]int{0}, kids, nil)
	tr.Checkable = true
	newTestRoot(t, 300, 400, tr)
	tr.SetExpanded(0, true)
	tr.SetExpanded(1, true)
	tr.SetChecked(2, true)
	_ = tr.CheckedNodes()
}
