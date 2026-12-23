package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func frame(t *testing.T, r *Root) {
	t.Helper()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
}

func TestActionState(t *testing.T) {
	ran := 0
	a := NewAction("view.wrap", "Word Wrap", func() { ran++ })
	if a.ID() != "view.wrap" || a.Label() != "Word Wrap" || !a.Enabled() || a.Checkable() || a.Checked() {
		t.Fatalf("new action: %+v", a)
	}
	a.Run()
	if ran != 1 || a.Checked() {
		t.Fatalf("Run: ran %d, checked %v", ran, a.Checked())
	}
	a.SetCheckable(true)
	a.Run()
	if ran != 2 || !a.Checked() {
		t.Fatalf("checkable Run: ran %d, checked %v", ran, a.Checked())
	}
	a.SetEnabled(false)
	a.Run()
	if ran != 2 || !a.Checked() {
		t.Fatalf("disabled Run: ran %d, checked %v", ran, a.Checked())
	}
	a.SetShortcuts("Primary+W", "not a key")
	sc := a.Shortcuts()
	sc[0] = "x"
	if got := a.Shortcuts(); !slices.Equal(got, []string{"Primary+W", "not a key"}) {
		t.Errorf("Shortcuts = %q (a copy must not change it)", got)
	}
	if a.keys[1] != (window.Shortcut{}) {
		t.Errorf("unreadable shortcut parsed to %v", a.keys[1])
	}
	// The zero Action is usable.
	var z Action
	z.Run()
	z.SetCheckable(true)
	z.Run()
	if !z.Checked() || z.MenuItem().Label != "" {
		t.Errorf("zero action: checked %v", z.Checked())
	}
	// A change bumps the generation; setting the same value does not.
	g := actionGen.Load()
	a.SetEnabled(false)
	a.SetLabel("Word Wrap")
	a.SetChecked(true)
	if actionGen.Load() != g {
		t.Errorf("no-op setters bumped the generation")
	}
	a.SetLabel("Wrap")
	if actionGen.Load() == g {
		t.Errorf("SetLabel did not bump the generation")
	}
}

func TestActionShortcutRegistry(t *testing.T) {
	var ran []string
	mk := func(id, sc string) *Action {
		a := NewAction(id, id, func() { ran = append(ran, id) })
		a.SetShortcuts(sc)
		return a
	}
	save, find, zoom := mk("save", "Primary+S"), mk("find", "Primary+F"), mk("zoom", "Ctrl++")
	find.SetShortcuts("Primary+F", "F3")
	f := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(f))
	r.AddActions(save, find, zoom, save, nil)
	if got := r.Actions(); len(got) != 3 || got[0] != save || got[2] != zoom {
		t.Fatalf("Actions = %v", got)
	}
	if r.ActionByID("find") != find || r.ActionByID("nope") != nil || r.ActionByID("") != nil {
		t.Errorf("ActionByID")
	}

	press(r, window.KeyS, window.ModPrimary)
	press(r, window.KeyF3, 0)
	press(r, window.KeyEqual, window.ModCtrl|window.ModShift) // "+" on a US layout
	if !slices.Equal(ran, []string{"save", "find", "zoom"}) {
		t.Fatalf("ran %q", ran)
	}
	ran = nil

	// Exact modifiers: Primary+Shift+S is not Primary+S.
	press(r, window.KeyS, window.ModPrimary|window.ModShift)
	// A disabled action's key does nothing.
	save.SetEnabled(false)
	press(r, window.KeyS, window.ModPrimary)
	save.SetEnabled(true)
	if len(ran) != 0 {
		t.Fatalf("ran %q", ran)
	}

	// The focused widget sees keys first: Primary+A selects in a field.
	selAll := mk("selall", "Primary+A")
	r.AddActions(selAll)
	f.Focus()
	typeText(r, "hi")
	press(r, window.KeyA, window.ModPrimary)
	if s, e := f.Selection(); len(ran) != 0 || s != 0 || e != 2 {
		t.Fatalf("field: ran %q, selection %d-%d", ran, s, e)
	}
	r.SetFocus(nil)

	// Root.OnKey comes before actions.
	r.OnKey = func(e *KeyEvent) bool { return e.Key == window.KeyS }
	press(r, window.KeyS, window.ModPrimary)
	r.OnKey = nil
	if len(ran) != 0 {
		t.Fatalf("OnKey: ran %q", ran)
	}

	// A modal layer turns the shortcuts off.
	l := &Layer{Widget: NewLabel("dialog"), Modal: true}
	r.Push(l)
	press(r, window.KeyS, window.ModPrimary)
	r.Pop(l)
	if len(ran) != 0 {
		t.Fatalf("modal: ran %q", ran)
	}

	r.RemoveActions(save, zoom)
	press(r, window.KeyS, window.ModPrimary)
	if len(ran) != 0 || len(r.Actions()) != 2 {
		t.Fatalf("removed: ran %q, %d actions", ran, len(r.Actions()))
	}
	// A changed shortcut takes effect at once.
	find.SetShortcuts("Primary+G")
	press(r, window.KeyF, window.ModPrimary)
	press(r, window.KeyG, window.ModPrimary)
	if !slices.Equal(ran, []string{"find"}) {
		t.Fatalf("new shortcut: ran %q", ran)
	}
}

