package a11y

import (
	"fmt"
	"slices"
	"testing"
)

// Narrator reads a row's Name only: a row's Description is in its Name, and
// a new one is a new Name, which Narrator reads of the focused row (radgo
// #657). Other nodes keep it as their HelpText.
func TestUIADescription(t *testing.T) {
	r := newRig(t)
	root := r.root(rigHWND)
	tree := &Tree{Root: 1, Focus: 3, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Name: "Settings", States: Active, Children: []uint64{2, 4}},
		2: {ID: 2, Role: RoleList, Name: "All", Children: []uint64{3}},
		3: {ID: 3, Role: RoleListItem, Name: "Size", Description: "12", Pos: 1, SetSize: 1, States: Focusable | Focused},
		4: {ID: 4, Role: RoleButton, Name: "Colour", Description: "red", States: Focusable},
	}}
	r.ad.Update(1, tree)
	r.flush()
	row, button := r.element(root, 3), r.element(root, 4) // a client has seen them
	for id, want := range map[int32]any{uiaNamePropertyID: "Size, 12", uiaHelpTextPropertyID: nil} {
		if v, _ := prop(row, id); v != want {
			t.Errorf("row property %d = %v, want %v", id, v, want)
		}
	}
	for id, want := range map[int32]any{uiaNamePropertyID: "Colour", uiaHelpTextPropertyID: "red"} {
		if v, _ := prop(button, id); v != want {
			t.Errorf("button property %d = %v, want %v", id, v, want)
		}
	}
	r.u.props = nil
	r.ad.Update(1, change(tree, func(n Node) Node { n.Description = "12.5"; return n }, 3))
	r.flush()
	if want := []string{fmt.Sprint(uiaNamePropertyID, ` "Size, 12.5"`)}; !slices.Equal(r.u.props, want) {
		t.Errorf("property events %q, want %q", r.u.props, want)
	}
}
