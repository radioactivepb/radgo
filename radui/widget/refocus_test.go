package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Focus on a disabled or hidden widget, which take no input, leaves the
// focus where it is.
func TestFocusNeedsInput(t *testing.T) {
	keep, f := NewTextField(""), NewTextField("")
	box := Column(f)
	r, _ := newTestRoot(t, 400, 300, Column(keep, box))
	for _, tc := range []struct {
		name string
		set  func(bool)
	}{
		{"disabled", f.SetDisabled},
		{"hidden", f.SetHidden},
		{"disabled around it", box.SetDisabled},
		{"hidden around it", box.SetHidden},
	} {
		keep.SetText("")
		f.SetText("1")
		keep.Focus()
		tc.set(true)
		f.Focus()
		typeText(r, "9")
		if f.Text() != "1" || keep.Text() != "9" || r.Focus() != Widget(keep) {
			t.Errorf("%s: typing gave %q and %q, focus on %p", tc.name, f.Text(), keep.Text(), r.Focus())
		}
		tc.set(false)
		f.Focus()
		if !f.Focused() {
			t.Errorf("%s: no focus after it is over", tc.name)
		}
	}
}

// refocusList is a list of rows that hold edit in row at, built anew each
// time.
func refocusList(edit Widget, at *int, variable bool) *List {
	l := NewList(8, nil)
	l.RowHeight = 30
	if variable {
		l.SetVariableHeight(true)
	}
	l.Row = func(i int, reuse Widget) Widget {
		b, _ := reuse.(*Flex)
		if b == nil {
			b = Row()
		}
		b.SetChildren()
		if i == *at {
			b.SetChildren(edit)
		}
		return b
	}
	return l
}

// A cell editor that Row puts into the rebuilt row keeps the focus and what
// is typed goes on in it, also when it moves to another row.
func TestListRefreshKeepsEditorFocus(t *testing.T) {
	for _, variable := range []bool{false, true} {
		edit := NewTextField("")
		at := 2
		l := refocusList(edit, &at, variable)
		r, _ := newTestRoot(t, 300, 300, l)
		edit.Focus()
		typeText(r, "ab")
		press(r, window.KeyLeft, 0)
		l.Refresh()
		r.Frame()
		typeText(r, "1")
		at = 4
		l.SetCount(6)
		r.Frame()
		typeText(r, "2")
		if edit.Text() != "a12b" || !edit.Focused() || r.Focus() != Widget(edit) {
			t.Errorf("variable %v: text %q, focus on %T, want a12b in the editor", variable, edit.Text(), r.Focus())
		}
		// The editor goes: the list has the keyboard, at its row.
		at = -1
		l.Refresh()
		r.Frame()
		if r.Focus() != Widget(l) || l.cursor != 4 || edit.Focused() {
			t.Errorf("variable %v: focus on %T, cursor %d, want the list at row 4", variable, r.Focus(), l.cursor)
		}
	}
}

// A row that is the focused widget itself is built anew; the list takes the
// focus at that row.
func TestListRefreshFocusedRow(t *testing.T) {
	l := NewList(8, nil)
	l.RowHeight = 30
	l.Row = func(i int, reuse Widget) Widget {
		if c, ok := reuse.(*Checkbox); ok {
			return c
		}
		return NewCheckbox("", nil)
	}
	r, _ := newTestRoot(t, 300, 300, l)
	l.rows[3].WidgetBase().Focus()
	l.Refresh()
	r.Frame()
	if r.Focus() != Widget(l) || l.cursor != 3 {
		t.Errorf("focus on %T, cursor %d, want the list at row 3", r.Focus(), l.cursor)
	}
	l.rows[3].WidgetBase().Focus()
	l.SetCount(2)
	r.Frame()
	if r.Focus() != Widget(l) || l.cursor != 1 {
		t.Errorf("fewer rows: focus on %T, cursor %d, want the list at its last row", r.Focus(), l.cursor)
	}
	l.SetCount(0)
	r.Frame()
	// A focus elsewhere stays there.
	other := NewButton("x", nil)
	r.SetContent(Column(other, l))
	r.Layout()
	other.Focus()
	l.SetCount(5)
	r.Frame()
	if r.Focus() != Widget(other) {
		t.Errorf("focus moved to %T", r.Focus())
	}
}
