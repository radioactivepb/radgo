package a11y

// The provider methods of the Windows adapter (UIA_DESIGN.md sections
// 4.1, 4.2, 5 and 6): IRawElementProviderSimple, Fragment, FragmentRoot
// and the control patterns, bound into the method table by bindMethods.
// No build tag: the fake client of the tests calls them through the
// same vtables a UIA client uses.
//
// Every method reads the window's snapshot without a lock, takes the
// adapter mutex only to get an element object (objFor), and calls out
// (allocations, geometry) with no lock held. Action methods check the
// adapter's closed flag and the window record's removed flag first
// (section 6.2), then queue a Request and return at once.

import (
	"fmt"
	"math"
	"os"
)

// bindMethods puts the implementations into comIfaces. uiacom.go's init
// calls it after building the table.
func bindMethods() {
	set := func(i ifaceIndex, name string, fn func(o *comObject, a *callArgs) uintptr) {
		for s := range comIfaces[i].methods {
			if m := &comIfaces[i].methods[s]; m.name == name {
				m.fn = fn
				return
			}
		}
		panic("a11y: no UIA method " + comIfaces[i].name + "." + name)
	}
	set(uiSimple, "GetPatternProvider", getPatternProvider)
	set(uiSimple, "GetPropertyValue", getPropertyValue)
	set(uiFragment, "Navigate", navigate)
	set(uiFragment, "get_BoundingRectangle", boundingRectangle)
	set(uiFragment, "GetEmbeddedFragmentRoots", func(o *comObject, a *callArgs) uintptr { return uintptr(sOK) })
	set(uiFragment, "SetFocus", setFocus)
	set(uiFragmentRoot, "ElementProviderFromPoint", elementFromPoint)
	set(uiFragmentRoot, "GetFocus", getFocus)

	set(uiInvoke, "Invoke", func(o *comObject, a *callArgs) uintptr { return click(o, uiInvoke) })
	set(uiToggle, "Toggle", func(o *comObject, a *callArgs) uintptr { return click(o, uiToggle) })
	set(uiToggle, "get_ToggleState", readI4(uiToggle, toggleState))

	set(uiValue, "SetValue", valueSet)
	set(uiValue, "get_Value", valueGet)
	set(uiValue, "get_IsReadOnly", readBool(uiValue, valueReadOnly))

	set(uiRangeValue, "SetValue", rangeSet)
	set(uiRangeValue, "get_Value", readF64(func(v *Value) float64 { return v.Now }))
	set(uiRangeValue, "get_IsReadOnly", readBool(uiRangeValue, rangeReadOnly))
	set(uiRangeValue, "get_Maximum", readF64(func(v *Value) float64 { return v.Max }))
	set(uiRangeValue, "get_Minimum", readF64(func(v *Value) float64 { return v.Min }))
	set(uiRangeValue, "get_LargeChange", readF64(largeChange))
	set(uiRangeValue, "get_SmallChange", readF64(func(v *Value) float64 { return v.Step }))

	set(uiExpandCollapse, "Expand", func(o *comObject, a *callArgs) uintptr { return expandCollapse(o, true) })
	set(uiExpandCollapse, "Collapse", func(o *comObject, a *callArgs) uintptr { return expandCollapse(o, false) })
	set(uiExpandCollapse, "get_ExpandCollapseState", readI4(uiExpandCollapse, expandState))

	set(uiSelectionItem, "Select", func(o *comObject, a *callArgs) uintptr { return selectItem(o, 0) })
	set(uiSelectionItem, "AddToSelection", func(o *comObject, a *callArgs) uintptr { return selectItem(o, 1) })
	set(uiSelectionItem, "RemoveFromSelection", func(o *comObject, a *callArgs) uintptr { return selectItem(o, -1) })
	set(uiSelectionItem, "get_IsSelected", readBool(uiSelectionItem, isSelected))
	set(uiSelectionItem, "get_SelectionContainer", selectionContainerOf)

	set(uiSelection, "GetSelection", getSelection)
	set(uiSelection, "get_CanSelectMultiple", readBool(uiSelection, func(n *Node) bool { return n.States&MultiSelect != 0 }))
	set(uiSelection, "get_IsSelectionRequired", readBool(uiSelection, func(n *Node) bool { return n.Role == RoleTabList }))

	bindTextMethods(set)
	bindGridMethods(set)
}

