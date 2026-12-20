package a11y

import (
	"fmt"
	"strings"
)

// Problem is something Check found wrong with a node of a Tree.
type Problem struct {
	Node uint64 // the node's ID
	Role Role   // its role
	Text string // what is wrong, such as "button has no name"
}

// String returns the problem as "node <ID>: <Text>".
func (p Problem) String() string { return fmt.Sprintf("node %#x: %s", p.Node, p.Text) }

// checkNames are the roles Check expects a name on, with the word its
// problems use for each: the controls a user operates, whose purpose a
// screen reader can only give by their name.
var checkNames = map[Role]string{
	RoleButton:        "button",
	RoleToggleButton:  "toggle button",
	RoleCheckBox:      "check box",
	RoleRadioButton:   "radio button",
	RoleTextField:     "text field",
	RoleTextArea:      "text area",
	RolePassword:      "password field",
	RoleSlider:        "slider",
	RoleComboBox:      "combo box",
	RoleSpinButton:    "spin button",
	RoleLink:          "link",
	RoleTab:           "tab",
	RoleMenuItem:      "menu item",
	RoleCheckMenuItem: "check menu item",
	RoleListItem:      "list item",
	RoleTreeItem:      "tree item",
}

// Check walks t from its root and reports the controls without a name:
// buttons, toggle buttons, check boxes, radio buttons, text fields and
// areas, password fields, sliders, combo boxes, spin buttons, links,
// tabs, menu items, and list and tree items. A name that is only space
// counts as none; a list or tree item whose children carry a name (a
// row made of widgets) is named by them. Nodes not reachable from the
// root are not looked at.
//
// Use it in tests, on the tree of an interface the test has built
// (widget.Root.AccessTree, say): an unlabeled control, such as an icon
// button without a Label, is one a screen reader user cannot identify.
// The problems come in depth-first order from the root, so they are the
// same for the same tree. A nil tree has none. Later versions may
// report other kinds of problem; tests that compare the whole list
// should expect that.
func Check(t *Tree) []Problem {
	if t == nil {
		return nil
	}
	var out []Problem
	seen := map[uint64]bool{}
	var walk func(id uint64)
	walk = func(id uint64) {
		n := t.Nodes[id]
		if n == nil || seen[id] {
			return
		}
		seen[id] = true
		if word, ok := checkNames[n.Role]; ok && !named(t, n) {
			out = append(out, Problem{Node: n.ID, Role: n.Role, Text: word + " has no name"})
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(t.Root)
	return out
}

// named reports whether n has a name, or is a list or tree item with a
// named node under it.
func named(t *Tree, n *Node) bool {
	if strings.TrimSpace(n.Name) != "" {
		return true
	}
	if n.Role != RoleListItem && n.Role != RoleTreeItem {
		return false
	}
	seen := map[uint64]bool{n.ID: true}
	stack := append([]uint64(nil), n.Children...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		c := t.Nodes[id]
		if c == nil || seen[id] {
			continue
		}
		seen[id] = true
		if strings.TrimSpace(c.Name) != "" {
			return true
		}
		stack = append(stack, c.Children...)
	}
	return false
}
