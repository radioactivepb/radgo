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
// panic, also before the next layout closes it.
func TestMenuBarRemovedWithMenuOpen(t *testing.T) {
	for _, k := range []window.Key{window.KeyRight, window.KeyLeft} {
		mb := NewMenuBar().AddMenu("File", &MenuItem{Label: "New"}).AddMenu("Edit", &MenuItem{Label: "Copy"})
		r, _ := newTestRoot(t, 400, 300, Column(mb))
		press(r, window.KeyF10, 0)
		r.Layout()
		r.SetContent(Column(NewLabel("rebuilt"))) // e.g. language change
		if k == window.KeyRight {
			r.Layout() // closes the menu; without it the key still reaches it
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

// A click on a toast's button leaves the keyboard where it was.
func TestToastClickKeepsFocus(t *testing.T) {
	f := NewTextField("")
	r, _ := newTestRoot(t, 600, 400, Column(f))
	r.SetFocus(f)
	r.ShowToast(Toast{Text: "Note deleted", Action: "Undo", Duration: -1})
	r.Layout()
	var btn *Button
	Walk(r.toasts, func(w Widget) bool {
		if b, ok := w.(*Button); ok && b.Text() == "Undo" {
			btn = b
		}
		return true
	})
	br := btn.WindowRect()
	click(r, br.X+br.W/2, br.Y+br.H/2)
	typeText(r, "abc")
	if f.Text() != "abc" {
		t.Errorf("after Undo, typing gives %q (focus=%T)", f.Text(), r.Focus())
	}
}

// Characters typed into a field run no menu or action shortcut; with the
// keyboard elsewhere, or in a read-only field, they do.
func TestTypingRunsNoPlainShortcut(t *testing.T) {
	var ran []string
	mb := NewMenuBar().AddMenu("File",
		&MenuItem{Label: "New", Shortcut: "N", Action: func() { ran = append(ran, "New") }},
		&MenuItem{Label: "Play", Shortcut: "Space", Action: func() { ran = append(ran, "Play") }},
	)
	f := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(mb, f))
	r.SetFocus(f)
	for _, c := range []struct {
		k window.Key
		s string
	}{{window.KeyN, "n"}, {window.KeySpace, " "}} {
		r.Handle(window.KeyEvent{Key: c.k, Pressed: true})
		r.Handle(window.TextEvent{Text: c.s})
		r.Handle(window.KeyEvent{Key: c.k})
	}
	if len(ran) != 0 {
		t.Errorf("typing %q in a field ran %v", f.Text(), ran)
	}
	act := NewAction("t.mute", "Mute", func() { ran = append(ran, "Mute") })
	act.SetShortcuts("Shift+M")
	r.AddActions(act)
	stroke := func(k window.Key, mods window.Mods, s string) {
		r.Handle(window.KeyEvent{Key: k, Mods: mods, Pressed: true})
		r.Handle(window.TextEvent{Text: s})
		r.Handle(window.KeyEvent{Key: k, Mods: mods})
	}
	stroke(window.KeyM, window.ModShift, "M")
	if len(ran) != 0 || f.Text() != "n M" {
		t.Errorf("typing in a field ran %v, text %q", ran, f.Text())
	}
	f.SetReadOnly(true)
	stroke(window.KeyN, 0, "n")
	r.SetFocus(nil)
	stroke(window.KeySpace, 0, " ")
	stroke(window.KeyM, window.ModShift, "M")
	if got := strings.Join(ran, " "); got != "New Play Mute" {
		t.Errorf("outside a field to type in ran %q", got)
	}
}

// A context menu, a popover and a button's menu close when their owner
// leaves the tree or is hidden.
func TestPopupClosesWithItsOwner(t *testing.T) {
	t.Run("contextmenu", func(t *testing.T) {
		f := NewTextField("")
		col := Column(f)
		r, _ := newTestRoot(t, 400, 300, col)
		r.SetFocus(f)
		press(r, window.KeyMenu, 0)
		r.Layout()
		col.SetChildren()
		r.Layout()
		if len(r.layers) != 0 {
			t.Errorf("menu of a removed widget still shows")
		}
	})
	t.Run("popover", func(t *testing.T) {
		d := NewDatePicker(time.Time{}, nil)
		col := Column(d)
		r, _ := newTestRoot(t, 400, 400, col)
		d.Open()
		r.Layout()
		col.SetChildren()
		r.Layout()
		if len(r.layers) != 0 {
			t.Errorf("calendar of a removed date picker still shows")
		}
	})
	t.Run("hidden", func(t *testing.T) {
		d := NewDatePicker(time.Time{}, nil)
		col := Column(d)
		r, _ := newTestRoot(t, 400, 400, col)
		d.Open()
		r.Layout()
		col.SetHidden(true)
		r.Layout()
		if len(r.layers) != 0 || d.IsOpen() {
			t.Errorf("calendar of a hidden date picker still shows")
		}
	})
	t.Run("menubutton", func(t *testing.T) {
		b := NewMenuButton("New", &MenuItem{Label: "Doc"})
		col := Column(b)
		r, _ := newTestRoot(t, 400, 300, col)
		b.OpenMenu()
		r.Layout()
		col.SetChildren()
		r.Layout()
		if len(r.layers) != 0 {
			t.Errorf("menu of a removed MenuButton still shows")
		}
	})
}

// A toast shown during a dialog is above it, also with an older one up.
func TestNewToastAboveModalDialog(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel("x"))
	r.ShowToast(Toast{Text: "Old", Duration: -1})
	r.Alert("Save", "Saving", nil)
	r.Layout()
	retried := false
	r.ShowToast(Toast{Text: "Could not save", Action: "Retry", OnAction: func() { retried = true }, Duration: -1})
	r.Layout()
	var btn *Button
	Walk(r.toasts, func(w Widget) bool {
		if b, ok := w.(*Button); ok && b.Text() == "Retry" {
			btn = b
		}
		return true
	})
	br := btn.WindowRect()
	click(r, br.X+br.W/2, br.Y+br.H/2)
	if !retried {
		t.Errorf("Retry on the new toast cannot be clicked; top layer is %T", r.layers[len(r.layers)-1].Widget)
	}
}

// The list takes the rows that fit beside the field.
func TestSuggestionListLeavesFieldVisible(t *testing.T) {
	items := make([]string, 20)
	for i := range items {
		items[i] = fmt.Sprintf("Item %02d", i)
	}
	cb := NewComboBox(items, nil)
	cb.Margin.Top = 180
	r, _ := newTestRoot(t, 500, 400, Column(cb))
	r.SetFocus(cb.Field())
	cb.Open()
	r.Layout()
	fr, lr := cb.Field().boxRect(), cb.Field().sug.pop.WindowRect()
	if lr.Y < fr.Y+fr.H && fr.Y < lr.Y+lr.H {
		t.Errorf("list %v covers the field %v", lr, fr)
	}
}

// In a low window the list scrolls, and the highlighted row is shown.
func TestSuggestionListHighlightStaysInWindow(t *testing.T) {
	items := make([]string, 20)
	for i := range items {
		items[i] = fmt.Sprintf("Item %02d", i)
	}
	cb := NewComboBox(items, nil)
	r, _ := newTestRoot(t, 500, 180, Column(cb))
	r.SetFocus(cb.Field())
	cb.Open()
	r.Layout()
	for i := 0; i < 8; i++ {
		press(r, window.KeyDown, 0)
	}
	r.Layout()
	s := &cb.Field().sug
	shown := func() {
		t.Helper()
		y := s.pop.WindowRect().Y + suggestPad + float64(s.sel-s.top)*s.pop.rowH()
		if s.sel < s.top || y+s.pop.rowH() > 180 {
			t.Errorf("highlighted row %d is drawn at y=%v in a 180 high window", s.sel, y)
		}
	}
	shown()
	// Opening again finds the item in the field.
	press(r, window.KeyEnter, 0)
	cb.Open()
	r.Layout()
	if s.sel != 7 {
		t.Fatalf("highlight %d, want 7", s.sel)
	}
	shown()
}

// A dialog from elsewhere closes an open popover; one that a button in
// the popover opens goes above it.
func TestModalDialogDismissesPopover(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	r.NativePopups = true
	d := NewDatePicker(time.Time{}, nil)
	r.SetContent(Column(d))
	r.Frame()
	d.Open()
	r.Frame()
	r.Alert("Session expired", "Sign in again.", nil)
	r.Frame()
	if d.IsOpen() {
		t.Errorf("popover (native=%v) still open over a modal dialog", r.layers[0].native)
	}
	for _, native := range []bool{false, true} {
		r, _, _ := newPopupRoot(t)
		r.NativePopups = native
		var ask *Button
		ask = NewButton("Delete", func() { r.Confirm("Delete?", "Really?", "", "", nil) })
		open := NewButton("More", nil)
		r.SetContent(Column(open))
		r.Frame()
		open.ShowPopover(Column(ask), window.PopupBelow, nil)
		r.Frame()
		r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true})
		r.Handle(window.KeyEvent{Key: window.KeyEnter})
		r.Frame()
		if len(r.layers) != 2 || r.layers[0].native || !r.layers[1].Modal {
			t.Errorf("native=%v: the popover the dialog came from: %d layers, want it inside the window below the dialog", native, len(r.layers))
		}
	}
}