// uiaCall is what a method knows about its object: the window record,
// the snapshot and the node. n is nil for a pending root (UIA asked for
// the window before any tree came), which answers as an empty window.
type uiaCall struct {
	o    *comObject
	w    *uiaWin
	s    *uiaSnap
	n    *Node
	id   uint64
	root bool // o is a fragment root: the window's, or a popup window's
}

// uiaTarget resolves o against the latest snapshot. An element whose node
// is gone, or has another role now, is not available. Objects of the
// core's own tests carry no uiaNode and answer E_NOTIMPL.
func uiaTarget(o *comObject) (c uiaCall, hr hresult) {
	nd, ok := o.impl.(*uiaNode)
	if !ok {
		return c, eNotImpl
	}
	c.o = o
	c.w = nd.rec.Load()
	if c.w != nil {
		c.s = c.w.snap.Load()
	}
	if c.s == nil {
		if nd.root {
			return c, sOK
		}
		return c, uiaEElementNotAvailable
	}
	if nd.root && nd.popup == 0 {
		c.id, c.root = c.s.tree.Root, true
		c.n = c.s.tree.Nodes[c.id]
		return c, sOK
	}
	// An element, or a popup window's root, which serves the popup's
	// top node. Either is gone when its node is, when the node's role
	// changed, or when the node moved to another window's fragment.
	c.id, c.root = nd.id, nd.root
	if nd.root {
		c.id = nd.popup
	}
	c.n = c.s.node(c.id)
	if c.n == nil || c.n.Role != o.key.role || c.s.fragOf(c.id, c.w.hwnd) != o.key.hwnd ||
		c.s.isPopupTop(c.id) != nd.root {
		return c, uiaEElementNotAvailable
	}
	return c, sOK
}

// actionTarget is uiaTarget for a method that queues a request: the
// adapter's closed flag and the record's removed flag come first, then
// the node, then Disabled.
func actionTarget(o *comObject) (uiaCall, hresult) {
	nd, ok := o.impl.(*uiaNode)
	if !ok {
		return uiaCall{}, eNotImpl
	}
	if w := nd.rec.Load(); w == nil || w.ad.closed.Load() || w.removed.Load() {
		return uiaCall{}, uiaEElementNotAvailable
	}
	c, hr := uiaTarget(o)
	if hr != sOK {
		return c, hr
	}
	if c.n == nil {
		return c, uiaEElementNotAvailable
	}
	if c.n.States&Disabled != 0 {
		return c, uiaEElementNotEnabled
	}
	return c, sOK
}

// request queues r for the node, unless the node refuses it; a full
// queue is UIA_E_TIMEOUT. Every request goes through here.
func (c uiaCall) request(r Request) uintptr {
	if !accepts(c.n, r.Kind) {
		return uintptr(uiaEInvalidOperation)
	}
	r.Window, r.Node = c.w.win, c.id
	select {
	case c.w.ad.reqs <- uiaQueued{rec: c.w, r: r}:
		return uintptr(sOK)
	default:
		return uintptr(uiaETimeout)
	}
}

// pattern resolves o for a method of pattern i: the pattern must apply
// to the node now (UIA_E_INVALIDOPERATION otherwise, section 4.2).
func pattern(o *comObject, i ifaceIndex, action bool) (uiaCall, hresult) {
	var c uiaCall
	var hr hresult
	if action {
		c, hr = actionTarget(o)
	} else {
		c, hr = uiaTarget(o)
	}
	if hr != sOK {
		return c, hr
	}
	if c.n == nil {
		return c, uiaEElementNotAvailable
	}
	if !c.s.patternsAt(c.id, c.n).has(i) {
		return c, uiaEInvalidOperation
	}
	return c, sOK
}

