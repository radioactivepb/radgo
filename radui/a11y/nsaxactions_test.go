package a11y

import (
	"slices"
	"testing"
)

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

// What is said when a dialog opens (issue #110): its title, that it is a
// dialog, and its message, as AppKit's alerts are read. A form is only
// named.
func TestDialogText(t *testing.T) {
	nodes := func(d *Node, kids ...*Node) *Tree {
		tr := &Tree{Root: 1, Nodes: map[uint64]*Node{1: {ID: 1, Role: RoleWindow, Children: []uint64{2}}, 2: d}}
		d.ID = 2
		for i, k := range kids {
			k.ID = uint64(i + 3)
			tr.Nodes[k.ID] = k
			d.Children = append(d.Children, k.ID)
		}
		return tr
	}
	label := func(s string) *Node { return &Node{Role: RoleLabel, Name: s} }
	button := func(s string) *Node { return &Node{Role: RoleButton, Name: s, States: Focusable} }
	for _, c := range []struct {
		name string
		d    *Node
		kids []*Node
		want string
	}{
		{"confirm", &Node{Name: "Delete note?"}, []*Node{{Role: RoleHeading, Name: "Delete note?"}, label("This cannot be undone."), button("Cancel"), button("Delete")},
			"Delete note? dialog. This cannot be undone."},
		{"form", &Node{Name: "Sign in"}, []*Node{label("Password"), {Role: RolePassword, States: Focusable, Text: &Text{Value: "hunter2"}}, button("OK")},
			"Sign in dialog"},
		{"described", &Node{Name: "Sign in", Description: "To the test server"}, []*Node{{Role: RoleTextField, States: Focusable}}, "Sign in dialog. To the test server"},
		{"no name", &Node{}, []*Node{label("Really?"), button("Yes")}, "dialog. Really?"},
		{"nothing to say", &Node{}, []*Node{button("Yes")}, ""},
	} {
		c.d.Role = RoleDialog
		if got := dialogText(nodes(c.d, c.kids...), c.d, "dialog"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// A tree that goes round is walked once.
	d := &Node{Name: "Loop"}
	l := label("x")
	tr := nodes(d, l)
	l.Children = []uint64{2, 3}
	if got := dialogText(tr, d, "dialog"); got != "Loop dialog. x" {
		t.Errorf("loop: %q", got)
	}
}

// A list's selected children are the items that are selected, or the
// one the arrow keys are on when none is.
func TestPickedItems(t *testing.T) {
	item := func(id uint64, s State) *Node { return &Node{ID: id, Role: RoleListItem, States: s} }
	tree := func(focus uint64, sel ...uint64) *Tree {
		tr := &Tree{Root: 1, Focus: focus, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleWindow, Children: []uint64{2, 6}},
			2: {ID: 2, Role: RoleList, Children: []uint64{3, 4, 5}},
			3: item(3, 0), 4: item(4, 0), 5: item(5, 0),
			6: {ID: 6, Role: RoleGroup, Children: []uint64{7}},
			7: item(7, 0),
		}}
		for _, id := range sel {
			tr.Nodes[id].States |= Selected
		}
		return tr
	}
	parent := func(n *Node) uint64 {
		return map[uint64]uint64{3: 2, 4: 2, 5: 2, 7: 6}[n.ID]
	}
	for _, c := range []struct {
		name  string
		t     *Tree
		list  uint64
		items []uint64
	}{
		{"cursor", tree(4), 2, []uint64{4}},
		{"selected", tree(4, 4), 2, []uint64{4}},
		{"cursor off the selection", tree(5, 3, 4), 2, []uint64{3, 4}},
		{"focus elsewhere", tree(2, 3), 0, nil},
		{"no focus", tree(0, 3), 0, nil},
		{"not in a list", tree(7), 0, nil},
	} {
		if list, items := pickedItems(c.t, parent); list != c.list || !slices.Equal(items, c.items) {
			t.Errorf("%s: %d %v, want %d %v", c.name, list, items, c.list, c.items)
		}
	}
}
