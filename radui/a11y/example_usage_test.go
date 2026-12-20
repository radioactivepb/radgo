package a11y_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/a11y"
)

// Describe a window with one button as a Tree and list what an assistive
// technology may ask each node to do. Update hands such a tree to an
// Adapter from a11y.Open, which needs an accessibility service.
func ExampleTree() {
	tree := &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
		1: {ID: 1, Role: a11y.RoleWindow, Name: "Sketch", Children: []uint64{2}},
		2: {ID: 2, Role: a11y.RoleButton, Name: "Clear", Actions: []a11y.Action{a11y.Click, a11y.Focus}},
	}}
	for _, id := range tree.Nodes[1].Children {
		n := tree.Nodes[id]
		fmt.Println(n.Name, n.Actions)
	}
	// Output: Clear [click focus]
}
