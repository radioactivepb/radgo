package a11y_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/a11y"
)

// Check a tree for controls a screen reader cannot name, as a test of an
// interface would: here an icon button that has no label.
func ExampleCheck() {
	tree := &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
		1: {ID: 1, Role: a11y.RoleWindow, Name: "Editor", Children: []uint64{2, 3}},
		2: {ID: 2, Role: a11y.RoleButton, Name: "Save"},
		3: {ID: 3, Role: a11y.RoleButton}, // a trash-can icon, no Label
	}}
	for _, p := range a11y.Check(tree) {
		fmt.Println(p)
	}
	// Output: node 0x3: button has no name
}
