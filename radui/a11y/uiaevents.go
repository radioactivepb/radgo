package a11y

// UIA events for the differences between two snapshots of a window
// (UIA_DESIGN.md section 7). No build tag; tested with the fake UIA.
//
// Update computes the records under the adapter mutex (making element
// objects as needed, each record holding a reference on its object) and
// the adapter thread raises them with no lock held, then drops the
// references. The comparison is the UIA side of the Linux adapter's
// diff: the same changes, mapped to UIA's events. It is written for UIA
// rather than shared with atspi_linux.go, because the two differ in
// what they compare (UIA sees exposed children with RoleNone flattened,
// and raises property events only for elements a client has seen).

import (
	"math"
	"slices"
)

type evKind uint8

const (
	evAutomation  evKind = iota // UiaRaiseAutomationEvent(o, id)
	evProperty                  // UiaRaiseAutomationPropertyChangedEvent(o, id, empty, val)
	evStructure                 // UiaRaiseStructureChangedEvent(o, id, rid)
	evNotify                    // UiaRaiseNotificationEvent(o, text), or LiveRegionChanged
	evDescription               // UiaRaiseNotificationEvent(o, text), of a new Description
)

// uiaEv is one event record. o carries a reference that raiseAll drops.
type uiaEv struct {
	kind evKind
	o    *comObject
	id   int32
	val  propValue
	rid  []int32
	text string
}

// maxSelectionEvents is the most selection-item events one container
// gets per update before they become one Invalidated (section 7).
const maxSelectionEvents = 20

// alertActivity is the activity ID of an alert's notification.
const alertActivity = "radui.alert"