// TestActionMenuBarFirst checks that a MenuBar item keeps its place
// before registered actions, and that the bar's shortcut of an item
// showing an action follows the action at once, without a frame.
func TestActionMenuBarFirst(t *testing.T) {
	var ran []string
	a := NewAction("save", "Save", func() { ran = append(ran, "action") })
	a.SetShortcuts("Primary+S")
	other := &MenuItem{Label: "Other", Shortcut: "Primary+O", Action: func() { ran = append(ran, "item") }}
	bar := NewMenuBar().AddMenu("File", a.MenuItem(), other)
	r, _ := newTestRoot(t, 400, 300, Column(bar))
	r.AddActions(NewAction("o", "o", func() { ran = append(ran, "registered") }))
	r.Actions()[0].SetShortcuts("Primary+O")
	press(r, window.KeyO, window.ModPrimary)
	press(r, window.KeyS, window.ModPrimary)
	a.SetEnabled(false)
	press(r, window.KeyS, window.ModPrimary)
	a.SetShortcuts("Primary+D")
	a.SetEnabled(true)
	press(r, window.KeyS, window.ModPrimary)
	press(r, window.KeyD, window.ModPrimary)
	if !slices.Equal(ran, []string{"item", "action", "action"}) {
		t.Fatalf("ran %q", ran)
	}
}

func TestActionMenuItem(t *testing.T) {
	ran := 0
	a := NewAction("wrap", "Wrap", func() { ran++ })
	a.SetShortcuts("Ctrl+W")
	it := a.MenuItem()
	if it.Label != "Wrap" || it.Shortcut != "Ctrl+W" || it.Disabled || it.Checked != nil || it.Action == nil {
		t.Fatalf("item %+v", it)
	}
	it.Action()
	if ran != 1 {
		t.Fatalf("item Action ran %d", ran)
	}

	r, _ := newTestRoot(t, 400, 400, NewLabel("x"))
	r.PopupMenu([]*MenuItem{it, {Label: "Plain"}}, gfx.Point{X: 10, Y: 10}, nil)
	frame(t, r)
	m := r.layers[len(r.layers)-1].Widget.(*menu)

	// A change while the menu is open shows at the next frame.
	a.SetCheckable(true)
	a.SetLabel("Word Wrap")
	a.SetEnabled(false)
	frame(t, r)
	if it.Label != "Word Wrap" || !it.Disabled || it.Checked == nil || *it.Checked {
		t.Fatalf("after change: %+v", it)
	}
	if m.lays[0].Width == 0 || m.rect.W < m.lays[0].Width {
		t.Errorf("menu not measured again")
	}
	tr := r.AccessTree("t")
	if n := find(tr, a11y.RoleCheckMenuItem, "Word Wrap"); n == nil || n.States&a11y.Disabled == 0 || n.Description != window.MustParseShortcut("Ctrl+W").String() { // "⌃W" on macOS
		t.Errorf("a11y node %+v", n)
	}
	// Disabled: choosing it does nothing.
	m.activate(0)
	if ran != 1 {
		t.Errorf("disabled item ran")
	}
	a.SetEnabled(true)
	r.PopupMenu([]*MenuItem{it}, gfx.Point{X: 10, Y: 10}, nil)
	frame(t, r)
	r.layers[len(r.layers)-1].Widget.(*menu).activate(0)
	if ran != 2 || !a.Checked() || !*it.Checked {
		t.Errorf("activate: ran %d, checked %v", ran, a.Checked())
	}
}

