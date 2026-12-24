package widget

import "git.radon.win/radon/radgo/radui/a11y"

// WidgetInfo is what a debugging tool shows about a widget beyond its
// exported fields (Inspect).
type WidgetInfo struct {
	// Constraints are those of the widget's last Measure and Measured
	// what it returned. MeasureValid is false when the widget was not
	// measured since it or a child last asked for layout (Relayout).
	Constraints  Constraints
	Measured     Size
	MeasureValid bool
	// Access is the widget's own accessibility node, as Root.AccessTree
	// builds it but with ID 0, no children and bounds in window
	// coordinates. Its role is a11y.RoleNone when the widget has no
	// node of its own (most containers). Virtual holds the nodes of the
	// parts that are not widgets (menu items, list rows).
	Access  a11y.Node
	Virtual []a11y.Node
}

// Inspect describes w for a debugging tool such as widget/inspect. Its
// accessibility node is only filled in while w is in a Root's tree, and
// building it does not disturb the Root's AccessTree. It matches the
// node AccessTree gives w except that a11y.Offscreen is never set:
// Inspect does not look at the clips of w's ancestors. A widget whose
// content its parent's node says, the marker and first paragraph of a
// DocView list item, has no node of its own.
func Inspect(w Widget) WidgetInfo {
	b := w.WidgetBase()
	info := WidgetInfo{Constraints: b.mcC, Measured: b.mcS, MeasureValid: b.mcOK}
	r := b.root
	if r == nil || b.accItem != nil && b.accItem.merged(w) {
		return info
	}
	top := w
	for p := top.WidgetBase().parent; p != nil; p = p.WidgetBase().parent {
		top = p
	}
	n, c := r.describeAccess(w, b.WindowRect(), r.accessView(top), 0)
	if !c.labelsChild {
		if b.accBusy && n.Role == a11y.RoleNone {
			n.Role = a11y.RoleGroup // as AccessTree: a busy container gets a node
		}
		n.States |= b.accStates()
	}
	if b.Disabled() {
		n.States |= a11y.Disabled
	}
	if n.Role != a11y.RoleNone && b.focusable && !b.Disabled() {
		n.States |= a11y.Focusable
	}
	if r.focus == w && r.winFocus && c.focusKey < 0 {
		n.States |= a11y.Focused
	}
	n.ID = 0
	info.Access = *n
	for _, v := range c.virtual {
		v.ID = 0
		info.Virtual = append(info.Virtual, *v)
	}
	return info
}
