package widget

import "testing"

// #329: an Action's ToolButton that overflows a Toolbar becomes the
// action's own menu item: check mark, shortcut, and it follows the
// action.
func TestToolbarOverflowAction329(t *testing.T) {
	wrap := NewAction("view.wrap", "Word Wrap", nil)
	wrap.SetCheckable(true)
	wrap.SetChecked(true)
	wrap.SetShortcuts("Alt+Z")
	var ws []Widget
	for i := 0; i < 8; i++ {
		ws = append(ws, NewButton("Some button", nil))
	}
	ws = append(ws, wrap.ToolButton())
	tb := NewToolbar(ws...)
	tb.SetOverflow(true)
	r, _ := newTestRoot(t, 200, 60, Column(tb, NewSpacer()))
	r.Layout()
	find := func() *MenuItem {
		for _, x := range tb.overflowMenu() {
			if x.Label == "Word Wrap" {
				return x
			}
		}
		return nil
	}
	it := find()
	if it == nil {
		t.Fatal("action not overflowed")
	}
	if it.Checked == nil || !*it.Checked {
		t.Fatalf("overflow item for a checked action: Checked=%v", it.Checked)
	}
	if it.Shortcut != "Alt+Z" {
		t.Fatal("overflow item shows no shortcut")
	}
	wrap.SetChecked(false)
	wrap.SetEnabled(false)
	it.syncAction()
	if *it.Checked || !it.Disabled {
		t.Fatalf("overflow item does not follow the action: checked %v disabled %v", *it.Checked, it.Disabled)
	}
	// A plain button still becomes a plain entry.
	if p := tb.overflowMenu(); len(p) < 2 || p[0].act != nil || p[0].Label != "Some button" {
		t.Fatalf("plain button item: %+v", p[0])
	}
}
