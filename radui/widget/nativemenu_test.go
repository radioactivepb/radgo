package widget

import (
	"fmt"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// menuTestHost is a testHost with a native menu bar, as a window on
// macOS has.
type menuTestHost struct {
	*testHost
	native bool // SetMenu's answer
	calls  int
	menus  []window.MenuItem
}

func (h *menuTestHost) SetMenu(m []window.MenuItem) bool {
	h.calls++
	h.menus = m
	return h.native
}

func newMenuRoot(t *testing.T, native bool, content Widget) (*Root, *menuTestHost) {
	t.Helper()
	h := &menuTestHost{testHost: newTestHost(400, 300), native: native}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(content)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	return r, h
}

func TestNativeMenusMapping(t *testing.T) {
	on, off := true, false
	open, settings, quit, sub := &MenuItem{Label: "Open…", Shortcut: "Primary+O"}, &MenuItem{Label: "Settings…", Shortcut: "Primary+,", Role: window.MenuRoleSettings},
		&MenuItem{Label: "Quit", Shortcut: "Primary+Q", Role: window.MenuRoleQuit}, &MenuItem{Label: "Deep"}
	items := [][]*MenuItem{
		{open, nil, Sep(), {Label: "Recent", Submenu: []*MenuItem{sub}}, settings, Sep(), quit},
		{{Label: "Wrap", Checked: &on}, {Label: "Ruler", Checked: &off, Disabled: true}, {Label: "Odd", Shortcut: "not a shortcut"}},
	}
	desc, ids := nativeMenus([]string{"File", "View"}, nil, items, menuOn, new(nativeMenuState).shortcut)
	want := []window.MenuItem{
		{Label: "File", Submenu: []window.MenuItem{
			{Label: "Open…", ID: 1, Shortcut: window.MustParseShortcut("Primary+O")},
			{Separator: true},
			{Label: "Recent", Submenu: []window.MenuItem{{Label: "Deep", ID: 2}}},
			{Label: "Settings…", ID: 3, Shortcut: window.MustParseShortcut("Primary+,"), Role: window.MenuRoleSettings},
			{Separator: true},
			{Label: "Quit", ID: 4, Shortcut: window.MustParseShortcut("Primary+Q"), Role: window.MenuRoleQuit},
		}},
		{Label: "View", Submenu: []window.MenuItem{
			{Label: "Wrap", ID: 5, Checked: true},
			{Label: "Ruler", ID: 6, Disabled: true},
			{Label: "Odd", ID: 7},
		}},
	}
	if !reflect.DeepEqual(desc, want) {
		t.Errorf("nativeMenus:\n got %+v\nwant %+v", desc, want)
	}
	if len(ids) != 7 || ids[0] != open || ids[1] != sub || ids[2] != settings || ids[3] != quit {
		t.Errorf("ids = %v", ids)
	}
	desc, _ = nativeMenus([]string{"File"}, nil, items[:1], menuOff, new(nativeMenuState).shortcut)
	for _, it := range desc[0].Submenu {
		if !it.Separator && (!it.Disabled || it.ForModal) {
			t.Errorf("off: %q: disabled %v, for a dialog %v", it.Label, it.Disabled, it.ForModal)
		}
	}
	// A dialog disables every item too, but says which ones the app had
	// left enabled (#116).
	desc, _ = nativeMenus([]string{"File", "View"}, nil, items, menuModal, new(nativeMenuState).shortcut)
	for _, top := range desc {
		for _, it := range top.Submenu {
			if !it.Separator && (!it.Disabled || it.ForModal != (it.Label != "Ruler")) {
				t.Errorf("dialog open: %q: disabled %v, for the dialog %v", it.Label, it.Disabled, it.ForModal)
			}
		}
	}
}

func TestMenuBarNative(t *testing.T) {
	ran := 0
	checked := false
	save := &MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { ran++ }}
	wrap := &MenuItem{Label: "Wrap", Checked: &checked, Action: func() { checked = !checked }}
	bar := NewMenuBar().AddMenu("File", save).AddMenu("View", wrap)
	r, h := newMenuRoot(t, true, Column(bar, NewLabel("body")))
	if !bar.native || h.calls != 1 || len(h.menus) != 2 || h.menus[0].Label != "File" {
		t.Fatalf("native %v, %d calls, menus %+v", bar.native, h.calls, h.menus)
	}
	if s := bar.Rect(); s.H != 0 {
		t.Errorf("native bar takes %v", s)
	}
	if err := r.Frame(); err != nil || h.calls != 1 {
		t.Errorf("unchanged menus sent again: %d calls", h.calls)
	}

	r.Handle(window.MenuEvent{ID: 1})
	if ran != 1 {
		t.Errorf("Save ran %d times", ran)
	}
	r.Handle(window.MenuEvent{ID: 2})
	r.Frame()
	if !checked || h.calls != 2 || !h.menus[1].Submenu[0].Checked {
		t.Errorf("check not synced: checked %v, %d calls, %+v", checked, h.calls, h.menus[1])
	}
	save.Disabled = true
	r.Frame()
	if !h.menus[0].Submenu[0].Disabled {
		t.Error("disabled not synced")
	}
	r.Handle(window.MenuEvent{ID: 1})
	r.Handle(window.MenuEvent{ID: 99})
	if ran != 1 {
		t.Error("disabled item ran")
	}

	// The key fallback still works for the hidden-from-view bar: a
	// shortcut the native menu could not take reaches the Root.
	save.Disabled = false
	r.Frame()
	sc := window.MustParseShortcut("Primary+S")
	r.Handle(window.KeyEvent{Key: sc.Key, Mods: sc.Mods, Pressed: true})
	if ran != 2 {
		t.Errorf("shortcut fallback ran %d", ran)
	}

	// A modal layer disables the native items and their events.
	l := &Layer{Widget: NewLabel("modal"), Modal: true, Center: true}
	r.Push(l)
	r.Frame()
	if !h.menus[0].Submenu[0].Disabled {
		t.Error("modal: item enabled")
	}
	r.Handle(window.MenuEvent{ID: 1})
	if ran != 2 {
		t.Error("modal: item ran")
	}
	r.Pop(l)

	// Hiding the bar takes the menus out; showing it puts them back.
	bar.SetHidden(true)
	r.Frame()
	if h.menus != nil || bar.native {
		t.Errorf("hidden bar: menus %+v native %v", h.menus, bar.native)
	}
	bar.SetHidden(false)
	r.Frame()
	if h.menus == nil || !bar.native {
		t.Error("shown again: not native")
	}
	// Leaving the tree does the same.
	r.SetContent(NewLabel("other"))
	r.Frame()
	if h.menus != nil {
		t.Error("detached bar's menus kept")
	}
	if ev := (window.MenuEvent{ID: 1}); true {
		got := false
		r.OnEvent = func(e window.Event) { _, got = e.(window.MenuEvent) }
		r.Handle(ev)
		if !got {
			t.Error("MenuEvent with no native bar not passed to OnEvent")
		}
	}
}

