package a11y

import "slices"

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
)

// actionMask returns the action bits of n's element. Expand and Collapse
// set the same bit, so a row that opens or closes keeps its element.
// Only tree items take them this way: an expander's header is a
// disclosure triangle, which VoiceOver presses (Click).
func actionMask(n *Node) uint8 {
	var m uint8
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
			if n.Role == RoleTreeItem {
				m |= axDisclose
			}
		}
	}
	return m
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
