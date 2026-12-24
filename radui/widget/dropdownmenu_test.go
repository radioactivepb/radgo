package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// openMenuOf returns the open menu, or nil.
func openMenuOf(r *Root) *menu {
	for _, l := range r.layers {
		if m, ok := l.Widget.(*menu); ok {
			return m
		}
	}
	return nil
}

// A dropdown's menu opens at the choice, in view, and the arrow keys go on
// from there.
func TestDropdownOpensAtChoice(t *testing.T) {
	var opts []string
	for i := range 40 {
		opts = append(opts, fmt.Sprint("Option ", i))
	}
	d := NewDropdown(opts, 30, nil)
	r, _ := newTestRoot(t, 400, 300, Column(d))
	d.Focus()
	press(r, window.KeyDown, window.ModAlt)
	r.Frame()
	m := openMenuOf(r)
	if m == nil || m.hover != 30 {
		t.Fatalf("menu %+v, want option 30 highlighted", m)
	}
	if top, h := m.view(); m.rowY[30] < top || m.rowY[31] > top+h+0.5 {
		t.Errorf("option 30 is at %v to %v, outside the view %v to %v", m.rowY[30], m.rowY[31], top, top+h)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if d.Selected() != 31 {
		t.Errorf("Down and Enter from 30 chose %d, want 31", d.Selected())
	}
	// No choice: as before, Down starts at the first option.
	d.Select(-1)
	press(r, window.KeyDown, window.ModAlt)
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if d.Selected() != 0 {
		t.Errorf("Down and Enter without a choice chose %d, want 0", d.Selected())
	}
}

// The menu goes when its dropdown does: with its dialog, hidden, or taken
// out of the tree.
func TestDropdownMenuGoesWithDropdown(t *testing.T) {
	for _, how := range []string{"dialog closes", "hidden", "removed"} {
		picked := 0
		d := NewDropdown([]string{"a", "b"}, 0, func(int) { picked++ })
		main := NewButton("main", nil)
		page := Column(main)
		r, _ := newTestRoot(t, 600, 400, page)
		main.Focus()
		dlg := NewDialog("T", Column(d))
		if how == "dialog closes" {
			r.ShowDialog(dlg)
		} else {
			page.Add(d)
		}
		r.Layout()
		d.Focus()
		press(r, window.KeySpace, 0)
		r.Frame()
		if openMenuOf(r) == nil {
			t.Fatal("no menu")
		}
		switch how {
		case "dialog closes":
			dlg.Close()
		case "hidden":
			d.SetHidden(true)
		case "removed":
			page.Remove(d)
		}
		r.Frame()
		if openMenuOf(r) != nil || d.menuOpen {
			t.Errorf("%s: the menu is still open", how)
		}
		if how == "dialog closes" && r.Focus() != Widget(main) {
			t.Errorf("%s: the focus is on %T, want the button that had it", how, r.Focus())
		}
		if picked != 0 {
			t.Errorf("%s: OnChange ran", how)
		}
	}
}

// A dialog that comes up by itself closes an open menu, submenus included.
func TestDialogClosesMenus(t *testing.T) {
	bar := NewMenuBar().AddMenu("File", &MenuItem{Label: "Recent", Submenu: []*MenuItem{{Label: "a"}}}, &MenuItem{Label: "Quit"})
	b := NewButton("page", nil)
	r, _ := newTestRoot(t, 600, 400, Column(bar, b))
	b.Focus()
	click(r, 20, 10)
	r.Layout()
	press(r, window.KeyDown, 0)
	press(r, window.KeyRight, 0)
	if len(r.layers) != 2 {
		t.Fatalf("%d layers, want a menu and its submenu", len(r.layers))
	}
	d := r.Alert("Connection lost", "The port was disconnected.", nil)
	r.Layout()
	if openMenuOf(r) != nil || bar.open >= 0 {
		t.Errorf("a menu is open with the dialog up (bar %d)", bar.open)
	}
	d.Close()
	r.Layout()
	if len(r.layers) != 0 || r.Focus() != Widget(b) {
		t.Errorf("after the dialog: %d layers, focus on %T", len(r.layers), r.Focus())
	}
}

type keepClipHost struct{ *testHost }

func (h keepClipHost) SetClipboard(s string)     { h.clip = s }
func (h keepClipHost) Clipboard() (string, bool) { return h.clip, h.clip != "" }

// Copy and Cut chosen after the program set the text, which drops the
// selection, leave the clipboard alone, as the keys do.
func TestEditMenuWithoutSelection(t *testing.T) {
	for _, label := range []string{"Cut", "Copy"} {
		f := NewTextField("")
		f.SetText("12.0")
		h := newTestHost(400, 300)
		h.clip = "keep"
		r := NewRoot(keepClipHost{h}, testTheme(t, Light))
		r.SetContent(Column(f))
		r.Layout()
		f.Focus()
		f.Select(0, 4)
		at := f.WindowRect()
		p := gfx.Point{X: at.X + 14, Y: at.Y + at.H/2}
		r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: p.X, Y: p.Y})
		r.Handle(window.ButtonEvent{Button: window.ButtonRight, X: p.X, Y: p.Y})
		r.Layout()
		f.SetText("13.0")
		m := openMenuOf(r)
		if m == nil {
			t.Fatal("no context menu")
		}
		for i, it := range m.items {
			if it.Label == label {
				m.activate(i)
				break
			}
		}
		if h.clip != "keep" || f.Text() != "13.0" {
			t.Errorf("%s: clipboard %q, text %q; want both left alone", label, h.clip, f.Text())
		}
	}
}