// events compares old with s for window w and returns the records to
// raise. first is true for the window's first tree (or a new root): the
// whole window is then announced as invalidated. Runs under w.ad.mu.
func (ad *uiaAdapter) events(w *uiaWin, old, s *uiaSnap, first bool) []uiaEv {
	var evs []uiaEv
	add := func(kind evKind, o *comObject, id int32) *uiaEv {
		if o == nil {
			return nil
		}
		evs = append(evs, uiaEv{kind: kind, o: o, id: id})
		return &evs[len(evs)-1]
	}
	// obj gets an object for id with a reference for its record (we
	// hold ad.mu).
	obj := func(id uint64) *comObject { return ad.objLocked(w, s, id) }
	cached := func(id uint64, r Role) *comObject {
		if w.elems == nil {
			return nil
		}
		h := s.fragOf(id, w.hwnd)
		if h != w.hwnd && s.pops[h].top == id {
			// A popup's top node: its root, when it serves that role.
			if o := w.popRoots[h]; o != nil && o.key.role == r && o.addRef() {
				return o
			}
			return nil
		}
		o := w.elems[elemKey{hwnd: h, id: id, role: r}]
		if o == nil || !o.addRef() {
			return nil
		}
		return o
	}
	// focus raises the focus event last, when the focus moved to
	// another node or its node changed role (a new object).
	focus := func() {
		f := s.tree.Focus
		if f == 0 || f == s.tree.Root || s.node(f) == nil {
			return
		}
		if !first && old != nil && old.tree.Focus == f {
			if on := old.node(f); on != nil && on.Role == s.tree.Nodes[f].Role {
				return
			}
		}
		add(evAutomation, obj(f), uiaAutomationFocusChangedEventID)
	}
	if first || old == nil {
		add(evStructure, obj(s.tree.Root), structureChangeChildrenInvalidated)
		focus()
		return evs
	}

	var ids []uint64
	incremental := s.tree.Prev != nil && s.tree.Prev == old.tree
	if incremental {
		ids = append(slices.Clone(s.tree.Changed), s.tree.Removed...)
	} else {
		for id, n := range s.tree.Nodes {
			if old.tree.Nodes[id] != n {
				ids = append(ids, id)
			}
		}
		for id := range old.tree.Nodes {
			if s.tree.Nodes[id] == nil {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	invalid := map[uint64]bool{} // parents whose children are invalidated
	type selEv struct {
		item uint64
		id   int32
	}
	sel := map[uint64][]selEv{} // container -> events
	for _, id := range ids {
		n, o := s.tree.Nodes[id], old.tree.Nodes[id]
		if n == o {
			continue
		}
		// Nodes that appear and disappear.
		if o == nil || old.node(id) == nil {
			if s.node(id) != nil {
				switch {
				case n.Role == RoleAlert && n.States&Offscreen == 0:
					if e := add(evNotify, obj(id), 0); e != nil {
						e.text = n.Name
					}
				case n.Role == RoleTooltip:
					add(evAutomation, obj(id), uiaToolTipOpenedEventID)
				case n.Role == RoleMenu:
					add(evAutomation, obj(id), uiaMenuOpenedEventID)
				}
			}
		}
		if n == nil || s.node(id) == nil {
			if o != nil && o.Role == RoleMenu && old.node(id) != nil {
				add(evAutomation, obj(s.tree.Root), uiaMenuClosedEventID)
			}
		}
		if n == nil || o == nil {
			continue
		}
		if n.Role == RoleNone || o.Role == RoleNone {
			// A flattened node's children belong to its exposed parent.
			if p, ok := s.parent[firstExposed(s, n)]; ok {
				invalid[p] = true
			} else if p, ok := old.parent[firstExposed(old, o)]; ok && s.node(p) != nil {
				invalid[p] = true
			}
			if n.Role == RoleNone && o.Role == RoleNone {
				continue
			}
		}
		if s.node(id) == nil {
			continue
		}
		if n.Role != o.Role {
			// A removed and an added child: invalidated under the parent.
			if p, ok := s.parent[id]; ok {
				invalid[p] = true
			}
			continue
		}
		// Children.
		if oc, nc := old.exposedChildren(id), s.exposedChildren(id); !slices.Equal(oc, nc) {
			var added, removed []uint64
			for _, c := range nc {
				if !slices.Contains(oc, c) {
					added = append(added, c)
				}
			}
			for _, c := range oc {
				if !slices.Contains(nc, c) {
					removed = append(removed, c)
				}
			}
			switch {
			case len(added) == 1 && len(removed) == 0 && !invalid[id]:
				add(evStructure, obj(added[0]), structureChangeChildAdded)
			case len(removed) == 1 && len(added) == 0 && !invalid[id]:
				if on := old.tree.Nodes[removed[0]]; on != nil {
					if e := add(evStructure, obj(id), structureChangeChildRemoved); e != nil {
						e.rid = elemRuntimeID(removed[0], on.Role)
					}
				}
			default:
				invalid[id] = true
			}
		}
		// Selection.
		if isSelected(n) != isSelected(o) && patternsOf(n).has(uiSelectionItem) {
			c := selectionContainer(s, id)
			multi := c != 0 && s.tree.Nodes[c].States&MultiSelect != 0
			switch {
			case isSelected(n) && multi:
				sel[c] = append(sel[c], selEv{id, uiaSelectionItemElementAddedToSelectionEventID})
			case isSelected(n):
				sel[c] = append(sel[c], selEv{id, uiaSelectionItemElementSelectedEventID})
			case multi:
				sel[c] = append(sel[c], selEv{id, uiaSelectionItemElementRemovedFromSelectionEventID})
			}
		}
		// IsDialog on the root, which the elements cache does not hold:
		// the Modal state makes a window root a dialog window.
		if id == s.tree.Root && dialogWindow(n) != dialogWindow(o) && w.root != nil && w.root.addRef() {
			evs = append(evs, uiaEv{kind: evProperty, o: w.root, id: uiaIsDialogPropertyID, val: pBool(dialogWindow(n))})
		}
		// Properties, for elements a client has seen.
		e := cached(id, n.Role)
		if e == nil {
			continue
		}
		props := []propChange{
			{uiaName(n) != uiaName(o), uiaNamePropertyID, pStr(uiaName(n))},
			{uiaHelp(n) != uiaHelp(o), uiaHelpTextPropertyID, pStr(uiaHelp(n))},
			{n.States&Disabled != o.States&Disabled, uiaIsEnabledPropertyID, pBool(n.States&Disabled == 0)},
			{n.States&Offscreen != o.States&Offscreen, uiaIsOffscreenPropertyID, pBool(n.States&Offscreen != 0)},
			{n.States&Invalid != o.States&Invalid, uiaIsDataValidForFormPropertyID, pBool(n.States&Invalid == 0)},
			{n.States&Busy != o.States&Busy, uiaAriaPropertiesPropertyID, pStr(ariaProperties(n))},
			{patternsOf(n).has(uiToggle) && toggleState(n) != toggleState(o), uiaToggleToggleStatePropertyID, pI4(toggleState(n))},
			{patternsOf(n).has(uiExpandCollapse) && expandState(n) != expandState(o), uiaExpandCollapseExpandCollapseStatePropertyID, pI4(expandState(n))},
			{n.Value != nil && o.Value != nil && !n.Value.Quiet && !sameFloat(n.Value.Now, o.Value.Now), uiaRangeValueValuePropertyID, propNow(n.Value)},
			{n.Text != nil && o.Text != nil && n.Text.Value != o.Text.Value && n.Role != RolePassword && patternsOf(n).has(uiValue), uiaValueValuePropertyID, pStr(eventText(textOf(n)))},
		}
		if pos, size, ok := placeInList(n); ok {
			was, wasSize, _ := placeInList(o)
			props = append(props,
				propChange{pos != was, uiaPositionInSetPropertyID, pI4(count32(pos))},
				propChange{size != wasSize, uiaSizeOfSetPropertyID, pI4(count32(size))})
		}
		if n.Role == RoleSlider && n.Value != nil && o.Value != nil && !n.Value.Quiet && patternsOf(n).has(uiValue) {
			props = append(props, propChange{n.Value.Text != o.Value.Text, uiaValueValuePropertyID, pStr(n.Value.Text)})
		}
		h, v := axes(n.Scroll)
		oh, ov := axes(o.Scroll)
		if n.Scroll != nil && o.Scroll != nil {
			for _, ax := range []struct {
				now, was            scrollAxis
				percent, scrollable int32
			}{
				{h, oh, uiaScrollHorizontalScrollPercentPropertyID, uiaScrollHorizontallyScrollablePropertyID},
				{v, ov, uiaScrollVerticalScrollPercentPropertyID, uiaScrollVerticallyScrollablePropertyID},
			} {
				p, can := ax.now.percent(), ax.now.can()
				props = append(props,
					propChange{p != ax.was.percent(), ax.percent, pR8(p)},
					propChange{can != ax.was.can(), ax.scrollable, pBool(can)})
			}
		}
		if n.Grid != nil && o.Grid != nil {
			props = append(props,
				propChange{count32(n.Grid.Rows) != count32(o.Grid.Rows), uiaGridRowCountPropertyID, pI4(count32(n.Grid.Rows))},
				propChange{count32(n.Grid.Cols) != count32(o.Grid.Cols), uiaGridColumnCountPropertyID, pI4(count32(n.Grid.Cols))})
		}
		for _, p := range props {
			if p.changed && e.addRef() {
				evs = append(evs, uiaEv{kind: evProperty, o: e, id: p.id, val: p.val})
			}
		}
		if n.Text != nil && o.Text != nil && n.Role != RolePassword {
			if (n.Text.Value != o.Text.Value || !slices.Equal(n.Text.Runs, o.Text.Runs)) && e.addRef() {
				evs = append(evs, uiaEv{kind: evAutomation, o: e, id: uiaTextTextChangedEventID})
			}
			if (n.Text.Caret != o.Text.Caret || n.Text.SelStart != o.Text.SelStart || n.Text.SelEnd != o.Text.SelEnd) && e.addRef() {
				evs = append(evs, uiaEv{kind: evAutomation, o: e, id: uiaTextTextSelectionChangedEventID})
			}
		}
		// Narrator says nothing of a new HelpText. A row's is in its new
		// Name, which it does read, and a text field's waits for the
		// typing (fieldNews).
		if id == s.tree.Focus && old.tree.Focus == id && activeWindow(s.tree) && n.Description != o.Description &&
			n.Description != "" && n.Name == o.Name && !describedRow(n) && !saysNews(n) && e.addRef() {
			evs = append(evs, uiaEv{kind: evDescription, o: e, text: n.Description})
		}
		e.decRef() // the cache still holds one: never the last
	}
	for _, c := range sortedKeys(sel) {
		es := sel[c]
		if len(es) > maxSelectionEvents {
			add(evAutomation, obj(c), uiaSelectionInvalidatedEventID)
			continue
		}
		for _, se := range es {
			add(evAutomation, obj(se.item), se.id)
		}
	}
	for _, p := range sortedKeys(invalid) {
		if s.node(p) != nil {
			add(evStructure, obj(p), structureChangeChildrenInvalidated)
		}
	}
	if len(evs) > maxEventsPerUpdate {
		releaseEvents(evs)
		evs = nil
		add(evStructure, obj(s.tree.Root), structureChangeChildrenInvalidated)
	}
	focus()
	return evs
}

// propChange is one property that may have changed.
type propChange struct {
	changed bool
	id      int32
	val     propValue
}

// firstExposed is id itself, for walking up from a node to its exposed
// parent: RoleNone nodes have no parent entry of their own, so look for
// any exposed child's parent instead.
func firstExposed(s *uiaSnap, n *Node) uint64 {
	if n.Role != RoleNone {
		return n.ID
	}
	for _, c := range s.exposedChildren(n.ID) {
		return c
	}
	return 0
}

// selectionContainer is the nearest exposed ancestor of id that serves
// Selection, or 0.
func selectionContainer(s *uiaSnap, id uint64) uint64 {
	for depth := 0; depth < maxDepth; depth++ {
		p, ok := s.parent[id]
		if !ok {
			return 0
		}
		if n := s.tree.Nodes[p]; n != nil && selectionContainerRole(n.Role) {
			return p
		}
		id = p
	}
	return 0
}

func sortedKeys[V any](m map[uint64]V) []uint64 {
	ks := make([]uint64, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

func sameFloat(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }

func propNow(v *Value) propValue {
	if v == nil {
		return propValue{}
	}
	return pR8(v.Now)
}

// textOf is the value IValueProvider reports for n.
func textOf(n *Node) string {
	if n.Text == nil {
		return ""
	}
	return n.Text.Value
}

// elemRuntimeID is the runtime ID of the element of node id with role r
// (section 4.1), as newElement freezes it.
func elemRuntimeID(id uint64, r Role) []int32 {
	return []int32{uiaAppendRuntimeID, int32(uint32(id >> 32)), int32(uint32(id)), int32(r)}
}

// objLocked is objFor with ad.mu already held.
func (ad *uiaAdapter) objLocked(w *uiaWin, s *uiaSnap, id uint64) *comObject {
	if id == s.tree.Root {
		if w.root == nil || !w.root.addRef() {
			return nil
		}
		return w.root
	}
	// A node in a popup window (radgo #36): the popup's top node is
	// served by the popup's root, the rest by elements under it.
	root, hwnd := w.root, w.hwnd
	if h := s.frag[id]; h != 0 {
		root, hwnd = w.popRoots[h], h
		if root != nil && s.pops[h].top == id {
			if !root.addRef() {
				return nil
			}
			return root
		}
	}
	n := s.node(id)
	if n == nil || w.elems == nil || root == nil {
		return nil
	}
	k := elemKey{hwnd: hwnd, id: id, role: n.Role}
	o := w.elems[k]
	if o == nil {
		nd := &uiaNode{id: id}
		nd.rec.Store(w)
		if o = newElement(k, root, nd); o == nil {
			return nil
		}
		w.elems[k] = o
	}
	if !o.addRef() {
		return nil
	}
	return o
}

// releaseEvents drops the references of records that will not be raised.
// It runs under ad.mu, so it may not release: the records' references
// are handed to the adapter thread instead by raiseAll's caller; here
// only the count goes back down, which cannot reach zero because the
// cache (or the record) still holds one.
func releaseEvents(evs []uiaEv) {
	for _, e := range evs {
		e.o.decRef()
	}
}

// raiseAll raises the records in order and drops their references. It
// runs on the adapter thread with no lock held. Results are ignored: a
// failed event is not retried.
func raiseAll(evs []uiaEv) {
	for _, e := range evs {
		switch e.kind {
		case evAutomation:
			raiseEvent(e.o, e.id)
		case evProperty:
			raiseProperty(e.o, e.id, e.val)
		case evStructure:
			raiseStructureChanged(e.o, e.id, e.rid)
		case evNotify:
			if raiseNotification(e.o, e.text) != sOK {
				raiseEvent(e.o, uiaLiveRegionChangedEventID)
			}
		case evDescription:
			raiseDescription(e.o, e.text)
		}
		e.o.release()
	}
}