func TestMenuBarInWindow(t *testing.T) {
	// InWindow keeps the bar drawn; the next bar goes native instead.
	a := NewMenuBar().AddMenu("A", &MenuItem{Label: "x"})
	a.InWindow = true
	b := NewMenuBar().AddMenu("B", &MenuItem{Label: "y"})
	_, h := newMenuRoot(t, true, Column(a, b))
	if a.native || !b.native || h.menus[0].Label != "B" {
		t.Errorf("a native %v, b native %v, menus %+v", a.native, b.native, h.menus)
	}
	if a.Rect().H == 0 {
		t.Error("InWindow bar takes no room")
	}

	// Without a native menu bar (Linux, Windows) the bar stays in the
	// window and the host is asked once.
	c := NewMenuBar().AddMenu("C", &MenuItem{Label: "z"})
	r, h2 := newMenuRoot(t, false, Column(c))
	r.Frame()
	if c.native || c.Rect().H == 0 || h2.calls != 1 {
		t.Errorf("no native bar: native %v, rect %v, %d calls", c.native, c.Rect(), h2.calls)
	}
}

// TestMenuBarNativeKeyOrder checks the order the review of #94 asked for
// (finding 1): with the bar in the native menu bar, a focused text field
// gets Primary+C before the Edit menu's Copy item, and the item's Action
// runs only for keys nothing else used. The macOS backend delivers the
// app items' key equivalents as KeyEvents (window.appKey), so this is
// the whole path after the backend.
func TestMenuBarNativeKeyOrder(t *testing.T) {
	copied, saved := 0, 0
	bar := NewMenuBar().
		AddMenu("File", &MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { saved++ }}).
		AddRoleMenu(window.MenuRoleEdit, "Bearbeiten", &MenuItem{Label: "Kopieren", Shortcut: "Primary+C", Action: func() { copied++ }})
	f := NewTextField("")
	r, h := newMenuRoot(t, true, Column(bar, f))
	if !bar.native || h.menus[1].Role != window.MenuRoleEdit {
		t.Fatalf("native %v, menus %+v", bar.native, h.menus)
	}
	f.Focus()
	typeText(r, "hello")
	press(r, window.KeyA, window.ModPrimary)
	press(r, window.KeyC, window.ModPrimary)
	if r.Clipboard() != "hello" || copied != 0 {
		t.Errorf("Primary+C in a field: clipboard %q, Copy item ran %d times", r.Clipboard(), copied)
	}
	press(r, window.KeyS, window.ModPrimary)
	if saved != 1 {
		t.Errorf("Primary+S: Save ran %d times", saved)
	}
	// Without a focused field the item gets the key.
	r.SetFocus(nil)
	press(r, window.KeyC, window.ModPrimary)
	if copied != 1 {
		t.Errorf("Primary+C unfocused: Copy ran %d times", copied)
	}
}

