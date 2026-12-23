package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func TestFocusOrderMatchesTab(t *testing.T) {
	a, b, c := NewButton("A", nil), NewButton("B", nil), NewButton("C", nil)
	hidden := NewButton("Hidden", nil)
	hidden.SetHidden(true)
	off := NewButton("Off", nil)
	off.SetDisabled(true)
	r, _ := newTestRoot(t, 400, 300, Column(a, hidden, b, off, NewLabel("x"), c))
	order := r.FocusOrder()
	if len(order) != 3 || order[0] != a || order[1] != b || order[2] != c {
		t.Fatalf("order %v", order)
	}
	for _, want := range order {
		press(r, window.KeyTab, 0)
		if r.Focus() != want {
			t.Fatalf("Tab went to %T, FocusOrder says %v", r.Focus(), want)
		}
	}
	// A modal layer scopes the order.
	d := NewDialog("Sure?", NewLabel("x"))
	ok := d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	if o := r.FocusOrder(); len(o) != 1 || o[0] != ok {
		t.Errorf("dialog order %v", o)
	}
}

func TestInspectWidget(t *testing.T) {
	b := NewButton("Save", nil)
	b.Tooltip = "Save the file"
	if info := Inspect(b); info.Access.Role != a11y.RoleNone || info.MeasureValid {
		t.Errorf("detached %+v", info)
	}
	col := Column(b)
	r, _ := newTestRoot(t, 300, 200, col)
	before := r.AccessTree("w")
	b.Focus()
	info := Inspect(b)
	if !info.MeasureValid || info.Constraints.MaxW != 300 || info.Measured.W <= 0 || info.Measured.W > 300 {
		t.Errorf("measure %+v", info)
	}
	n := info.Access
	if n.Role != a11y.RoleButton || n.Name != "Save" || n.Description != "Save the file" ||
		n.States&(a11y.Focusable|a11y.Focused) != a11y.Focusable|a11y.Focused || n.ID != 0 {
		t.Errorf("node %+v", n)
	}
	if wr := b.WindowRect(); n.Bounds != wr {
		t.Errorf("bounds %v, window rect %v", n.Bounds, wr)
	}
	if ci := Inspect(col); ci.Access.Role != a11y.RoleNone {
		t.Errorf("column role %v", ci.Access.Role)
	}
	// Inspect leaves the AccessTree's change list alone.
	after := r.AccessTree("w")
	if after.Prev != before {
		t.Error("Inspect broke the AccessTree chain")
	}
	if find(after, a11y.RoleButton, "Save").States&a11y.Focused == 0 {
		t.Errorf("focus not in the tree\n%s", dump(after))
	}
}

func TestOnFrameReportsPaint(t *testing.T) {
	l := NewLabel("Ready")
	r, _ := newTestRoot(t, 300, 200, Column(l, NewButton("B", nil)))
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	var got []FrameInfo
	r.OnFrame = func(f FrameInfo) { got = append(got, f) }
	if err := r.Frame(); err != nil || len(got) != 0 {
		t.Fatalf("idle frame reported: %v %d", err, len(got))
	}
	l.SetText("Done")
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("%d frames reported", len(got))
	}
	f := got[0]
	lr := l.WindowRect()
	var hit bool
	for _, p := range f.Painted {
		if p.Intersect(lr) == lr {
			hit = true
		}
	}
	// Duration may be 0 where the clock is coarse (seen on windows-386).
	if !hit || f.Duration < 0 || f.Start.IsZero() {
		t.Errorf("frame %+v, label %v", f, lr)
	}
}

// A busy container has a group node in AccessTree, and Inspect says so.
func TestInspectBusyContainer(t *testing.T) {
	col := Column(NewLabel("x"))
	newTestRoot(t, 400, 300, col)
	if info := Inspect(col); info.Access.Role != a11y.RoleNone {
		t.Fatalf("idle container role %v", info.Access.Role)
	}
	col.SetAccessBusy(true)
	if info := Inspect(col); info.Access.Role != a11y.RoleGroup || info.Access.States&a11y.Busy == 0 {
		t.Errorf("busy container %v %v", info.Access.Role, info.Access.States)
	}
}
