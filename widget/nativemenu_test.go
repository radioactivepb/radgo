package widget

import (
	"reflect"
	"testing"

	"git.radon.win/radon/radui-go/window"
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
	desc, ids := nativeMenus([]string{"File", "View"}, items, false)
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
	desc, _ = nativeMenus([]string{"File"}, items[:1], true)
	for _, it := range desc[0].Submenu {
		if !it.Separator && !it.Disabled {
			t.Errorf("off: %q enabled", it.Label)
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