func writeI4(a *callArgs, k int, v int32) { *(*int32)(ptrAt(a.out(k))) = v }

func writeBOOL(a *callArgs, k int, b bool) {
	v := int32(0)
	if b {
		v = 1
	}
	writeI4(a, k, v)
}

func writeF64(a *callArgs, k int, f float64) { *(*float64)(ptrAt(a.out(k))) = f }

// give writes o's interface i to out parameter k; o carries the
// reference the out parameter hands on. A nil o leaves NULL.
func give(a *callArgs, k int, o *comObject, i ifaceIndex) {
	if o != nil {
		writeWord(a.out(k), o.ptr(i))
	}
}

func readI4(i ifaceIndex, f func(*Node) int32) func(*comObject, *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, i, false)
		if hr != sOK {
			return uintptr(hr)
		}
		writeI4(a, 0, f(c.n))
		return uintptr(sOK)
	}
}

func readBool(i ifaceIndex, f func(*Node) bool) func(*comObject, *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, i, false)
		if hr != sOK {
			return uintptr(hr)
		}
		writeBOOL(a, 0, f(c.n))
		return uintptr(sOK)
	}
}

func readF64(f func(*Value) float64) func(*comObject, *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, uiRangeValue, false)
		if hr != sOK {
			return uintptr(hr)
		}
		writeF64(a, 0, f(c.n.Value))
		return uintptr(sOK)
	}
}

// --- IRawElementProviderSimple ---

func getPatternProvider(o *comObject, a *callArgs) uintptr {
	zzPatterns.Add(1)
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	i, ok := patternIface(a.i32(0))
	if !ok || c.n == nil || !o.ifaces.has(i) || !c.s.patternsAt(c.id, c.n).has(i) || !o.addRef() {
		return uintptr(sOK) // NULL: not supported now
	}
	give(a, 1, o, i)
	return uintptr(sOK)
}

func getPropertyValue(o *comObject, a *callArgs) uintptr {
	zzProps.Add(1)
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n == nil {
		return uintptr(sOK) // pending root: the host answers
	}
	id := a.i32(0)
	var pv propValue
	if c.id == c.s.tree.Root {
		// The window's own properties come from the host provider;
		// only its name comes from the tree (section 5.2), and
		// IsDialog for a modal dialog window (dialogWindow).
		if id == uiaNamePropertyID && c.n.Name != "" {
			pv = pStr(c.n.Name)
		} else if id == uiaIsDialogPropertyID && dialogWindow(c.n) {
			pv = pBool(true)
		}
	} else {
		focused := c.s.tree.Focus == c.id && c.s.focusActive()
		pv = property(c.n, id, focused, c.w.ad.o.Toolkit)
	}
	switch {
	case zzV == "nofocus" && id == 30008 && c.id == c.s.tree.Root:
		// Another toolkit's window says it does not have the keyboard
		// when an element inside it has it; the host says it does.
		if f := c.s.tree.Focus; f != 0 && f != c.id {
			pv = pBool(false)
		}
	case zzV == "class" && id == 30012 && c.id == c.s.tree.Root:
		pv = pStr(fmt.Sprintf("RaduiWindow%d", os.Getpid()))
	case zzV == "fw" && id == 30024:
		pv = pStr("radui")
	case zzV == "fwwpf" && id == 30024:
		pv = pStr("WPF")
	case zzV == "doc" && id == 30003 && c.n.Role == RoleTerminal:
		pv = pI4(50030)
	case zzV == "textctl" && id == 30003 && c.n.Role == RoleTerminal:
		pv = pI4(50020)
	case zzV == "pid" && id == 30002:
		pv = pI4(int32(os.Getpid()))
	}
	if !setVariant((*variant)(ptrAt(a.out(1))), pv) {
		return uintptr(eOutOfMemory)
	}
	return uintptr(sOK)
}

