//go:build darwin

package a11y

import (
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

var parentBox = gfx.Rect{W: 300, H: 200}

// These check the mapping onto NSAccessibility without AppKit, so they
// run on any Mac (and need no window or RADUI_E2E).

// An expander's header is a disclosure triangle whose value says
// whether it is open; a button with a popup stays a menu button.
func TestAXDisclosureTriangle(t *testing.T) {
	n := &Node{Role: RoleButton, Name: "More", States: Expandable}
	p := propsOf(n, parentBox)
	if p.role != "AXDisclosureTriangle" || p.valueKind != valNumber || p.num != 0 {
		t.Errorf("collapsed: %+v", p)
	}
	n.States |= Expanded
	if p := propsOf(n, parentBox); p.num != 1 {
		t.Errorf("expanded: %+v", p)
	}
	n.States = HasPopup | Expandable
	if p := propsOf(n, parentBox); p.role != "AXMenuButton" {
		t.Errorf("popup button: %+v", p)
	}
	if p := propsOf(&Node{Role: RoleButton, Name: "OK"}, parentBox); p.role != "AXButton" || p.valueKind != valNone {
		t.Errorf("plain button: %+v", p)
	}
}

// A toast is announced when it appears and when its text changes, not
// on every update.
func TestAXAnnouncement(t *testing.T) {
	n := &Node{Role: RoleAlert, Name: "Saved"}
	p := propsOf(n, parentBox)
	if got := announcement(n, nil, &p); got != "Saved" {
		t.Errorf("new toast announced %q", got)
	}
	if got := announcement(n, &p, &p); got != "" {
		t.Errorf("unchanged toast announced %q", got)
	}
	n2 := &Node{Role: RoleAlert, Name: "Saved twice"}
	p2 := propsOf(n2, parentBox)
	if got := announcement(n2, &p, &p2); got != "Saved twice" {
		t.Errorf("changed toast announced %q", got)
	}
	b := &Node{Role: RoleButton, Name: "OK"}
	pb := propsOf(b, parentBox)
	if got := announcement(b, nil, &pb); got != "" {
		t.Errorf("button announced %q", got)
	}
}
