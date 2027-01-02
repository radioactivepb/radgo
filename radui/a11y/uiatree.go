package a11y

// The Windows adapter's view of a Tree (UIA_DESIGN.md sections 4.1, 4.2,
// 5 and 6.1): which nodes UIA sees, their control types, properties and
// patterns, and geometry. No build tag: everything here is pure and is
// tested on every platform.

import (
	"math"
	"slices"
	"strconv"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
)

// maxDepth bounds every walk of a tree, so a cycle or a very deep tree
// from a buggy app cannot hang a UIA thread.
const maxDepth = 1000

// uiaSnap is one immutable view of a window: the tree and the exposed
// parent of every exposed node. A snapshot is swapped whole by Update and
// read without a lock.
type uiaSnap struct {
	tree   *Tree
	parent map[uint64]uint64 // exposed node -> exposed parent; the root has none

	// The tree's native popup windows (internal/a11ypopup, radgo #36),
	// nil without any: the popup window that serves each node of a
	// popup's subtree, and each popup's top node and place. A popup
	// window is a fragment root of its own; the top-level window's
	// fragment is every node not in frag.
	frag map[uint64]uintptr
	pops map[uintptr]uiaPopup
}

// uiaPopup is one popup window of a snapshot: its top node, and where
// its client area starts in the tree's coordinates.
type uiaPopup struct {
	top  uint64
	x, y float64
}

// setPopups records the popups whose top node is an exposed node of s,
// other than the root. A popup whose top node is already in another
// popup's subtree, or whose window is listed twice, is left out: its
// nodes stay where they are.
func (s *uiaSnap) setPopups(ps []a11ypopup.Popup) {
	for _, p := range ps {
		if p.Native == 0 || p.Node == s.tree.Root || s.node(p.Node) == nil || s.frag[p.Node] != 0 {
			continue
		}
		if _, dup := s.pops[p.Native]; dup {
			continue
		}
		if s.frag == nil {
			s.frag, s.pops = map[uint64]uintptr{}, map[uintptr]uiaPopup{}
		}
		s.pops[p.Native] = uiaPopup{top: p.Node, x: p.X, y: p.Y}
		stack := []uint64{p.Node}
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if s.frag[id] != 0 {
				continue
			}
			s.frag[id] = p.Native
			stack = append(stack, s.exposedChildren(id)...)
		}
	}
}

// dropPopup takes popup window h out of s: its nodes are served in the
// fragment of the node its top hangs from. Only the snapshot's builder
// calls it, before the snapshot is published.
func (s *uiaSnap) dropPopup(h uintptr) {
	p, ok := s.pops[h]
	if !ok {
		return
	}
	delete(s.pops, h)
	to := s.frag[s.parent[p.top]] // 0: the top-level window's
	for id, f := range s.frag {
		if f != h {
			continue
		}
		if to == 0 {
			delete(s.frag, id)
		} else {
			s.frag[id] = to
		}
	}
}

// fragOf is the window whose fragment node id is in: its popup window,
// or top, the top-level window.
func (s *uiaSnap) fragOf(id uint64, top uintptr) uintptr {
	if h := s.frag[id]; h != 0 {
		return h
	}
	return top
}

// isPopupTop reports whether id is the top node of a popup window, which
// its popup's root object serves.
func (s *uiaSnap) isPopupTop(id uint64) bool {
	h := s.frag[id]
	return h != 0 && s.pops[h].top == id
}

// fragChildren is exposedChildren without the children in another
// fragment: the top nodes of popups, under the window's root.
func (s *uiaSnap) fragChildren(id uint64) []uint64 {
	cs := s.exposedChildren(id)
	if s.frag == nil {
		return cs
	}
	f := s.frag[id]
	return slices.DeleteFunc(cs, func(c uint64) bool { return s.frag[c] != f })
}

