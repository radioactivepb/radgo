package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Left and Right in the menu of a bar that has left the tree do not
// panic, with or without a layout in between.
func TestMenuBarRemovedWithMenuOpen(t *testing.T) {
	for _, k := range []window.Key{window.KeyRight, window.KeyLeft} {
		mb := NewMenuBar().AddMenu("File", &MenuItem{Label: "New"}).AddMenu("Edit", &MenuItem{Label: "Copy"})
		r, _ := newTestRoot(t, 400, 300, Column(mb))
		press(r, window.KeyF10, 0)
		r.Layout()
		r.SetContent(Column(NewLabel("rebuilt"))) // e.g. language change
		if k == window.KeyRight {
			r.Layout() // the menu stays up over the new content
		}
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("key %d: panic: %v", k, p)
				}
			}()
			press(r, k, 0)
		}()
	}
}

// Opening a list of more than 500 items highlights the item in the
// field, and Enter keeps it.
func TestComboBoxOpenKeepsItemPast500(t *testing.T) {
	items := make([]string, 700)
	for i := range items {
		items[i] = fmt.Sprintf("Zone %03d", i)
	}
	cb := NewComboBox(items, nil)
	cb.SetText("Zone 650")
	r, _ := newTestRoot(t, 400, 600, Column(cb))
	r.SetFocus(cb.Field())
	press(r, window.KeyDown, 0)
	r.Layout()
	press(r, window.KeyEnter, 0)
	if got := cb.Text(); got != "Zone 650" {
		t.Errorf("open + Enter changed the value from %q to %q", "Zone 650", got)
	}
}