// --- IRawElementProviderFragment ---

func navigate(o *comObject, a *callArgs) uintptr {
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n == nil {
		return uintptr(sOK)
	}
	root := c.root
	var to uint64
	switch a.i32(0) {
	case navParent:
		if !root {
			to = c.s.parent[c.id]
		}
	case navNextSibling, navPreviousSibling:
		if !root {
			d := 1
			if a.i32(0) == navPreviousSibling {
				d = -1
			}
			to = c.s.sibling(c.id, d)
		}
	case navFirstChild, navLastChild:
		if cs := c.s.fragChildren(c.id); len(cs) > 0 {
			to = cs[0]
			if a.i32(0) == navLastChild {
				to = cs[len(cs)-1]
			}
		}
	default:
		return uintptr(eInvalidArg)
	}
	if to != 0 {
		give(a, 1, c.w.objFor(c.s, to), uiFragment)
	}
	return uintptr(sOK)
}

func boundingRectangle(o *comObject, a *callArgs) uintptr {
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n == nil {
		return uintptr(sOK) // an empty rectangle: the host's applies
	}
	r := c.w.screen(c.s, c.id).toScreen(c.n.Bounds)
	*(*uiaRect)(ptrAt(a.out(0))) = r
	return uintptr(sOK)
}

func setFocus(o *comObject, a *callArgs) uintptr {
	c, hr := actionTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.id == c.s.tree.Root {
		return uintptr(sOK) // UIA focuses the window itself
	}
	if c.n.States&Focusable == 0 {
		return uintptr(uiaEInvalidOperation)
	}
	return c.request(Request{Kind: DoAction, Action: Focus})
}

// --- IRawElementProviderFragmentRoot ---

func elementFromPoint(o *comObject, a *callArgs) uintptr {
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n == nil {
		return uintptr(sOK)
	}
	x, y := a.f64(0), a.f64(1)
	if math.IsNaN(x) || math.IsNaN(y) {
		return uintptr(eInvalidArg)
	}
	lx, ly := c.w.screen(c.s, c.id).fromScreen(x, y)
	if hit := c.s.hit(c.id, lx, ly); hit != 0 && hit != c.id {
		give(a, 2, c.w.objFor(c.s, hit), uiFragment)
	}
	return uintptr(sOK)
}

func getFocus(o *comObject, a *callArgs) uintptr {
	c, hr := uiaTarget(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n == nil {
		return uintptr(sOK)
	}
	f := c.s.tree.Focus
	if f == 0 || f == c.id || c.s.node(f) == nil {
		return uintptr(sOK)
	}
	// A popup's root answers only for its own nodes. The window's root
	// answers also for a node in a popup, where the focus is while a
	// menu is open: the popups never take the keyboard (radgo #36; the
	// real-machine run checks that Narrator follows it, WA4).
	if c.root && c.id != c.s.tree.Root && c.s.frag[f] != o.key.hwnd {
		return uintptr(sOK)
	}
	give(a, 0, c.w.objFor(c.s, f), uiFragment)
	return uintptr(sOK)
}

// --- patterns ---

// click is Invoke and Toggle: DoAction Click (section 6.1).
func click(o *comObject, i ifaceIndex) uintptr {
	c, hr := pattern(o, i, true)
	if hr != sOK {
		return uintptr(hr)
	}
	return c.request(Request{Kind: DoAction, Action: Click})
}

func valueSet(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiValue, true)
	if hr != sOK {
		return uintptr(hr)
	}
	if valueReadOnly(c.n) {
		return uintptr(uiaEElementNotEnabled)
	}
	s, ok := wstrString(a.word(0), maxInUnits)
	if !ok {
		return uintptr(eInvalidArg)
	}
	return c.request(Request{Kind: SetText, Str: s})
}