// TestMenuBarNativeSyncChanges checks that the allocation-free compare
// in syncMenu still sees every change nativeMenus would describe.
func TestMenuBarNativeSyncChanges(t *testing.T) {
	ran := ""
	on := false
	a := &MenuItem{Label: "A", Shortcut: "Primary+A", Action: func() { ran = "a" }}
	b := &MenuItem{Label: "B", Checked: &on}
	sub := &MenuItem{Label: "Sub", Submenu: []*MenuItem{b}}
	bar := NewMenuBar().AddMenu("M", a, nil, Sep(), sub)
	r, h := newMenuRoot(t, true, Column(bar))
	step := func(name string, change func(), check func() bool) {
		t.Helper()
		calls := h.calls
		change()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if h.calls != calls+1 || !check() {
			t.Errorf("%s: %d SetMenu calls, menus %+v", name, h.calls-calls, h.menus)
		}
	}
	item := func(i int) window.MenuItem { return h.menus[0].Submenu[i] }
	step("label", func() { a.Label = "A2" }, func() bool { return item(0).Label == "A2" })
	step("shortcut", func() { a.Shortcut = "Primary+Shift+A" }, func() bool {
		return item(0).Shortcut == window.MustParseShortcut("Primary+Shift+A")
	})
	step("checked", func() { on = true }, func() bool { return item(2).Submenu[0].Checked })
	step("checked pointer", func() { b.Checked = nil }, func() bool { return !item(2).Submenu[0].Checked })
	step("role", func() { b.Role = window.MenuRoleAbout }, func() bool { return item(2).Submenu[0].Role == window.MenuRoleAbout })
	step("top title", func() { bar.titles[0] = "N" }, func() bool { return h.menus[0].Label == "N" })
	step("top role", func() { bar.roles[0] = window.MenuRoleHelp }, func() bool { return h.menus[0].Role == window.MenuRoleHelp })
	step("separator", func() { bar.menus[0][2] = &MenuItem{Label: "C"} }, func() bool { return item(1).Label == "C" })
	step("new menu", func() { bar.AddMenu("Z", &MenuItem{Label: "z"}) }, func() bool { return len(h.menus) == 2 })
	step("modal", func() { r.Push(&Layer{Widget: NewLabel("m"), Modal: true}) }, func() bool { return item(0).Disabled })

	// An item swapped for an identical one sends the same description,
	// but its ID must name the new item.
	r.Pop(r.layers[len(r.layers)-1])
	r.Frame()
	calls := h.calls
	a2 := *a
	a2.Action = func() { ran = "a2" }
	bar.menus[0][0] = &a2
	r.Frame()
	if h.calls != calls {
		t.Errorf("identical description sent again")
	}
	r.Handle(window.MenuEvent{ID: 1})
	if ran != "a2" {
		t.Errorf("MenuEvent ran %q, want the new item", ran)
	}

	// Unchanged frames neither send nor allocate.
	calls = h.calls
	if n := testing.AllocsPerRun(50, r.syncMenu); n != 0 {
		t.Errorf("syncMenu allocates %v times per unchanged frame", n)
	}
	if h.calls != calls {
		t.Errorf("unchanged menus sent %d times", h.calls-calls)
	}
}

// benchMenuBar is 6 menus of 10 items with shortcuts, check marks and
// a submenu, as in the review of #94.
func benchMenuBar() *MenuBar {
	bar := NewMenuBar()
	on := true
	keys := "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for m := 0; m < 6; m++ {
		var items []*MenuItem
		for i := 0; i < 10; i++ {
			it := &MenuItem{Label: fmt.Sprintf("Item %d.%d", m, i), Shortcut: "Primary+Shift+" + keys[(m*10+i)%len(keys):(m*10+i)%len(keys)+1], Action: func() {}}
			switch i {
			case 3:
				it.Checked = &on
			case 7:
				it.Shortcut = ""
				it.Submenu = []*MenuItem{{Label: "a"}, {Label: "b", Shortcut: "Primary+Alt+B"}}
			case 9:
				items = append(items, Sep())
			}
			items = append(items, it)
		}
		bar.AddMenu(fmt.Sprintf("Menu %d", m), items...)
	}
	return bar
}

// BenchmarkMenuBarNativeSync is the per-frame cost of keeping the
// native menus in step when nothing changed.
func BenchmarkMenuBarNativeSync(b *testing.B) {
	h := &menuTestHost{testHost: newTestHost(400, 300), native: true}
	r := NewRoot(h, testTheme(b, Light))
	r.SetContent(Column(benchMenuBar()))
	r.syncMenu()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r.syncMenu()
	}
	if h.calls != 1 {
		b.Fatalf("%d SetMenu calls", h.calls)
	}
}
