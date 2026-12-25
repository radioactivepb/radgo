package widget

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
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

// A labelled Dropdown, DatePicker or ColorButton says its label and its
// choice.
func TestLabelledChoiceAccess(t *testing.T) {
	d := NewDropdown([]string{"Small", "Large"}, 1, nil)
	d.Label = "Size"
	d2 := NewDropdown([]string{"Red", "Blue"}, 1, nil)
	dp := NewDatePicker(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), nil)
	cbt := NewColorButton(gfx.RGB(0x1a, 0x73, 0xe8), nil)
	cbt.Label = "Ink"
	r, _ := newTestRoot(t, 600, 400, Column(d, Form("Colour", d2, "Due", dp), cbt))
	tr := r.AccessTree("t")
	want := map[string]string{"Size": "Large", "Colour": "Blue", "Due": "Mar 4, 2026", "Ink": "#1a73e8"}
	got := map[string]bool{}
	for _, n := range tr.Nodes {
		if n.Role != a11y.RoleComboBox && n.Role != a11y.RoleButton {
			continue
		}
		all := n.Name + "|" + n.Description
		if n.Text != nil {
			all += "|" + n.Text.Value
		}
		t.Logf("combo box says %q", all)
		for l, v := range want {
			if containsAll(all, l, v) {
				got[l] = true
			}
		}
	}
	for l, v := range want {
		if !got[l] {
			t.Errorf("no combo box says both %q and %q", l, v)
		}
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
