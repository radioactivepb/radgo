package a11y

import (
	"slices"
	"strings"
)

// The actions a macOS element offers. They are the platform-independent
// part of nsax_darwin.go, kept without a build tag so that they are
// tested on every platform, as focus.go is.

// Action bits, one element subclass per combination.
const (
	axPress uint8 = 1 << iota
	axIncrement
	axDecrement
	axShowMenu
	// axDisclose: the element takes setAccessibilityDisclosed:, which
	// VoiceOver's disclosure command (VO-\) sends to an outline row to
	// expand or collapse it. NSAccessibility has no Expand or Collapse
	// action; this attribute is how a row asks for them (issue #9).
	axDisclose
	// axText: the element answers for its text (nsaxtext.go).
	axText
	// axReveal: the element takes the action AXScrollToVisible, which
	// VoiceOver asks for when its cursor goes to a row out of view (#249).
	axReveal
)

// actionMask returns the action bits of n's element. Expand and Collapse
// set the same bit, so a row that opens or closes keeps its element.
// Only the rows of a tree take them this way: an expander's header is a
// disclosure triangle, which VoiceOver presses (Click).
func actionMask(n *Node) uint8 {
	var m uint8
	if hasAXText(n) {
		m |= axText
	}
	if n.Pos > 0 || n.Role == RoleTableCell && n.Cell != nil {
		m |= axReveal
	}
	for _, act := range n.Actions {
		switch act {
		case Click:
			m |= axPress
		case Increment:
			m |= axIncrement
		case Decrement:
			m |= axDecrement
		case ShowMenu:
			m |= axShowMenu
		case Expand, Collapse:
			if treeRow(n) {
				m |= axDisclose
			}
		}
	}
	return m
}

// partMask is what the cell made for a row with the actions mask, and the
// text in it, offer: VoiceOver's cursor is on them, and a press is one of
// the row.
func partMask(mask uint8) uint8 { return axReveal | mask&axPress }

// treeRow reports whether n is a row of a tree: of a Tree, or of a table
// whose rows open and close.
func treeRow(n *Node) bool {
	return n.Role == RoleTreeItem || n.Role == RoleTableRow && n.Level > 0
}

// hasTreeRows reports whether table n of t has rows that open and close.
// macOS calls such a table an outline, as it does a tree. The rows may be
// in nodes without a role.
func hasTreeRows(t *Tree, n *Node) bool {
	return slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		return c != nil && c != n && (treeRow(c) || c.Role == RoleNone && hasTreeRows(t, c))
	})
}

// listTable reports whether macOS is to show list n of t as a table of one
// column: one whose rows say how many they are. VoiceOver goes past the
// children that an AXList has only by the rows of a table, which has a
// place for each (#272). A list without that number stays one, such as the
// tiles of a grid or the commands of a menu, and so does a document's,
// whose items have a Text: a table's row would show only what is under
// them, and all of them are there (#300).
func listTable(t *Tree, n *Node) bool {
	if slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		return c != nil && c.Role == RoleListItem && c.Text != nil
	}) {
		return false
	}
	return (n.Role == RoleList || n.Role == RoleNone) && slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		return c != nil && c != n && (c.Role == RoleListItem && c.Pos > 0 && c.SetSize > 0 || c.Role == RoleNone && listTable(t, c))
	})
}

// documentList reports whether n is a list of a document, whose items
// have their own text, not a widget's rows. macOS gets it with the
// AXContentList subrole, as WebKit gives an HTML list: VoiceOver said
// nothing of a list without it (#300).
func documentList(t *Tree, n *Node) bool {
	return n.Role == RoleList && slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		return c != nil && c.Role == RoleListItem && c.Text != nil
	})
}

// tableRow returns the node that macOS is to show for n, a child of a
// table, or of a list or tree shown with rows: a row in place of an item
// or a section's header, else n.
func tableRow(n *Node) *Node {
	if n.Pos == 0 || n.Role != RoleListItem && n.Role != RoleHeading {
		return n
	}
	row := *n
	row.Role, row.Level = RoleTableRow, 0
	return &row
}

// bareRow reports whether row n of t has something in it but no cell,
// which VoiceOver needs to reach it. Rows under a row are no content.
func bareRow(t *Tree, n *Node) bool {
	return len(n.Children) > 0 && !slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		if c == nil || c == n {
			return false
		}
		switch c.Role {
		case RoleTableCell, RoleTableRow, RoleTreeItem:
			return true
		case RoleNone:
			return len(c.Children) > 0 && !bareRow(t, c)
		}
		return false
	})
}

// discloseAction turns setAccessibilityDisclosed: with argument arg (a
// BOOL: only its low byte counts) on node n's element into the action it
// asks for: Expand for YES, Collapse for NO. It reports false when n is
// gone or does not offer that action now, as when VoiceOver discloses a
// row that is already open.
func discloseAction(n *Node, arg uintptr) (Action, bool) {
	act := Collapse
	if arg&0xff != 0 {
		act = Expand
	}
	if n == nil || !slices.Contains(n.Actions, act) {
		return 0, false
	}
	return act, true
}

// settable is what an assistive technology may set on an element, and ask
// of it.
type settable struct {
	focus, selection, text, disclosed bool
	mask                              uint8 // the actions it offers
}

