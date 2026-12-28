package a11y

// What Narrator reads of a Description (radgo #657). It has no build tag;
// tested with the fake UIA.

// Narrator reads a list, tree or table row's Name and nothing else of it,
// so a row with no children has its Description, such as a setting's value
// or a command's keys, in its Name. Narrator also reads the new Name of
// the focused row. A row with children is named as it is.
func describedRow(n *Node) bool {
	return n.Description != "" && len(n.Children) == 0 &&
		(n.Role == RoleListItem || n.Role == RoleTreeItem || n.Role == RoleTableRow)
}

// uiaName is the Name that n's element reports.
func uiaName(n *Node) string {
	switch {
	case !describedRow(n):
		return n.Name
	case n.Name == "":
		return n.Description
	}
	return n.Name + ", " + n.Description
}

// uiaHelp is the HelpText that n's element reports: a row's Description is
// not said a second time.
func uiaHelp(n *Node) string {
	if describedRow(n) {
		return ""
	}
	return n.Description
}

// descriptionActivity is the activity ID of the notifications that say a
// new Description of the node with the focus.
const descriptionActivity = "radui.description"