func valueGet(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiValue, false)
	if hr != sOK {
		return uintptr(hr)
	}
	if c.n.Role == RolePassword {
		return uintptr(uiaENotSupported) // section 4.2: never read a password
	}
	b := newBSTR(textOf(c.n))
	if b == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(0), b)
	return uintptr(sOK)
}

func rangeSet(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiRangeValue, true)
	if hr != sOK {
		return uintptr(hr)
	}
	if rangeReadOnly(c.n) {
		return uintptr(uiaEElementNotEnabled)
	}
	v := a.f64(0)
	if math.IsNaN(v) || v < c.n.Value.Min || v > c.n.Value.Max {
		return uintptr(eInvalidArg)
	}
	return c.request(Request{Kind: SetValue, Number: v})
}

// expandCollapse maps Expand and Collapse onto the node's actions
// (section 4.2): its own Expand or Collapse when offered, else Click
// when the state must flip, else ShowMenu to open a popup.
func expandCollapse(o *comObject, expand bool) uintptr {
	c, hr := pattern(o, uiExpandCollapse, true)
	if hr != sOK {
		return uintptr(hr)
	}
	st := expandState(c.n)
	if st == expandCollapseStateLeafNode {
		return uintptr(uiaEInvalidOperation)
	}
	if expand == (st == expandCollapseStateExpanded) {
		return uintptr(sOK)
	}
	own := Collapse
	if expand {
		own = Expand
	}
	switch {
	case hasAction(c.n, own):
		return c.request(Request{Kind: DoAction, Action: own})
	case hasAction(c.n, Click):
		return c.request(Request{Kind: DoAction, Action: Click})
	case expand && c.n.States&HasPopup != 0 && hasAction(c.n, ShowMenu):
		return c.request(Request{Kind: DoAction, Action: ShowMenu})
	}
	return uintptr(uiaEInvalidOperation)
}

// selectItem is Select (0), AddToSelection (1) and RemoveFromSelection
// (-1): a Click when the state must change and the container allows it.
func selectItem(o *comObject, op int) uintptr {
	c, hr := pattern(o, uiSelectionItem, true)
	if hr != sOK {
		return uintptr(hr)
	}
	sel := isSelected(c.n)
	if op >= 0 && sel || op < 0 && !sel {
		return uintptr(sOK)
	}
	if op != 0 {
		cont := selectionContainer(c.s, c.id)
		if cont == 0 || c.s.tree.Nodes[cont].States&MultiSelect == 0 {
			return uintptr(uiaEInvalidOperation)
		}
	}
	return c.request(Request{Kind: DoAction, Action: Click})
}

func selectionContainerOf(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiSelectionItem, false)
	if hr != sOK {
		return uintptr(hr)
	}
	if cont := selectionContainer(c.s, c.id); cont != 0 {
		give(a, 0, c.w.objFor(c.s, cont), uiSimple)
	}
	return uintptr(sOK)
}

// maxSelectionWalk bounds the nodes GetSelection visits.
const maxSelectionWalk = 1 << 16

func getSelection(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiSelection, false)
	if hr != sOK {
		return uintptr(hr)
	}
	var ids []uint64
	stack := c.s.exposedChildren(c.id)
	for seen := 0; len(stack) > 0 && seen < maxSelectionWalk; seen++ {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := c.s.tree.Nodes[id]
		if n == nil {
			continue
		}
		if isSelected(n) && patternsOf(n).has(uiSelectionItem) && selectionContainer(c.s, id) == c.id {
			ids = append(ids, id)
		}
		if !selectionContainerRole(n.Role) {
			stack = append(stack, c.s.exposedChildren(id)...)
		}
	}
	var objs []*comObject
	for _, id := range ids {
		if e := c.w.objFor(c.s, id); e != nil {
			objs = append(objs, e)
		}
	}
	sa := newUnknownArray(objs)
	for _, e := range objs {
		e.release()
	}
	if sa == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(0), sa)
	return uintptr(sOK)
}
