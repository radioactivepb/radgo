package a11y

import "testing"

// A tree item that offers Expand or Collapse takes VoiceOver's
// disclosure command (setAccessibilityDisclosed:) on macOS; the bit is
// the same either way, so expanding does not rebuild the element. An
// expander's header, a disclosure triangle, is pressed instead (issue #9).
func TestActionMaskDisclose(t *testing.T) {
	for _, c := range []struct {
		n    *Node
		want uint8
	}{
		{&Node{Role: RoleTreeItem, Actions: []Action{Click, Expand}}, axPress | axDisclose},
		{&Node{Role: RoleTreeItem, Actions: []Action{Click, Collapse}}, axPress | axDisclose},
		{&Node{Role: RoleTreeItem, Actions: []Action{Click}}, axPress},
		{&Node{Role: RoleButton, States: Expandable, Actions: []Action{Click, Expand}}, axPress},
		{&Node{Role: RoleSlider, Actions: []Action{Increment, Decrement}}, axIncrement | axDecrement},
		{&Node{Role: RoleButton, Actions: []Action{ShowMenu}}, axShowMenu},
	} {
		if got := actionMask(c.n); got != c.want {
			t.Errorf("actionMask(%v %v) = %#b, want %#b", c.n.Role, c.n.Actions, got, c.want)
		}
	}
}

// Setting a row's disclosed attribute asks for Expand (YES) or Collapse
// (NO), but only when the row offers that action now: disclosing an
// expanded row, or a row without children, asks for nothing.
func TestDiscloseAction(t *testing.T) {
	collapsed := &Node{Role: RoleTreeItem, States: Expandable, Actions: []Action{Click, Expand}}
	expanded := &Node{Role: RoleTreeItem, States: Expandable | Expanded, Actions: []Action{Click, Collapse}}
	leaf := &Node{Role: RoleTreeItem, Actions: []Action{Click}}
	for _, c := range []struct {
		name string
		n    *Node
		arg  uintptr
		want Action
		ok   bool
	}{
		{"expand collapsed", collapsed, 1, Expand, true},
		{"collapse expanded", expanded, 1 << 8, Collapse, true}, // only the low byte is the BOOL
		{"expand expanded", expanded, 1, 0, false},
		{"collapse collapsed", collapsed, 0, 0, false},
		{"leaf", leaf, 1, 0, false},
		{"gone", nil, 1, 0, false},
	} {
		got, ok := discloseAction(c.n, c.arg)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
