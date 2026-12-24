package widgettest

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/testhook"
)

// Element is a node of the accessibility tree that Find returned. It
// names the node by its ID, which stays the same while its widget is in
// the tree, so its methods read the node as it is when they are called,
// not as it was when it was found.
type Element struct {
	h  *Harness
	id uint64
}

// ID returns the node's ID in the accessibility tree.
func (e *Element) ID() uint64 { return e.id }

// Node returns the node as it is now, or nil when it has left the tree.
func (e *Element) Node() *a11y.Node { return e.h.Tree().Nodes[e.id] }

// node returns the node, failing the test when it is gone.
func (e *Element) node() *a11y.Node {
	e.h.tb.Helper()
	n := e.Node()
	if n == nil {
		e.h.tb.Fatalf("widgettest: node %#x is no longer in the tree", e.id)
	}
	return n
}

// Exists reports whether the node is still in the tree.
func (e *Element) Exists() bool { return e.Node() != nil }

// Widget returns the widget that made the node: the widget itself, or
// for a node it made for a part of itself (a list's row, a table's
// cell, a tab) the widget that holds the part. Nil when the node is
// gone.
func (e *Element) Widget() widget.Widget {
	w, _ := testhook.AccessWidget(e.h.root, e.id).(widget.Widget)
	return w
}

// Role returns the node's role.
func (e *Element) Role() a11y.Role { e.h.tb.Helper(); return e.node().Role }

// Name returns the node's accessible name: a button's or checkbox's
// label, a form field's label.
func (e *Element) Name() string { e.h.tb.Helper(); return e.node().Name }

// Description returns the node's description: a field's placeholder,
// a tooltip.
func (e *Element) Description() string { e.h.tb.Helper(); return e.node().Description }

// Text returns the node's text: an editable field's contents, a
// paragraph's text, or for other nodes their name. A password field's contents
// are never exposed, so its Text is "".
func (e *Element) Text() string {
	e.h.tb.Helper()
	n := e.node()
	// Before Text: a password field's Text holds a bullet for each
	// character.
	if n.Role == a11y.RolePassword {
		return ""
	}
	if n.Text != nil {
		return n.Text.Value
	}
	return n.Name
}

// Selection returns the selected byte range of a node's text,
// such as an editable field's or a RichText's, start and end equal when nothing is selected (the caret), and
// fails the test for a node with no text to select in.
func (e *Element) Selection() (start, end int) {
	e.h.tb.Helper()
	n := e.node()
	if n.Text == nil {
		e.h.tb.Fatalf("widgettest: node %q has no text to select in", n.Name)
	}
	return n.Text.SelStart, n.Text.SelEnd
}

// Caret returns the caret's byte offset in a node's text, such as an
// editable field's, and fails the test for a node with no text to select in.
func (e *Element) Caret() int {
	e.h.tb.Helper()
	n := e.node()
	if n.Text == nil {
		e.h.tb.Fatalf("widgettest: node %q has no text to select in", n.Name)
	}
	return n.Text.Caret
}

// Value returns a slider's, spin box's or progress bar's value, and
// fails the test for a node with none.
func (e *Element) Value() float64 {
	e.h.tb.Helper()
	n := e.node()
	if n.Value == nil {
		e.h.tb.Fatalf("widgettest: node %q has no value", n.Name)
	}
	return n.Value.Now
}

// Bounds returns the node's rectangle in window coordinates, logical
// pixels.
func (e *Element) Bounds() gfx.Rect { e.h.tb.Helper(); return e.node().Bounds }

// Has reports whether the node has all of the states s.
func (e *Element) Has(s a11y.State) bool { e.h.tb.Helper(); return e.node().States&s == s }

// Focused reports whether the node has the keyboard focus.
func (e *Element) Focused() bool { e.h.tb.Helper(); return e.Has(a11y.Focused) }

// Checked reports whether a checkbox, switch, radio button or check
// menu item is on.
func (e *Element) Checked() bool { e.h.tb.Helper(); return e.Has(a11y.Checked) }

// Selected reports whether a list item, tab or similar is selected.
func (e *Element) Selected() bool { e.h.tb.Helper(); return e.Has(a11y.Selected) }

// Enabled reports whether the node is not disabled.
func (e *Element) Enabled() bool { e.h.tb.Helper(); return !e.Has(a11y.Disabled) }

// Center returns the middle of the node's bounds.
func (e *Element) Center() (x, y float64) {
	e.h.tb.Helper()
	b := e.node().Bounds
	return b.X + b.W/2, b.Y + b.H/2
}

// Click clicks the middle of the node with the pointer, as a user
// would; a covered or disabled widget does not get it.
func (e *Element) Click() {
	e.h.tb.Helper()
	e.h.Click(e.Center())
}

// DoubleClick double-clicks the middle of the node.
func (e *Element) DoubleClick() {
	e.h.tb.Helper()
	e.h.DoubleClick(e.Center())
}

// Do asks the node to carry out action, as an assistive technology
// would (widget.Root.HandleAccess), and runs a frame.
func (e *Element) Do(action a11y.Action) {
	e.h.tb.Helper()
	e.node()
	e.h.root.HandleAccess(a11y.Request{Node: e.id, Kind: a11y.DoAction, Action: action})
	e.h.Frame()
}

// Focus gives the node the keyboard focus, as an assistive technology
// would, and fails the test if it did not take it.
func (e *Element) Focus() {
	e.h.tb.Helper()
	e.Do(a11y.Focus)
	if !e.Focused() {
		e.h.tb.Fatalf("widgettest: node %q did not take the focus", e.Name())
	}
}

// Type focuses the node and types s into it: text input added at the
// caret, as from a keyboard.
func (e *Element) Type(s string) {
	e.h.tb.Helper()
	if !e.Focused() {
		e.Focus()
	}
	e.h.Type(s)
}