func TestActionNativeMenu(t *testing.T) {
	a := NewAction("wrap", "Wrap", nil)
	a.SetCheckable(true)
	a.SetShortcuts("Primary+W")
	bar := NewMenuBar().AddMenu("View", a.MenuItem(), &MenuItem{Label: "Sub", Submenu: []*MenuItem{a.MenuItem()}})
	r, h := newMenuRoot(t, true, Column(bar))
	item := func() window.MenuItem { return h.menus[0].Submenu[0] }
	if item().Label != "Wrap" || item().Checked || item().Shortcut != window.MustParseShortcut("Primary+W") {
		t.Fatalf("native %+v", item())
	}
	a.SetChecked(true)
	a.SetLabel("Word Wrap")
	a.SetEnabled(false)
	frame(t, r)
	if it := item(); !it.Checked || it.Label != "Word Wrap" || !it.Disabled {
		t.Fatalf("after change %+v", it)
	}
	if sub := h.menus[0].Submenu[1].Submenu[0]; sub.Label != "Word Wrap" || !sub.Disabled {
		t.Errorf("submenu item %+v", sub)
	}
	a.SetEnabled(true)
	frame(t, r)
	r.Handle(window.MenuEvent{ID: 1})
	if a.Checked() {
		t.Errorf("MenuEvent did not run the action")
	}
	frame(t, r)
	calls := h.calls
	if n := testing.AllocsPerRun(50, r.syncMenu); n != 0 {
		t.Errorf("syncMenu with action items allocates %v times per unchanged frame", n)
	}
	if n := testing.AllocsPerRun(50, r.syncActions); n != 0 {
		t.Errorf("syncActions allocates %v times per unchanged frame", n)
	}
	if h.calls != calls {
		t.Errorf("unchanged menus sent %d times", h.calls-calls)
	}
}

func TestActionButton(t *testing.T) {
	ran := 0
	ic := Icon(func(*Painter, gfx.Rect, gfx.Color) {})
	a := NewAction("bold", "Bold", func() { ran++ })
	a.SetShortcuts("Primary+B")
	a.SetIcon(ic)
	tb := a.ToolButton()
	b := a.Button()
	if tb.Text() != "" || tb.Label != "Bold" || tb.Kind != ButtonFlat || tb.Icon == nil {
		t.Fatalf("tool button %q %q %v", tb.Text(), tb.Label, tb.Kind)
	}
	if want := "Bold (" + shortcutText("Primary+B") + ")"; tb.Tooltip != want {
		t.Errorf("tooltip %q, want %q", tb.Tooltip, want)
	}
	if b.Text() != "Bold" || b.Tooltip != "" || b.Kind != ButtonNormal {
		t.Errorf("button %q %q", b.Text(), b.Tooltip)
	}
	bar := NewToolbar(tb, b)
	r, _ := newTestRoot(t, 400, 300, Column(bar))
	frame(t, r)
	tb.Click()
	b.Click()
	if ran != 2 {
		t.Fatalf("clicks ran %d", ran)
	}

	a.SetEnabled(false)
	a.SetCheckable(true)
	a.SetChecked(true)
	a.SetLabel("Strong")
	frame(t, r)
	if !tb.Disabled() || !b.Disabled() || b.Text() != "Strong" || tb.Label != "Strong" {
		t.Fatalf("after change: disabled %v %v, text %q", tb.Disabled(), b.Disabled(), b.Text())
	}
	tb.Click()
	if ran != 2 {
		t.Errorf("disabled button ran")
	}
	tr := r.AccessTree("t")
	n := find(tr, a11y.RoleToggleButton, "Strong")
	if n == nil || n.States&a11y.Pressed == 0 || n.States&a11y.Disabled == 0 || n.Description != shortcutText("Primary+B") {
		t.Errorf("a11y node %+v", n)
	}
	// An icon that goes makes the tool button show its label.
	a.SetIcon(nil)
	a.SetEnabled(true)
	frame(t, r)
	if tb.Text() != "Strong" || tb.Disabled() {
		t.Errorf("no icon: text %q, disabled %v", tb.Text(), tb.Disabled())
	}

	// A detached button is dropped at the next change.
	bar.SetChildren(b)
	a.SetLabel("Bolder")
	frame(t, r)
	if len(r.acts.buttons) != 1 || r.acts.buttons[0] != b {
		t.Errorf("buttons %v", r.acts.buttons)
	}
	if tb.Label != "Strong" {
		t.Errorf("detached button was updated")
	}
	// Re-attached, it catches up.
	bar.Add(tb)
	if tb.Label != "Bolder" || len(r.acts.buttons) != 2 {
		t.Errorf("re-attached: label %q, %d buttons", tb.Label, len(r.acts.buttons))
	}
	bar.Add(tb) // attaching twice keeps one entry
	if len(r.acts.buttons) != 2 {
		t.Errorf("%d buttons after second attach", len(r.acts.buttons))
	}
}