// A click on a disabled row or the scroll bar leaves the keyboard in the
// palette's field.
func TestCommandPaletteClickKeepsFocus(t *testing.T) {
	var cmds []Command
	for i := 0; i < 40; i++ {
		cmds = append(cmds, Command{Title: fmt.Sprintf("Cmd %d", i), Disabled: i == 1})
	}
	for _, where := range []string{"disabled row", "scroll bar"} {
		p := NewCommandPalette(cmds)
		r, _ := newTestRoot(t, 600, 500, NewLabel("x"))
		r.ShowCommandPalette(p)
		r.Layout()
		lr := p.list.WindowRect()
		at := gfx.Point{X: lr.X + 10, Y: lr.Y + p.list.rowH()*1.5}
		if where == "scroll bar" {
			at = gfx.Point{X: lr.X + lr.W - 3, Y: lr.Y + lr.H - 20}
		}
		click(r, at.X, at.Y)
		typeText(r, "7")
		if p.Query() != "7" {
			t.Errorf("after a click on the %s, typing gives query %q (focus=%T)", where, p.Query(), r.Focus())
		}
	}
}

// Enter still clicks Default after a click on the dialog's panel.
func TestDialogBackgroundClickKeepsFocus(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel("x"))
	ok := false
	d := r.Alert("Title", "Message", func() { ok = true })
	r.Layout()
	wr := d.WindowRect()
	click(r, wr.X+5, wr.Y+5)
	press(r, window.KeyEnter, 0)
	if !ok {
		t.Errorf("Enter does not click Default (focus=%T)", r.Focus())
	}
}