// newSnap builds the snapshot of t. Only nodes reachable from the root
// through exposed children are in parent; RoleNone nodes are walked
// through and never appear themselves.
func newSnap(t *Tree) *uiaSnap {
	s := &uiaSnap{tree: t, parent: make(map[uint64]uint64, len(t.Nodes))}
	if t.Nodes[t.Root] == nil {
		return s
	}
	type item struct {
		id    uint64
		depth int
	}
	stack := []item{{t.Root, 0}}
	seen := map[uint64]bool{t.Root: true}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.depth >= maxDepth {
			continue
		}
		for _, c := range s.exposedChildren(it.id) {
			if seen[c] {
				continue
			}
			seen[c] = true
			s.parent[c] = it.id
			stack = append(stack, item{c, it.depth + 1})
		}
	}
	return s
}

// node is the exposed node id, or nil when the snapshot has no such
// exposed node (gone, RoleNone, or unreachable).
func (s *uiaSnap) node(id uint64) *Node {
	n := s.tree.Nodes[id]
	if n == nil || n.Role == RoleNone {
		return nil
	}
	if id != s.tree.Root {
		if _, ok := s.parent[id]; !ok {
			return nil
		}
	}
	return n
}

// exposedChildren lists the children UIA sees under id, in order:
// RoleNone children are replaced by their own exposed children, and IDs
// missing from Nodes are skipped (as on Linux).
func (s *uiaSnap) exposedChildren(id uint64) []uint64 {
	n := s.tree.Nodes[id]
	if n == nil {
		return nil
	}
	var out []uint64
	var walk func(cs []uint64, depth int)
	walk = func(cs []uint64, depth int) {
		for _, c := range cs {
			cn := s.tree.Nodes[c]
			if cn == nil || c == id {
				continue
			}
			if cn.Role == RoleNone {
				if depth < 64 {
					walk(cn.Children, depth+1)
				}
				continue
			}
			out = append(out, c)
		}
	}
	walk(n.Children, 0)
	return out
}

// sibling returns the exposed sibling of id at offset d (+1 next, -1
// previous), or 0.
func (s *uiaSnap) sibling(id uint64, d int) uint64 {
	p, ok := s.parent[id]
	if !ok {
		return 0
	}
	cs := s.fragChildren(p)
	for i, c := range cs {
		if c == id {
			if j := i + d; j >= 0 && j < len(cs) {
				return cs[j]
			}
			return 0
		}
	}
	return 0
}

// hit finds the deepest exposed node at the point (window coordinates)
// in the subtree of id, or 0 when the point is outside id. The last
// child is on top, as on Linux. Popups are not entered from the window's
// root: their own roots hit-test them.
func (s *uiaSnap) hit(id uint64, x, y float64) uint64 {
	in := func(n *Node) bool {
		b := n.Bounds
		return x >= b.X && y >= b.Y && x < b.X+b.W && y < b.Y+b.H
	}
	n := s.node(id)
	if n == nil || !in(n) {
		return 0
	}
	for depth := 0; depth < maxDepth; depth++ {
		var next uint64
		cs := s.fragChildren(id)
		for i := len(cs) - 1; i >= 0; i-- {
			if c := s.tree.Nodes[cs[i]]; c != nil && in(c) {
				next = cs[i]
				break
			}
		}
		if next == 0 {
			break
		}
		id = next
	}
	return id
}

// focusActive reports whether the window is active (its root node has
// Active, which widget sets), so that its focus node has keyboard focus.
func (s *uiaSnap) focusActive() bool {
	r := s.tree.Nodes[s.tree.Root]
	return r != nil && r.States&Active != 0
}