func settableOf(n *Node) settable {
	m := actionMask(n)
	return settable{canFocus(n), canSelectText(n), canSetText(n), m&axDisclose != 0, m}
}

// canFocus reports whether n takes the keyboard focus now.
func canFocus(n *Node) bool {
	return n.States&Focusable != 0 && accepts(n, DoAction)
}

// focusRequest reports whether setAccessibilityFocused: with argument arg
// (a BOOL, as in discloseAction) on node n's element asks for the
// keyboard focus. NO asks for nothing: the focus has to be somewhere.
func focusRequest(n *Node, arg uintptr) bool {
	return n != nil && arg&0xff != 0 && canFocus(n)
}

// bareCells reports whether table n of t has cells of its own, in no rows,
// as a calendar has. macOS knows no such table, which would be empty: it
// gets a group of buttons.
func bareCells(t *Tree, n *Node) bool {
	return slices.ContainsFunc(n.Children, func(id uint64) bool {
		c := t.Nodes[id]
		return c != nil && c.Role == RoleTableCell
	})
}

// rowParents returns, for rows with these levels at these places, the
// index of the row each is under, -1 for none: the nearest one before it
// of a lower level. Level 0 is a row outside any tree. A row whose parent
// is scrolled out of view has none, also when a row further up, such as
// the first of the tree, is there.
func rowParents(levels, places []int) []int {
	order := make([]int, len(levels))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return places[a] - places[b] })
	out := make([]int, len(levels))
	var open []int // the rows the next one may be under
	for k, i := range order {
		if k > 0 && places[i] != places[order[k-1]]+1 {
			open = open[:0]
		}
		for len(open) > 0 && levels[open[len(open)-1]] >= levels[i] {
			open = open[:len(open)-1]
		}
		out[i] = -1
		if levels[i] == 0 {
			continue
		}
		if len(open) > 0 {
			out[i] = open[len(open)-1]
		}
		open = append(open, i)
	}
	return out
}

// maxAllRows bounds the rows of a table that VoiceOver is given places
// for; the array takes eight bytes and a retain for each.
const maxAllRows = 1 << 20

// allRows returns the elements for all count rows of a table: rows at
// their places, and filler at the others. When there are too many it
// returns only rows.
func allRows[E any](rows []E, places []int, count int, filler E) []E {
	if count > maxAllRows {
		return rows
	}
	out := slices.Repeat([]E{filler}, count)
	for i, p := range places {
		out[p] = rows[i]
	}
	return out
}

// cellText is the text that the row or cell n, which has nothing in it, shows
// VoiceOver: its name, and for a row its description, which VoiceOver does
// not read as the help of a row. The row's label is the same.
func cellText(n *Node) string {
	if n.Description == "" || n.Role != RoleTableRow && n.Role != RoleTreeItem {
		return n.Name
	}
	return n.Name + ", " + n.Description
}

// invalidHelp is the macOS help text of a node in the Invalid state:
// its description followed by "invalid entry". NSAccessibility has no
// invalid property to set on an element, so the state is said in the
// help, which VoiceOver reads after the element.
func invalidHelp(desc string) string {
	if desc == "" {
		return "invalid entry"
	}
	return desc + ", invalid entry"
}

// dialogText is what is said when dialog d of t opens: its name and
// kind ("dialog", in the user's language), and its message, as AppKit's
// own alerts are read. VoiceOver itself says only which button has the
// focus. The message is d's labels; a dialog with anything but buttons
// to use is a form, whose labels are read as the focus reaches each
// field, so it is only named.
func dialogText(t *Tree, d *Node, kind string) string {
	out := strings.TrimSpace(d.Name + " " + kind)
	if d.Description != "" {
		out += ". " + d.Description
	}
	var labels []string
	form := false
	seen := map[uint64]bool{}
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, id := range n.Children {
			c := t.Nodes[id]
			if c == nil || seen[id] {
				continue
			}
			seen[id] = true
			// A document's list items hold its text too, and may hold the
			// pieces of it between links, which are then not said again.
			part := n.Role == RoleListItem && c.Role == RoleLabel && strings.Contains(n.Name, c.Name)
			if (c.Role == RoleLabel || c.Role == RoleListItem && c.Text != nil) && c.Name != "" && !part {
				labels = append(labels, c.Name)
			}
			form = form || c.States&Focusable != 0 && c.Role != RoleButton
			walk(c)
		}
	}
	walk(d)
	if form {
		labels = nil
	}
	if d.Name == "" && d.Description == "" && labels == nil {
		return "" // only "dialog" helps nobody
	}
	if labels != nil {
		out += ". " + strings.Join(labels, " ")
	}
	return announceText(out)
}

// pickedItem is the list holding t's focused item, and the item, which
// the list is to call its selected child. It returns 0, 0 when no item
// of a list has the focus, and for a list that selects several items:
// the one the arrow keys are on may not be among them, and those out of
// view are not in the tree. parent is the ID of the node that n's
// element is in.
func pickedItem(t *Tree, parent func(n *Node) uint64) (list, item uint64) {
	n := t.Nodes[t.Focus]
	if n == nil || n.Role != RoleListItem {
		return 0, 0
	}
	l := t.Nodes[parent(n)]
	if l == nil || l.Role != RoleList || l.States&MultiSelect != 0 {
		return 0, 0
	}
	return l.ID, n.ID
}
