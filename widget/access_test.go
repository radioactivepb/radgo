package widget

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/a11y"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
)

// find returns the first node, depth first from the root, with role and
// name.
func find(t *a11y.Tree, role a11y.Role, name string) *a11y.Node {
	var walk func(id uint64) *a11y.Node
	walk = func(id uint64) *a11y.Node {
		n := t.Nodes[id]
		if n == nil {
			return nil
		}
		if n.Role == role && n.Name == name {
			return n
		}
		for _, c := range n.Children {
			if f := walk(c); f != nil {
				return f
			}
		}
		return nil
	}
	return walk(t.Root)
}

func dump(t *a11y.Tree) string {
	var b strings.Builder
	var walk func(id uint64, depth int)
	walk = func(id uint64, depth int) {
		n := t.Nodes[id]
		fmt.Fprintf(&b, "%s%d %q %b\n", strings.Repeat("  ", depth), n.Role, n.Name, n.States)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(t.Root, 0)
	return b.String()
}

func TestAccessTree(t *testing.T) {
	clicked := 0
	btn := NewPrimaryButton("Save", func() { clicked++ })
	check := NewCheckbox("Wrap", nil)
	slider := NewSlider(0, 10, 3, nil)
	slider.Step = 1
	field := NewTextField("Name")
	pw := NewPasswordField("Password")
	list := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
	list.Grow = 1
	tabs := NewTabs().AddTab("One", NewLabel("first page")).AddTab("Two", NewLabel("second page"))
	icon := NewButton("", nil)
	icon.Label = "Settings"
	icon.Tooltip = "Open the settings"
	dis := NewButton("Off", nil)
	dis.SetDisabled(true)
	r, _ := newTestRoot(t, 500, 400, Column(
		NewHeading("Title"),
		Row(btn, check, icon, dis),
		slider, field, pw, tabs, list,
	).WithPadding(Pad(8)))
	tr := r.AccessTree("Demo")

	win := tr.Nodes[tr.Root]
	if win.Role != a11y.RoleWindow || win.Name != "Demo" || win.States&a11y.Active == 0 || win.Bounds.W != 500 {
		t.Fatalf("window node %+v", win)
	}
	// Layout containers are not nodes: the heading is the window's
	// first child.
	if h := tr.Nodes[win.Children[0]]; h.Role != a11y.RoleHeading || h.Name != "Title" {
		t.Errorf("first child %+v\n%s", h, dump(tr))
	}
	b := find(tr, a11y.RoleButton, "Save")
	if b == nil || b.States&(a11y.Focusable|a11y.Default) != a11y.Focusable|a11y.Default || len(b.Actions) != 1 {
		t.Fatalf("button %+v\n%s", b, dump(tr))
	}
	wr := btn.WindowRect()
	if b.Bounds != wr {
		t.Errorf("button bounds %v, want %v", b.Bounds, wr)
	}
	if n := find(tr, a11y.RoleButton, "Settings"); n == nil || n.Description != "Open the settings" {
		t.Errorf("labelled icon button %+v", n)
	}
	if n := find(tr, a11y.RoleButton, "Off"); n == nil || n.States&a11y.Disabled == 0 || n.States&a11y.Focusable != 0 {
		t.Errorf("disabled button %+v", n)
	}
	if n := find(tr, a11y.RoleSlider, ""); n == nil || n.Value == nil || n.Value.Now != 3 || n.Value.Max != 10 || n.Value.Step != 1 {
		t.Errorf("slider %+v", n)
	}
	// Tabs: virtual tab nodes, then the visible page only.
	tl := find(tr, a11y.RoleTabList, "")
	if tl == nil || len(tl.Children) != 3 { // two tabs, then the page
		t.Fatalf("tab list %+v\n%s", tl, dump(tr))
	}
	if one := tr.Nodes[tl.Children[0]]; one.Role != a11y.RoleTab || one.Name != "One" || one.States&a11y.Selected == 0 {
		t.Errorf("tab %+v", one)
	}
	if find(tr, a11y.RoleLabel, "second page") != nil {
		t.Error("hidden tab page exposed")
	}
	// The list exposes only its visible rows.
	l := find(tr, a11y.RoleList, "")
	if l == nil || len(l.Children) == 0 || len(l.Children) > 20 {
		t.Fatalf("list %+v", l)
	}
	if row := tr.Nodes[l.Children[0]]; row.Role != a11y.RoleListItem || row.Name != "row 0" {
		t.Errorf("row %+v", row)
	}

	// Focus.
	field.Focus()
	typeText(r, "héllo")
	tr = r.AccessTree("Demo")
	f := find(tr, a11y.RoleTextField, "Name")
	if f == nil || tr.Focus != f.ID || f.States&(a11y.Focused|a11y.Editable) != a11y.Focused|a11y.Editable {
		t.Fatalf("focused field %+v, focus %d", f, tr.Focus)
	}
	if f.Text == nil || f.Text.Value != "héllo" || f.Text.Caret != len("héllo") {
		t.Errorf("field text %+v", f.Text)
	}
	pw.Focus()
	typeText(r, "secret")
	tr = r.AccessTree("Demo")
	p := find(tr, a11y.RolePassword, "Password")
	if p == nil || p.Text == nil || strings.Contains(p.Text.Value, "secret") || len([]rune(p.Text.Value)) != 6 {
		t.Errorf("password %+v", p)
	}

	// Requests.
	r.HandleAccess(a11y.Request{Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if clicked != 1 {
		t.Error("click request didn't click")
	}
	cn := find(tr, a11y.RoleCheckBox, "Wrap")
	r.HandleAccess(a11y.Request{Node: cn.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if !check.Checked() {
		t.Error("checkbox not toggled")
	}
	sn := find(tr, a11y.RoleSlider, "")
	r.HandleAccess(a11y.Request{Node: sn.ID, Kind: a11y.SetValue, Number: 7.6})
	if slider.Value() != 8 {
		t.Errorf("slider set to %v", slider.Value())
	}
	r.HandleAccess(a11y.Request{Node: sn.ID, Kind: a11y.DoAction, Action: a11y.Increment})
	if slider.Value() != 9 {
		t.Errorf("slider incremented to %v", slider.Value())
	}
	r.HandleAccess(a11y.Request{Node: f.ID, Kind: a11y.SetText, Str: "abc"})
	r.HandleAccess(a11y.Request{Node: f.ID, Kind: a11y.InsertText, Start: 1, Str: "XY"})
	r.HandleAccess(a11y.Request{Node: f.ID, Kind: a11y.DeleteText, Start: 3, End: 4})
	if field.Text() != "aXYc" {
		t.Errorf("edited text %q", field.Text())
	}
	r.HandleAccess(a11y.Request{Node: f.ID, Kind: a11y.SetSelection, Start: 1, End: 3})
	tr = r.AccessTree("Demo")
	if f := find(tr, a11y.RoleTextField, "Name"); f.Text.SelStart != 1 || f.Text.SelEnd != 3 {
		t.Errorf("selection %+v", f.Text)
	}
	r.HandleAccess(a11y.Request{Node: f.ID, Kind: a11y.DoAction, Action: a11y.Focus})
	if !field.Focused() {
		t.Error("focus request")
	}
	press(r, window.KeyZ, ModCommand)
	if field.Text() == "aXYc" {
		t.Error("accessibility edits are not undoable")
	}
	tab2 := tr.Nodes[find(tr, a11y.RoleTabList, "").Children[1]]
	r.HandleAccess(a11y.Request{Node: tab2.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if tabs.Selected() != 1 {
		t.Error("tab request")
	}
	row5 := tr.Nodes[find(tr, a11y.RoleList, "").Children[5]]
	r.HandleAccess(a11y.Request{Node: row5.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if list.SelectedIndex() != 5 {
		t.Errorf("row request selected %d", list.SelectedIndex())
	}
	// Ids stay the same between trees.
	tr2 := r.AccessTree("Demo")
	if find(tr2, a11y.RoleButton, "Save").ID != b.ID {
		t.Error("ids changed")
	}
	// Losing window focus clears Active and Focused.
	r.Handle(window.FocusEvent{Focused: false})
	tr2 = r.AccessTree("Demo")
	if tr2.Nodes[tr2.Root].States&a11y.Active != 0 || tr2.Focus != 0 {
		t.Errorf("inactive window: %b focus %d", tr2.Nodes[tr2.Root].States, tr2.Focus)
	}
}

func TestAccessMenusAndScrolling(t *testing.T) {
	ran := ""
	checked := true
	bar := NewMenuBar().AddMenu("File",
		&MenuItem{Label: "Open", Shortcut: "Ctrl+O", Action: func() { ran = "open" }},
		Sep(),
		&MenuItem{Label: "Wrap", Checked: &checked},
	)
	var items []Widget
	for i := range 40 {
		items = append(items, NewButton(fmt.Sprint("b", i), nil))
	}
	sv := NewScrollView(Column(items...))
	sv.Grow = 1
	r, _ := newTestRoot(t, 300, 200, Column(bar, sv))
	tr := r.AccessTree("M")
	mb := find(tr, a11y.RoleMenuBar, "")
	if mb == nil || len(mb.Children) != 1 || tr.Nodes[mb.Children[0]].Name != "File" {
		t.Fatalf("menu bar\n%s", dump(tr))
	}
	if b0, b39 := find(tr, a11y.RoleButton, "b0"), find(tr, a11y.RoleButton, "b39"); b0.States&a11y.Offscreen != 0 || b39.States&a11y.Offscreen == 0 {
		t.Errorf("offscreen: b0 %b, b39 %b", b0.States, b39.States)
	}
	r.HandleAccess(a11y.Request{Node: mb.Children[0], Kind: a11y.DoAction, Action: a11y.Click})
	r.Frame()
	r.Frame()
	tr = r.AccessTree("M")
	m := find(tr, a11y.RoleMenu, "")
	if m == nil || len(m.Children) != 3 {
		t.Fatalf("menu\n%s", dump(tr))
	}
	open, sep, wrap := tr.Nodes[m.Children[0]], tr.Nodes[m.Children[1]], tr.Nodes[m.Children[2]]
	if open.Role != a11y.RoleMenuItem || open.Description != "Ctrl+O" || sep.Role != a11y.RoleSeparator ||
		wrap.Role != a11y.RoleCheckMenuItem || wrap.States&a11y.Checked == 0 {
		t.Errorf("items\n%s", dump(tr))
	}
	if n := find(tr, a11y.RoleMenuItem, "File"); n.States&a11y.Expanded == 0 {
		t.Error("open menu not expanded")
	}
	press(r, window.KeyDown, 0)
	tr = r.AccessTree("M")
	if tr.Focus == 0 || tr.Nodes[tr.Focus].Role != a11y.RoleMenuItem {
		t.Errorf("focus in menu: %d\n%s", tr.Focus, dump(tr))
	}
	r.HandleAccess(a11y.Request{Node: open.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if ran != "open" {
		t.Error("menu item request")
	}
	if find(r.AccessTree("M"), a11y.RoleMenu, "") != nil {
		t.Error("menu still open")
	}
	_ = gfx.Rect{}
}

func TestAccessTextLines(t *testing.T) {
	area := NewTextArea()
	area.Placeholder = "Notes"
	area.SetText("the quick brown fox jumps over the lazy dog again and again\nsecond")
	pw := NewPasswordField("Password")
	pw.SetText("secret")
	r, _ := newTestRoot(t, 160, 300, Column(area, pw).WithPadding(Pad(8)))
	tr := r.AccessTree("Demo")

	n := find(tr, a11y.RoleTextArea, "Notes")
	if n == nil || n.Text == nil {
		t.Fatalf("text area %+v\n%s", n, dump(tr))
	}
	ls := n.Text.Lines
	if len(ls) < 3 {
		t.Fatalf("want wrapped lines, got %+v", ls)
	}
	prev := -1
	for k, ln := range ls {
		if ln.Start < prev || ln.End < ln.Start || len(ln.X) != ln.End-ln.Start+1 {
			t.Fatalf("line %d %+v", k, ln)
		}
		prev = ln.End
		b := ln.Bounds
		if b.X < n.Bounds.X || b.Y < n.Bounds.Y || b.X+b.W > n.Bounds.X+n.Bounds.W+0.5 || b.H <= 0 {
			t.Errorf("line %d bounds %v outside %v", k, b, n.Bounds)
		}
		for i := 1; i < len(ln.X); i++ {
			if ln.X[i] < ln.X[i-1] {
				t.Errorf("line %d: x not increasing at %d: %v", k, i, ln.X)
				break
			}
		}
		if k > 0 && ln.Bounds.Y <= ls[k-1].Bounds.Y {
			t.Errorf("line %d not below line %d", k, k-1)
		}
	}
	if last := ls[len(ls)-1]; n.Text.Value[last.Start:last.End] != "second" {
		t.Errorf("last line %q", n.Text.Value[last.Start:last.End])
	}
	if p := find(tr, a11y.RolePassword, "Password"); p != nil && p.Text != nil && len(p.Text.Lines) != 0 {
		t.Error("password field exposes glyph positions")
	}
}

// sameNode compares two nodes field by field (NaN caret positions
// inside clusters compare equal).
func sameNode(a, b *a11y.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.Text, y.Text = nil, nil
	if !reflect.DeepEqual(x, y) || (a.Text == nil) != (b.Text == nil) {
		return false
	}
	return a.Text == nil || fmt.Sprintf("%+v", *a.Text) == fmt.Sprintf("%+v", *b.Text)
}

// Incremental accessibility builds give the same tree as a full build
// after every kind of change, and list exactly what changed.
func TestAccessIncremental(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 9))
	labels := make([]*Label, 30)
	var rows []Widget
	for i := range labels {
		labels[i] = NewLabel(fmt.Sprint("label ", i))
		rows = append(rows, Row(labels[i], NewButton(fmt.Sprint("b", i), nil), NewCheckbox("c", nil)))
	}
	col := Column(rows...)
	sv := NewScrollView(col)
	sv.Grow = 1
	field := NewTextField("Name")
	list := NewList(200, func(i int) string { return fmt.Sprint("item ", i) })
	list.Grow = 1
	tabs := NewTabs().AddTab("One", NewLabel("first")).AddTab("Two", NewLabel("second"))
	extra := Column()
	left := Column(field, tabs, extra, sv)
	left.Grow = 1
	r, _ := newTestRoot(t, 500, 400, Row(left, list).WithPadding(Pad(6)))
	r.winFocus = true
	prev := r.AccessTree("w")
	var dlg *Dialog
	builds := 0
	steps := []func(){
		func() { labels[rng.IntN(len(labels))].SetText(fmt.Sprint("changed ", rng.IntN(100))) },
		func() { rows[rng.IntN(len(rows))].WidgetBase().SetHidden(rng.IntN(2) == 0) },
		func() { rows[rng.IntN(len(rows))].WidgetBase().SetDisabled(rng.IntN(2) == 0) },
		func() { sv.ScrollTo(gfx.Point{Y: float64(rng.IntN(400))}) },
		func() { list.Select(rng.IntN(200)) },
		func() { field.Focus() },
		func() { typeText(r, "x") },
		func() { tabs.Select(rng.IntN(2)) },
		func() { extra.Add(NewButton(fmt.Sprint("extra ", rng.IntN(9)), nil)) },
		func() {
			if kids := extra.WidgetBase().children; len(kids) > 0 {
				extra.Remove(kids[rng.IntN(len(kids))])
			}
		},
		func() {
			if dlg == nil {
				dlg = NewDialog("D", NewTextField("in dialog"), NewButton("OK", nil))
				r.ShowDialog(dlg)
			} else {
				dlg.Close()
				dlg = nil
			}
		},
		func() { r.Handle(window.FocusEvent{Focused: rng.IntN(4) != 0}) },
		func() { list.WidgetBase().Focus() },
		func() { col.Remove(rows[0]); col.Add(rows[0]) },
	}
	for step := 0; step < 300; step++ {
		k := rng.IntN(len(steps))
		steps[k]()
		r.Layout()
		inc := r.AccessTree("w")
		incremental := inc.Prev != nil
		if incremental && inc.Prev != prev {
			t.Fatalf("step %d: Prev is not the previous tree", step)
		}
		if incremental {
			builds++
		}
		// What changed must be listed.
		changed := map[uint64]bool{}
		for _, id := range inc.Changed {
			changed[id] = true
		}
		for id, n := range inc.Nodes {
			if o := prev.Nodes[id]; incremental && o != n && !changed[id] {
				t.Fatalf("step %d (%d): node %x changed but is not listed", step, k, id)
			}
		}
		removed := map[uint64]bool{}
		for _, id := range inc.Removed {
			removed[id] = true
			if inc.Nodes[id] != nil {
				t.Fatalf("step %d: removed node %x is still there", step, id)
			}
		}
		for id := range prev.Nodes {
			if incremental && inc.Nodes[id] == nil && !removed[id] {
				t.Fatalf("step %d (%d): node %x went without being listed", step, k, id)
			}
		}
		// It equals a full build.
		r.accTree = nil
		full := r.AccessTree("w")
		if len(full.Nodes) != len(inc.Nodes) || full.Focus != inc.Focus {
			t.Fatalf("step %d (%d): %d nodes focus %x, full build %d nodes focus %x", step, k, len(inc.Nodes), inc.Focus, len(full.Nodes), full.Focus)
		}
		for id, n := range full.Nodes {
			if !sameNode(n, inc.Nodes[id]) {
				t.Fatalf("step %d (%d): node %x\nincremental %+v %+v\nfull        %+v %+v", step, k, id, inc.Nodes[id], inc.Nodes[id].Text, n, n.Text)
			}
		}
		prev = full
	}
	if builds < 200 {
		t.Errorf("only %d of 300 builds were incremental", builds)
	}
}

// BenchmarkAccessTree times rebuilding a 3,000-node tree after one
// label changes, incrementally and in full.
func BenchmarkAccessTree(b *testing.B) {
	for _, full := range []bool{false, true} {
		name := "incremental"
		if full {
			name = "full"
		}
		b.Run(name, func(b *testing.B) { benchAccessTree(b, full) })
	}
}

func benchAccessTree(b *testing.B, full bool) {
	var rows []Widget
	var first *Label
	for i := 0; i < 1000; i++ {
		l := NewLabel(fmt.Sprint("row ", i))
		if first == nil {
			first = l
		}
		rows = append(rows, Row(l, NewButton("B", nil), NewCheckbox("c", nil)))
	}
	r, _ := newTestRoot(b, 800, 600, NewScrollView(Column(rows...)))
	r.AccessTree("x")
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		first.SetText(fmt.Sprint(i)) // one change per build
		r.Layout()
		if full {
			r.accTree = nil
		}
		b.StartTimer()
		r.AccessTree("x")
	}
}