// controlTypes maps each role to its UIA control type (section 5.1).
var controlTypes = [...]int32{
	RoleNone:          0,
	RoleWindow:        uiaWindowControlTypeID,
	RoleGroup:         uiaGroupControlTypeID,
	RoleLabel:         uiaTextControlTypeID,
	RoleHeading:       uiaTextControlTypeID,
	RoleButton:        uiaButtonControlTypeID,
	RoleToggleButton:  uiaButtonControlTypeID,
	RoleCheckBox:      uiaCheckBoxControlTypeID,
	RoleRadioButton:   uiaRadioButtonControlTypeID,
	RoleTextField:     uiaEditControlTypeID,
	RoleTextArea:      uiaEditControlTypeID,
	RolePassword:      uiaEditControlTypeID,
	RoleSlider:        uiaSliderControlTypeID,
	RoleProgressBar:   uiaProgressBarControlTypeID,
	RoleList:          uiaListControlTypeID,
	RoleListItem:      uiaListItemControlTypeID,
	RoleTree:          uiaTreeControlTypeID,
	RoleTreeItem:      uiaTreeItemControlTypeID,
	RoleTabList:       uiaTabControlTypeID,
	RoleTab:           uiaTabItemControlTypeID,
	RoleTabPanel:      uiaPaneControlTypeID,
	RoleMenuBar:       uiaMenuBarControlTypeID,
	RoleMenu:          uiaMenuControlTypeID,
	RoleMenuItem:      uiaMenuItemControlTypeID,
	RoleCheckMenuItem: uiaMenuItemControlTypeID,
	RoleSeparator:     uiaSeparatorControlTypeID,
	RoleDialog:        uiaWindowControlTypeID,
	RoleAlert:         uiaGroupControlTypeID,
	RoleComboBox:      uiaComboBoxControlTypeID,
	RoleScrollView:    uiaPaneControlTypeID,
	RoleImage:         uiaImageControlTypeID,
	RoleTooltip:       uiaToolTipControlTypeID,
	RoleStatusBar:     uiaStatusBarControlTypeID,
	RoleLink:          uiaHyperlinkControlTypeID,
	RoleTable:         uiaTableControlTypeID,
	RoleTableRow:      uiaDataItemControlTypeID,
	RoleTableCell:     uiaDataItemControlTypeID,
	RoleColumnHeader:  uiaHeaderItemControlTypeID,
	RoleSpinButton:    uiaSpinnerControlTypeID,
	RoleSplitPane:     uiaSeparatorControlTypeID,
	RoleToolBar:       uiaToolBarControlTypeID,
	RoleTerminal:      uiaEditControlTypeID,
}

// controlType is r's control type; a role with no row (added later) is
// Custom.
func controlType(r Role) int32 {
	if int(r) < len(controlTypes) && controlTypes[r] != 0 {
		return controlTypes[r]
	}
	return uiaCustomControlTypeID
}

func hasAction(n *Node, a Action) bool {
	for _, x := range n.Actions {
		if x == a {
			return true
		}
	}
	return false
}

// selectionContainerRole reports whether r serves Selection.
func selectionContainerRole(r Role) bool {
	return r == RoleList || r == RoleTree || r == RoleTabList || r == RoleTable
}

// patternsOf is the set of pattern interfaces n serves now (sections 4.2
// and 6.1), always within the role's fixed set (rolePatterns). Click is
// offered through exactly one of Toggle, SelectionItem or Invoke; an
// expander header (a button with Expandable) serves Invoke and
// ExpandCollapse both, because Narrator presses it.
func patternsOf(n *Node) ifaceSet {
	var s ifaceSet
	toggle := n.States&Checkable != 0 || n.Role == RoleCheckBox || n.Role == RoleCheckMenuItem || n.Role == RoleToggleButton
	selItem := n.States&Selectable != 0 || n.Role == RoleRadioButton || n.Role == RoleTab
	if toggle {
		s |= setOf(uiToggle)
	}
	if selItem {
		s |= setOf(uiSelectionItem)
	}
	if hasAction(n, Click) && !toggle && !selItem {
		s |= setOf(uiInvoke)
	}
	// A slider's Value.Text is how its value reads, "1:05 / 9:00" rather
	// than a percentage: Narrator reads it from the Value pattern.
	if n.Text != nil || n.Role == RolePassword || n.Role == RoleSlider && n.Value != nil && n.Value.Text != "" {
		s |= setOf(uiValue)
	}
	if n.Text != nil && n.Role != RolePassword {
		s |= setOf(uiText)
	}
	// Busy means indeterminate only on a progress bar, whose value is then
	// hidden, as on AT-SPI and macOS; any other busy node keeps it (#335).
	if n.Value != nil && (n.Role != RoleProgressBar || n.States&Busy == 0) {
		s |= setOf(uiRangeValue)
	}
	if n.States&(Expandable|Expanded|HasPopup) != 0 || n.Role == RoleTreeItem {
		s |= setOf(uiExpandCollapse)
	}
	if selectionContainerRole(n.Role) {
		s |= setOf(uiSelection)
	}
	if n.Scroll != nil {
		s |= setOf(uiScroll)
	}
	if n.Grid != nil {
		s |= setOf(uiGrid, uiTable)
	}
	// A cell; patternsAt also wants a grid above it.
	if n.Cell != nil && n.Cell.Row >= 0 && n.Cell.Col >= 0 {
		s |= setOf(uiGridItem, uiTableItem)
	}
	if int(n.Role) < len(rolePatterns) {
		return s & rolePatterns[n.Role]
	}
	return 0
}

