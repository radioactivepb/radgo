//go:build linux

package tray

import "testing"

// TestStaleMenuID: dbusmenu ids name items. A host that still shows
// the layout from before a SetMenu (the menu is open, or its click was
// already on the bus) sends the id it was given for the item the user
// chose. That runs that item (#390), and no other one (#339).
func TestStaleMenuID(t *testing.T) {
	var ran string
	open := &MenuItem{Label: "Open", OnClick: func() { ran = "Open" }}
	del := &MenuItem{Label: "Delete everything", OnClick: func() { ran = "Delete everything" }}
	tr := &Tray{}
	tr.showTree(tr.newTree([]*MenuItem{open, del})) // as New does
	var openID int32
	for id, n := range tr.nodes {
		if n.item.Label == "Open" {
			openID = id
		}
	}
	tr.showTree(tr.newTree([]*MenuItem{del})) // as SetMenu does: the app dropped "Open"
	err := tr.click(openID)                   // the host's click on "Open", sent before it saw LayoutUpdated
	if ran != "Open" || err != nil {
		t.Fatalf("a click on the old menu's %q (id %d) ran %q after SetMenu; err=%v", "Open", openID, ran, err)
	}
	if tr.nodes[openID] != nil {
		t.Error("the replaced item is still in the layout")
	}
	// It is forgotten after enough further menus, and finds nothing then.
	for range replacedKept {
		tr.showTree(tr.newTree([]*MenuItem{del}))
	}
	ran = ""
	if err := tr.click(openID); err == nil || ran != "" {
		t.Errorf("after %d menus: ran %q, err=%v", replacedKept+1, ran, err)
	}
}
