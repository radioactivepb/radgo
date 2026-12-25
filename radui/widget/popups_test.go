package widget

import (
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