// patternIface maps a pattern ID to the interface that serves it.
func patternIface(id int32) (ifaceIndex, bool) {
	switch id {
	case uiaInvokePatternID:
		return uiInvoke, true
	case uiaTogglePatternID:
		return uiToggle, true
	case uiaValuePatternID:
		return uiValue, true
	case uiaRangeValuePatternID:
		return uiRangeValue, true
	case uiaExpandCollapsePatternID:
		return uiExpandCollapse, true
	case uiaSelectionItemPatternID:
		return uiSelectionItem, true
	case uiaSelectionPatternID:
		return uiSelection, true
	case uiaTextPatternID:
		return uiText, true
	case uiaScrollPatternID:
		return uiScroll, true
	case uiaScrollItemPatternID:
		return uiScrollItem, true
	case uiaGridPatternID:
		return uiGrid, true
	case uiaGridItemPatternID:
		return uiGridItem, true
	case uiaTablePatternID:
		return uiTable, true
	case uiaTableItemPatternID:
		return uiTableItem, true
	}
	return 0, false
}

func toggleState(n *Node) int32 {
	switch {
	case n.States&Mixed != 0:
		return toggleStateIndeterminate
	case n.States&(Checked|Pressed) != 0:
		return toggleStateOn
	}
	return toggleStateOff
}

func expandState(n *Node) int32 {
	switch {
	case n.States&Expanded != 0:
		return expandCollapseStateExpanded
	case n.Role == RoleTreeItem && n.States&Expandable == 0:
		return expandCollapseStateLeafNode
	}
	return expandCollapseStateCollapsed
}

func isSelected(n *Node) bool {
	if n.Role == RoleRadioButton {
		return n.States&(Checked|Selected) != 0
	}
	return n.States&Selected != 0
}

// valueReadOnly is IValueProvider's read-only flag. It follows the states
// only: a terminal that refuses SetText is typed in all the same, and
// should not be read as read-only.
func valueReadOnly(n *Node) bool {
	return n.States&Editable == 0 || n.States&(ReadOnly|Disabled) != 0
}

// rangeReadOnly is IRangeValueProvider's read-only flag.
func rangeReadOnly(n *Node) bool {
	return !accepts(n, SetValue)
}

// largeChange is RangeValue's LargeChange: a tenth of the range, at
// least one step.
func largeChange(v *Value) float64 {
	return max(v.Step, (v.Max-v.Min)/10)
}

// propValue is one property value in Go form, turned into a VARIANT by
// the method that answers (a string becomes a BSTR there).
type propValue struct {
	vt uint16 // vtEmpty, vtI4, vtBool, vtR8 or vtBSTR
	i  int32
	b  bool
	f  float64
	s  string
}

func pI4(i int32) propValue     { return propValue{vt: vtI4, i: i} }
func pBool(b bool) propValue    { return propValue{vt: vtBool, b: b} }
func pStr(s string) propValue   { return propValue{vt: vtBSTR, s: s} }
func pR8(f float64) propValue   { return propValue{vt: vtR8, f: f} }
func (p propValue) empty() bool { return p.vt == vtEmpty }

