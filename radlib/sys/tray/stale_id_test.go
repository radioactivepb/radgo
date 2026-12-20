//go:build linux

package tray

import "testing"

// TestStaleMenuID: dbusmenu ids name items. A host that still shows
// the layout from before a SetMenu (the menu is open, or its click was
// already on the bus) sends the id it was given for the item the user
// chose. SetMenu numbers the new items from 1 again, so that id now names
// another item and its OnClick runs instead.
func TestStaleMenuID(t *testing.T) {
	var ran string
	open := &MenuItem{Label: "Open", OnClick: func() { ran = "Open" }}
	del := &MenuItem{Label: "Delete everything", OnClick: func() { ran = "Delete everything" }}
	tr := &Tray{}
	tr.buildMenu([]*MenuItem{open, del}) // as New does
	var openID int32
	for id, n := range tr.nodes {
		if n.item.Label == "Open" {
			openID = id
		}
	}
	tr.buildMenu([]*MenuItem{del}) // as SetMenu does: the app dropped "Open"
	err := tr.click(openID)        // the host's click on "Open", sent before it saw LayoutUpdated
	if ran != "" {
		t.Fatalf("a click on the old menu's %q (id %d) ran %q after SetMenu; err=%v", "Open", openID, ran, err)
	}
}