func TestActionCommands(t *testing.T) {
	ran := ""
	save := NewAction("save", "Save File", func() { ran = "save" })
	save.SetShortcuts("Primary+S")
	closeW := NewAction("close", "Close Window", func() { ran = "close" })
	hidden := NewAction("k", "", func() {})
	cmds := ActionCommands(save, closeW, hidden, nil)
	if len(cmds) != 2 || cmds[0].Title != "Save File" || cmds[0].Shortcut != "Primary+S" {
		t.Fatalf("commands %+v", cmds)
	}
	r, p := showPalette(t, cmds)
	closeW.SetEnabled(false)
	frame(t, r)
	if res := p.Results(); !res[1].Disabled {
		t.Errorf("disabled action not muted: %+v", res[1])
	}
	p.run(1)
	if ran != "" {
		t.Errorf("disabled command ran %q", ran)
	}
	p.SetQuery("doc")
	if len(p.Results()) != 0 {
		t.Fatalf("results %v", titles(p))
	}
	save.SetLabel("Save Document")
	frame(t, r)
	if got := titles(p); !slices.Equal(got, []string{"Save Document"}) {
		t.Fatalf("after rename: %q", got)
	}
	p.run(0)
	if ran != "save" {
		t.Errorf("ran %q", ran)
	}

	// MenuCommands of items showing actions keep the menu path and
	// follow the action.
	mc := MenuCommands("File", []*MenuItem{save.MenuItem(), {Label: "Sub", Submenu: []*MenuItem{closeW.MenuItem()}}})
	if len(mc) != 2 || mc[0].Title != "File: Save Document" || mc[1].Title != "File: Sub: Close Window" || !mc[1].Disabled {
		t.Fatalf("menu commands %+v", mc)
	}
	save.SetLabel("Save")
	closeW.SetEnabled(true)
	p.SetCommands(mc)
	if got := titles(p); len(got) != 0 {
		t.Errorf("query %q: %q", p.Query(), got)
	}
	p.SetQuery("")
	if got := titles(p); !slices.Equal(got, []string{"File: Save", "File: Sub: Close Window"}) || p.Results()[1].Disabled {
		t.Errorf("menu commands in palette: %q", got)
	}
}

type fakeUndo struct {
	u, r   bool
	ul, rl string
}

func (f fakeUndo) CanUndo() bool     { return f.u }
func (f fakeUndo) CanRedo() bool     { return f.r }
func (f fakeUndo) UndoLabel() string { return f.ul }
func (f fakeUndo) RedoLabel() string { return f.rl }

func TestUpdateUndo(t *testing.T) {
	u, re := NewAction("edit.undo", "Undo", nil), NewAction("edit.redo", "Redo", nil)
	UpdateUndo(u, re, fakeUndo{u: true, ul: "Rename"})
	if u.Label() != "Undo Rename" || !u.Enabled() || re.Label() != "Redo" || re.Enabled() {
		t.Errorf("undo %q %v, redo %q %v", u.Label(), u.Enabled(), re.Label(), re.Enabled())
	}
	UpdateUndo(nil, re, fakeUndo{r: true, rl: "Move"})
	if re.Label() != "Redo Move" || !re.Enabled() {
		t.Errorf("redo %q %v", re.Label(), re.Enabled())
	}
}

func TestTrayGlueSyncMenuItems(t *testing.T) {
	a := NewAction("a", "One", nil)
	it := a.MenuItem()
	parent := &MenuItem{Label: "P", Submenu: []*MenuItem{it, nil}}
	plain := &MenuItem{Label: "Plain"}
	a.SetLabel("Two")
	a.SetEnabled(false)
	SyncMenuItems([]*MenuItem{nil, parent, plain})
	if it.Label != "Two" || !it.Disabled || plain.Label != "Plain" || parent.Label != "P" {
		t.Errorf("item %q %v, plain %q, parent %q", it.Label, it.Disabled, plain.Label, parent.Label)
	}
}