// property answers GetPropertyValue for node n of snapshot s (section
// 5.2). focused is whether n is the focus of an active window. Any ID
// not listed is empty, which sends UIA to its default or the host.
func property(n *Node, id int32, focused bool, toolkit string) propValue {
	unnamedGroup := n.Role == RoleGroup && n.Name == ""
	switch id {
	case uiaControlTypePropertyID:
		return pI4(controlType(n.Role))
	case uiaNamePropertyID:
		return pStr(uiaName(n))
	case uiaHelpTextPropertyID:
		if h := uiaHelp(n); h != "" {
			return pStr(h)
		}
	case uiaIsEnabledPropertyID:
		return pBool(n.States&Disabled == 0)
	case uiaIsKeyboardFocusablePropertyID:
		return pBool(n.States&Focusable != 0 && n.States&Disabled == 0)
	case uiaHasKeyboardFocusPropertyID:
		return pBool(focused)
	case uiaIsOffscreenPropertyID:
		return pBool(n.States&Offscreen != 0)
	case uiaIsPasswordPropertyID:
		return pBool(n.Role == RolePassword)
	case uiaOrientationPropertyID:
		switch {
		case n.States&Horizontal != 0:
			return pI4(orientationHorizontal)
		case n.States&Vertical != 0:
			return pI4(orientationVertical)
		}
	case uiaIsControlElementPropertyID:
		return pBool(!unnamedGroup)
	case uiaIsContentElementPropertyID:
		// A header item is not content (its control type's rules): the
		// Table pattern is how a cell's headers are read.
		return pBool(!unnamedGroup && n.Role != RoleColumnHeader)
	case uiaAutomationIDPropertyID:
		return pStr(strconv.FormatUint(n.ID, 10))
	case uiaFrameworkIDPropertyID:
		return pStr(toolkit)
	case uiaLocalizedControlTypePropertyID:
		if n.Role == RoleSplitPane {
			return pStr("splitter")
		}
	case uiaHeadingLevelPropertyID:
		if n.Role == RoleHeading && n.Level > 0 {
			return pI4(uiaHeadingLevel1 + int32(min(max(n.Level, 1), 9)) - 1)
		}
	case uiaLevelPropertyID:
		if n.Role == RoleTreeItem && n.Level > 0 {
			return pI4(int32(n.Level))
		}
	case uiaPositionInSetPropertyID:
		if pos, _, ok := placeInList(n); ok {
			return pI4(count32(pos))
		}
	case uiaSizeOfSetPropertyID:
		if _, size, ok := placeInList(n); ok {
			return pI4(count32(size))
		}
	case uiaIsDialogPropertyID:
		return pBool(n.Role == RoleDialog || dialogWindow(n))
	case uiaLiveSettingPropertyID:
		if n.Role == RoleAlert {
			return pI4(liveSettingAssertive)
		}
	case uiaIsDataValidForFormPropertyID:
		return pBool(n.States&Invalid == 0)
	case uiaAriaPropertiesPropertyID:
		if s := ariaProperties(n); s != "" {
			return pStr(s)
		}
	}
	return propValue{}
}

// ariaProperties is a node's UIA AriaProperties string: "busy=true"
// while it is Busy, else "". UIA has no busy property of its own; NVDA
// and other clients read ARIA states from this one.
func ariaProperties(n *Node) string {
	if n.States&Busy != 0 {
		return "busy=true"
	}
	return ""
}

// screenMap converts between window logical units and physical screen
// pixels (section 5.3): origin is the client area's top-left on screen,
// scale the window's DPI over 96.
type screenMap struct {
	x, y, scale float64
}

func (m screenMap) toScreen(r gfx.Rect) uiaRect {
	clamp := func(v float64) float64 {
		if math.IsNaN(v) {
			return 0
		}
		return max(-1e9, min(1e9, v))
	}
	return uiaRect{
		left:   clamp(m.x + r.X*m.scale),
		top:    clamp(m.y + r.Y*m.scale),
		width:  clamp(max(0, r.W*m.scale)),
		height: clamp(max(0, r.H*m.scale)),
	}
}

func (m screenMap) fromScreen(x, y float64) (float64, float64) {
	s := m.scale
	if s <= 0 || math.IsNaN(s) {
		s = 1
	}
	return (x - m.x) / s, (y - m.y) / s
}