// A toast with Content is announced with its text.
func TestToastContentHasAccessName(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel("x"))
	r.ShowToast(Toast{Content: NewLabel("Upload finished"), Duration: -1})
	r.Layout()
	for _, n := range r.AccessTree("t").Nodes {
		if n.Role == a11y.RoleAlert && n.Name == "" {
			t.Errorf("alert has no name; Windows and macOS announce nothing")
		}
	}
}

// A screen reader's click on an open Dropdown opens no second menu.
func TestDropdownAccessClickWhileOpen(t *testing.T) {
	d := NewDropdown([]string{"a", "b"}, 0, nil)
	r, _ := newTestRoot(t, 400, 300, Column(d))
	r.SetFocus(d)
	press(r, window.KeyEnter, 0)
	r.Layout()
	d.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click})
	r.Layout()
	if len(r.layers) != 1 {
		t.Errorf("%d menus open", len(r.layers))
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

// A click beside a narrow toast in a stack goes to what is below.
func TestToastStackGapPassesClick(t *testing.T) {
	clicked := false
	under := NewButton("under", func() { clicked = true })
	under.Grow = 1
	r, _ := newTestRoot(t, 600, 400, Column(under))
	r.ShowToast(Toast{Text: "A long message that makes this toast card much wider than the other one", Duration: -1})
	r.ShowToast(Toast{Text: "ok", Duration: -1})
	r.Layout()
	narrow := r.toasts.Children()[1].WidgetBase().WindowRect()
	click(r, r.toasts.WindowRect().X+3, narrow.Y+narrow.H/2)
	if !clicked {
		t.Errorf("the click did not reach the button below the toasts")
	}
}

// A password field never calls Suggest.
func TestPasswordFieldDoesNotSuggest(t *testing.T) {
	f := NewPasswordField("")
	var got []string
	f.Suggest = func(s string, _ int) []Suggestion {
		got = append(got, s)
		return []Suggestion{{Text: s + "x"}}
	}
	r, _ := newTestRoot(t, 400, 300, Column(f))
	r.SetFocus(f)
	typeText(r, "secret")
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, window.ModAlt)
	if len(got) != 0 || len(r.layers) != 0 {
		t.Errorf("Suggest got %q, %d layers", got, len(r.layers))
	}
}

// Nil entries in a menu are left out, submenus included.
func TestMenuSkipsNilItems(t *testing.T) {
	ran := false
	r, _ := newTestRoot(t, 400, 300, NewLabel("x"))
	r.PopupMenu([]*MenuItem{nil, {Label: "a", Submenu: []*MenuItem{nil, {Label: "b", Action: func() { ran = true }}}}, {Label: "c", Submenu: []*MenuItem{nil}}}, gfx.Point{}, nil)
	r.Layout()
	press(r, window.KeyDown, 0)
	press(r, window.KeyRight, 0)
	r.Layout()
	press(r, window.KeyEnter, 0)
	if !ran {
		t.Errorf("the item in the submenu did not run")
	}
}

// Text that is no colour leaves a ColorPicker's field with the keyboard,
// and is gone when a ColorButton opens its picker again.
func TestColorPickerDropsJunkHex(t *testing.T) {
	p := NewColorPicker(gfx.RGB(0x1a, 0x73, 0xe8), nil)
	other := NewTextField("")
	r, _ := newTestRoot(t, 500, 600, Column(p, other))
	r.SetFocus(p.field)
	p.field.Select(0, len(p.field.Text()))
	typeText(r, "zz")
	r.SetFocus(other)
	if got := p.field.Text(); got != "#1a73e8" {
		t.Errorf("field shows %q", got)
	}
}

// The command palette highlights the best match that can run.
func TestCommandPaletteSkipsDisabledBestMatch(t *testing.T) {
	ran := ""
	p := NewCommandPalette([]Command{
		{Title: "Save", Disabled: true},
		{Title: "Save As", Run: func() { ran = "Save As" }},
	})
	r, _ := newTestRoot(t, 600, 500, NewLabel("x"))
	r.ShowCommandPalette(p)
	r.Layout()
	typeText(r, "save")
	press(r, window.KeyEnter, 0)
	if ran != "Save As" {
		t.Errorf("Enter ran %q", ran)
	}
}
