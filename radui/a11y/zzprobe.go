package a11y

// PROBE CODE for a Narrator check, throwaway, never to be merged.
// RADGO_TRY picks one change to what UIA is told:
//
//	sel    a property-changed event for SelectionItem.IsSelected when an
//	       element's selected state changes
//	focus  the focus event again when the focused element becomes selected
//	lct    LocalizedControlType "password box" for a password field
//
// Unset or anything else changes nothing.

import "os"

var zzTry = os.Getenv("RADGO_TRY") // zzprobe

const zzSelectionItemIsSelectedPropertyID = 30079 // zzprobe

// zzSelected is the "sel" variant's property change.
func zzSelected(n, o *Node) propChange {
	return propChange{
		zzTry == "sel" && patternsOf(n).has(uiSelectionItem) && isSelected(n) != isSelected(o),
		zzSelectionItemIsSelectedPropertyID, pBool(isSelected(n)),
	}
}

// zzRefocus reports whether the "focus" variant raises the focus event
// again: the focus stayed on a node that just became selected.
func zzRefocus(old, s *uiaSnap) bool {
	f := s.tree.Focus
	if zzTry != "focus" || f == 0 || f != old.tree.Focus {
		return false
	}
	n, o := s.node(f), old.node(f)
	// A new role raises the focus event anyway.
	return n != nil && o != nil && n.Role == o.Role && patternsOf(n).has(uiSelectionItem) && isSelected(n) && !isSelected(o)
}
