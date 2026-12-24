package a11y

// RequestKinds is a set of RequestKind values. The zero value is the
// empty set.
//
// Experimental: new in 0.5.
type RequestKinds uint16

// KindsOf returns the set of kinds.
//
// Experimental: new in 0.5.
func KindsOf(kinds ...RequestKind) RequestKinds {
	var s RequestKinds
	for _, k := range kinds {
		s |= 1 << k
	}
	return s
}

// Has reports whether k is in s.
//
// Experimental: new in 0.5.
func (s RequestKinds) Has(k RequestKind) bool { return s&(1<<k) != 0 }

// accepts reports whether node n takes a request of kind k now. Every
// adapter asks it before it answers a client and calls OnRequest, so
// that all platforms refuse the same: what the node refuses itself
// (Node.Refuses) and what its states and role rule out. The adapter
// checks that the node has the text, value, action or scroll state the
// request is about.
func accepts(n *Node, k RequestKind) bool {
	if n == nil || k != DoAction && n.Refuses.Has(k) || n.States&Disabled != 0 {
		return false
	}
	switch k {
	case SetValue:
		return n.Role != RoleProgressBar && n.States&ReadOnly == 0
	case SetText, InsertText, DeleteText:
		return n.States&Editable != 0 && n.States&ReadOnly == 0
	case DoAction, SetSelection, ScrollTo, ScrollBy, ScrollIntoView:
		return true
	}
	return false // a new kind needs a rule
}
