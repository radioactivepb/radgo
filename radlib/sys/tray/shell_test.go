package tray

import (
	"context"
	"errors"
	"image"
	"reflect"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// fakeShell records what the Windows backend asks of the shell.
type fakeShell struct {
	calls     []uint32 // NIM_ messages
	last      win32.NotifyIconData
	version   uint32
	fail      error
	nextIcon  win32.HICON
	live      map[win32.HICON]string
	menus     [][]shellEntry
	choose    func([]shellEntry) uint32
	destroyed int

	shown     []shellEntry // the open menu, as refresh left it
	refreshed []bool       // each refresh's repaint
	ended     int          // endMenu calls
}

func newFakeShell() *fakeShell { return &fakeShell{live: map[win32.HICON]string{}, nextIcon: 100} }

func (f *fakeShell) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, msg)
	if msg == win32.NIM_SETVERSION {
		f.version = nid.TimeoutOrVersion
	} else {
		f.last = *nid
	}
	return nil
}

func (f *fakeShell) icon(what string) win32.HICON {
	f.nextIcon++
	f.live[f.nextIcon] = what
	return f.nextIcon
}

func (f *fakeShell) imageIcon(img image.Image) (win32.HICON, error) {
	return f.icon("image"), nil
}

func (f *fakeShell) namedIcon(name string) win32.HICON { return f.icon("name:" + name) }

func (f *fakeShell) destroyIcon(h win32.HICON) {
	if _, ok := f.live[h]; !ok {
		panic("destroying an icon twice or one never made")
	}
	delete(f.live, h)
	f.destroyed++
}

func (f *fakeShell) popup(m []shellEntry, x, y int32) uint32 {
	f.menus = append(f.menus, m)
	f.shown = m
	defer func() { f.shown = nil }()
	if f.choose == nil {
		return 0
	}
	return f.choose(m)
}

func (f *fakeShell) refresh(m []shellEntry, repaint bool) {
	if f.shown == nil {
		panic("refresh without an open menu")
	}
	f.shown = m
	f.refreshed = append(f.refreshed, repaint)
}

func (f *fakeShell) endMenu() {
	if f.shown == nil {
		panic("endMenu without an open menu")
	}
	f.ended++
}

func tip(n *win32.NotifyIconData) string {
	end := 0
	for end < len(n.Tip) && n.Tip[end] != 0 {
		end++
	}
	r := make([]rune, end)
	for i := range r {
		r[i] = rune(n.Tip[i])
	}
	return string(r)
}

func newShellTray(t *testing.T, o Options) (*shellTray, *fakeShell) {
	t.Helper()
	f := newFakeShell()
	st := &shellTray{api: f, o: o, hwnd: 7, taskbarMsg: 0xC123}
	st.setMenu(copyMenu(o.Menu))
	if err := st.add(); err != nil {
		t.Fatal(err)
	}
	return st, f
}

// callback builds the lParam and wParam of a NOTIFYICON_VERSION_4
// callback message.
func callback(st *shellTray, event uint32, x, y int16) {
	st.handle(shellCallback, uintptr(uint16(x))|uintptr(uint16(y))<<16, uintptr(event)|shellIconID<<16)
}

func TestShellAddAndRemove(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	st, f := newShellTray(t, Options{Title: "App", Image: img})
	if !reflect.DeepEqual(f.calls, []uint32{win32.NIM_ADD, win32.NIM_SETVERSION}) || f.version != win32.NOTIFYICON_VERSION_4 {
		t.Fatalf("calls %v version %d", f.calls, f.version)
	}
	n := f.last
	if n.Wnd != 7 || n.ID != shellIconID || n.CallbackMessage != shellCallback || f.live[n.Icon] != "image" {
		t.Fatalf("%+v", n)
	}
	if n.Flags&(win32.NIF_MESSAGE|win32.NIF_ICON|win32.NIF_TIP|win32.NIF_SHOWTIP) != win32.NIF_MESSAGE|win32.NIF_ICON|win32.NIF_TIP|win32.NIF_SHOWTIP {
		t.Fatalf("flags %#x", n.Flags)
	}
	if tip(&n) != "App" { // Title stands in for an empty Tooltip
		t.Fatal(tip(&n))
	}
	st.remove()
	st.remove()
	if f.calls[len(f.calls)-1] != win32.NIM_DELETE || len(f.live) != 0 {
		t.Fatalf("calls %v, icons left %v", f.calls, f.live)
	}
	// Nothing happens after Close.
	callback(st, win32.NIN_SELECT, 1, 1)
	st.update()
	if f.calls[len(f.calls)-1] != win32.NIM_DELETE {
		t.Fatal(f.calls)
	}
}

func TestShellAddFails(t *testing.T) {
	f := newFakeShell()
	f.fail = errors.New("no taskbar")
	st := &shellTray{api: f}
	if st.add() == nil || st.added {
		t.Fatal("add succeeded")
	}
	st.remove()
	if len(f.live) != 0 {
		t.Fatal("icon leaked")
	}
}

func TestShellSetters(t *testing.T) {
	st, f := newShellTray(t, Options{ID: "id", Icon: "mail"})
	if f.live[f.last.Icon] != "name:mail" || tip(&f.last) != "id" {
		t.Fatalf("%v %q", f.live[f.last.Icon], tip(&f.last))
	}
	st.o.Tooltip = "hello"
	st.update()
	if f.calls[len(f.calls)-1] != win32.NIM_MODIFY || tip(&f.last) != "hello" {
		t.Fatal(tip(&f.last))
	}
	st.o.Status = Passive
	st.update()
	if f.last.State&win32.NIS_HIDDEN == 0 || f.last.StateMask&win32.NIS_HIDDEN == 0 || f.last.Flags&win32.NIF_STATE == 0 {
		t.Fatalf("not hidden: %+v", f.last.State)
	}
	st.o.Status = Active
	st.update()
	if f.last.State != 0 || f.last.StateMask != win32.NIS_HIDDEN {
		t.Fatal("still hidden")
	}
	st.setIcons(func() { st.o.AttentionIcon = "alert" })
	normal := f.last.Icon
	st.o.Status = NeedsAttention
	st.update()
	if f.live[f.last.Icon] != "name:alert" || f.last.Icon == normal {
		t.Fatal("attention icon not shown")
	}
	// Icons are replaced, not leaked: two live (normal and attention).
	if len(f.live) != 2 {
		t.Fatalf("live icons %v", f.live)
	}
	st.setIcons(func() { st.o.Image = image.NewNRGBA(image.Rect(0, 0, 1, 1)) })
	if len(f.live) != 2 {
		t.Fatalf("live icons %v", f.live)
	}
}

func TestShellTaskbarCreated(t *testing.T) {
	st, f := newShellTray(t, Options{Tooltip: "x"})
	before := len(f.live)
	if _, ok := st.handle(0xC123, 0, 0); ok {
		t.Fatal("TaskbarCreated must reach DefWindowProc too")
	}
	got := f.calls[len(f.calls)-2:]
	if !reflect.DeepEqual(got, []uint32{win32.NIM_ADD, win32.NIM_SETVERSION}) || !st.added {
		t.Fatalf("not re-added: %v", f.calls)
	}
	if len(f.live) != before || tip(&f.last) != "x" {
		t.Fatalf("icons %v tip %q", f.live, tip(&f.last))
	}
}

func TestShellClicks(t *testing.T) {
	var got []string
	log := func(s string) func() { return func() { got = append(got, s) } }
	o := Options{
		OnActivate:          log("activate"),
		OnSecondaryActivate: log("secondary"),
		Menu:                []*MenuItem{{Label: "Open", OnClick: log("open")}},
	}
	st, f := newShellTray(t, o)
	callback(st, win32.NIN_SELECT, 10, 20)
	callback(st, win32.NIN_KEYSELECT, 10, 20)
	callback(st, win32.WM_MBUTTONUP, 10, 20)
	callback(st, win32.WM_MOUSEMOVE, 10, 20)
	if !reflect.DeepEqual(got, []string{"activate", "activate", "secondary"}) || len(f.menus) != 0 {
		t.Fatalf("%v, %d menus", got, len(f.menus))
	}
	got = nil
	f.choose = func(m []shellEntry) uint32 { return m[0].id }
	callback(st, win32.WM_CONTEXTMENU, 10, 20)
	if !reflect.DeepEqual(got, []string{"open"}) {
		t.Fatal(got)
	}
	// Without OnActivate a left click opens the menu.
	st.o.OnActivate = nil
	f.choose = nil
	callback(st, win32.NIN_SELECT, 1, 2)
	if len(f.menus) != 2 {
		t.Fatal("left click did not open the menu")
	}
	// Without a menu a right click activates.
	st.o.OnActivate = log("activate")
	st.setMenu(nil)
	got = nil
	callback(st, win32.WM_CONTEXTMENU, 1, 2)
	if !reflect.DeepEqual(got, []string{"activate"}) || len(f.menus) != 2 {
		t.Fatal(got, len(f.menus))
	}
}

func TestShellMenuEntries(t *testing.T) {
	items := []*MenuItem{
		{Separator: true}, // leading separator dropped
		{Label: "_Open & more"},
		{Label: "A & B"},
		{Label: "Off", Disabled: true},
		{Label: "Gone", Hidden: true},
		{Label: "Check", Check: Checkbox, Checked: true},
		{Separator: true},
		{Separator: true}, // doubled separator dropped
		{Label: "Sub", Submenu: []*MenuItem{
			{Label: "R1", Check: Radio},
			{Label: "R2", Check: Radio, Checked: true},
		}},
		nil,
		{Separator: true}, // trailing separator dropped
	}
	st, _ := newShellTray(t, Options{Menu: items})
	e := st.entries(st.o.Menu)
	type flat struct {
		label string
		flags uint32
		radio bool
		sub   int
	}
	var got []flat
	for _, x := range e {
		got = append(got, flat{x.label, x.flags, x.radio, len(x.sub)})
		if x.flags&win32.MF_POPUP == 0 && x.flags&win32.MF_SEPARATOR == 0 && x.id == 0 {
			t.Errorf("%q has no ID", x.label)
		}
	}
	want := []flat{
		{"&Open && more", 0, false, 0},
		{"A && B", 0, false, 0},
		{"Off", win32.MF_GRAYED, false, 0},
		{"Check", win32.MF_CHECKED, false, 0},
		{"", win32.MF_SEPARATOR, false, 0},
		{"Sub", win32.MF_POPUP, false, 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if s := e[5].sub; s[0].radio || !s[1].radio || s[0].id == 0 || s[0].id == s[1].id {
		t.Fatalf("radio entries %+v", s)
	}
	if mnemonic("a__b_") != "a_b" || mnemonic("_") != "" {
		t.Fatal(mnemonic("a__b_"), mnemonic("_"))
	}
}

func TestShellToggles(t *testing.T) {
	var log []any
	onToggle := func(name string) func(bool) { return func(on bool) { log = append(log, name, on) } }
	items := []*MenuItem{
		{Label: "C", Check: Checkbox, OnToggle: onToggle("C")},
		{Label: "R1", Check: Radio, Checked: true, OnToggle: onToggle("R1")},
		{Label: "R2", Check: Radio, OnToggle: onToggle("R2"), OnClick: func() { log = append(log, "R2 click") }},
		{Label: "D", Disabled: true, OnClick: func() { log = append(log, "disabled ran") }},
	}
	st, f := newShellTray(t, Options{Menu: items})
	pick := func(label string) {
		f.choose = func(m []shellEntry) uint32 {
			for _, e := range m {
				if e.label == label {
					return e.id
				}
			}
			t.Fatalf("no %q", label)
			return 0
		}
		callback(st, win32.WM_CONTEXTMENU, 0, 0)
	}
	pick("C")
	pick("R2")
	pick("R2") // already selected: no toggles, still a click
	pick("D")
	want := []any{"C", true, "R1", false, "R2", true, "R2 click", "R2 click"}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("%v", log)
	}
	// The next menu shows the new states; the caller's items are unchanged.
	m := f.menus[len(f.menus)-1]
	if m[0].flags&win32.MF_CHECKED == 0 || m[1].radio || !m[2].radio {
		t.Fatalf("%+v", m)
	}
	if items[0].Checked || !items[1].Checked {
		t.Fatal("caller's items changed")
	}
}

// A choice from a menu that SetMenu replaced while it showed, and could
// not change where it is, runs the item the user saw, never one of the
// new menu (#390, #339).
func TestShellReplacedWhileShown(t *testing.T) {
	var log []any
	old := []*MenuItem{
		{Label: "Quit", OnClick: func() { log = append(log, "quit") }},
		{Label: "R1", Check: Radio, Checked: true, OnToggle: func(on bool) { log = append(log, "R1", on) }},
		{Label: "R2", Check: Radio, OnToggle: func(on bool) { log = append(log, "R2", on) }},
	}
	wrong := func() { t.Error("an item of the new menu ran") }
	for pick := range old {
		st, f := newShellTray(t, Options{Menu: old})
		f.choose = func(m []shellEntry) uint32 {
			st.setMenu(copyMenu([]*MenuItem{{Label: "A", OnClick: wrong}, {Label: "B", OnClick: wrong}}))
			return m[pick].id
		}
		callback(st, win32.WM_CONTEXTMENU, 0, 0)
	}
	want := []any{"quit", "R1", false, "R2", true}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("got %v, want %v", log, want)
	}
}

// menuLog is a menu and an OnMenu that write what runs to one log.
type menuLog []string

func (l *menuLog) item(label string) *MenuItem {
	return &MenuItem{Label: label, OnClick: func() { *l = append(*l, label) }}
}

func (l *menuLog) onMenu(open bool) {
	*l = append(*l, map[bool]string{true: "open", false: "closed"}[open])
}

func (l *menuLog) check(t *testing.T, want ...string) {
	t.Helper()
	if !reflect.DeepEqual([]string(*l), want) {
		t.Errorf("ran %q, want %q", *l, want)
	}
	*l = nil
}

func labels(m []shellEntry) []string {
	var out []string
	for _, e := range m {
		out = append(out, e.label)
	}
	return out
}

func TestShellOnMenu(t *testing.T) {
	var log menuLog
	box := &MenuItem{Label: "Box", Check: Checkbox, OnToggle: func(bool) { log = append(log, "toggled") }}
	st, f := newShellTray(t, Options{OnMenu: log.onMenu, Menu: []*MenuItem{log.item("Item"), box}})
	f.choose = func(m []shellEntry) uint32 {
		log = append(log, "popup")
		return m[0].id
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "open", "popup", "closed", "Item")
	f.choose = func(m []shellEntry) uint32 { return m[1].id }
	callback(st, win32.NIN_SELECT, 1, 1)
	log.check(t, "open", "closed", "toggled")
	f.choose = nil // dismissed
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "open", "closed")
	// Without a menu OnMenu does not run.
	st.setMenu(nil)
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	callback(st, win32.NIN_SELECT, 1, 1)
	log.check(t)
}

// What SetMenu is given in OnMenu(true) is in the menu that opens,
// whatever its shape.
func TestShellSetMenuAsItOpens(t *testing.T) {
	var log menuLog
	var st *shellTray
	var next []*MenuItem
	st, f := newShellTray(t, Options{Menu: []*MenuItem{log.item("Old")}, OnMenu: func(open bool) {
		log.onMenu(open)
		if open {
			st.pending.put(copyMenu(next)) // as SetMenu does
		}
	}})
	next = []*MenuItem{log.item("New"), {Separator: true}, log.item("More")}
	f.choose = func(m []shellEntry) uint32 { return m[2].id }
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	if len(f.menus) != 1 || !reflect.DeepEqual(labels(f.menus[0]), []string{"New", "", "More"}) {
		t.Fatalf("menus %+v", f.menus)
	}
	log.check(t, "open", "closed", "More")
	if len(f.refreshed) != 0 {
		t.Errorf("refreshed %v", f.refreshed)
	}
	st.applyPending() // the posted function finds nothing left

	// Nothing left to show: no popup.
	next = []*MenuItem{{Label: "Gone", Hidden: true}}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "open", "closed")
	if len(f.menus) != 1 {
		t.Errorf("menus %+v", f.menus)
	}
}

// A menu of the same shape changes the open one, and its items run.
func TestShellRefresh(t *testing.T) {
	var log menuLog
	menu := func(prefix, mid string) []*MenuItem {
		return []*MenuItem{
			log.item(prefix + "1"),
			{Separator: true},
			{Label: "Sub", Submenu: []*MenuItem{log.item(mid)}},
		}
	}
	st, f := newShellTray(t, Options{Menu: menu("a", "deep a")})
	var first, last uint32
	f.choose = func(m []shellEntry) uint32 {
		first = m[2].sub[0].id
		st.setMenu(copyMenu(menu("b", "deep b")))
		if got := f.shown[0].label + " " + f.shown[2].sub[0].label; got != "b1 deep b" {
			t.Errorf("shown %q", got)
		}
		st.setMenu(copyMenu(menu("b", "deep b"))) // the same again: only new IDs
		last = f.shown[2].sub[0].id
		return last
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "deep b")
	if !reflect.DeepEqual(f.refreshed, []bool{true, false}) {
		t.Errorf("refreshes repaint %v, want true, false", f.refreshed)
	}
	if first == last {
		t.Error("IDs not renewed")
	}
	// Once the menu is closed, SetMenu only keeps the menu.
	st.setMenu(copyMenu(menu("c", "deep c")))
	if len(f.refreshed) != 2 {
		t.Errorf("refreshed %v", f.refreshed)
	}
}

// A menu of another shape leaves the open one; a click runs what the user
// sees, which may be a menu that replaced the first one shown.
func TestShellRefreshOtherShape(t *testing.T) {
	var log menuLog
	a := []*MenuItem{log.item("a")}
	b := []*MenuItem{log.item("b")}
	others := [][]*MenuItem{
		{log.item("c"), log.item("c2")},
		{{Label: "c", Submenu: []*MenuItem{log.item("c2")}}},
		{{Separator: true}},
		nil,
	}
	for _, c := range others {
		for _, shown := range [][]*MenuItem{a, b} {
			st, f := newShellTray(t, Options{Menu: a})
			f.choose = func(m []shellEntry) uint32 {
				st.setMenu(copyMenu(shown))
				st.setMenu(copyMenu(c))
				return f.shown[0].id
			}
			callback(st, win32.WM_CONTEXTMENU, 1, 1)
			log.check(t, shown[0].Label)
			if len(f.refreshed) != 1 {
				t.Errorf("refreshed %v", f.refreshed)
			}
		}
	}
	// A submenu that gains an item is another shape.
	sub := func(n int) []*MenuItem {
		it := &MenuItem{Label: "Sub"}
		for range n {
			it.Submenu = append(it.Submenu, log.item("x"))
		}
		return []*MenuItem{it}
	}
	st, f := newShellTray(t, Options{Menu: sub(1)})
	f.choose = func([]shellEntry) uint32 {
		st.setMenu(copyMenu(sub(2)))
		return 0
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	if len(f.refreshed) != 0 {
		t.Errorf("refreshed %v", f.refreshed)
	}
}

func TestShellCloseMenu(t *testing.T) {
	var log menuLog
	st, f := newShellTray(t, Options{OnMenu: log.onMenu, Menu: []*MenuItem{log.item("Item")}})
	st.closeMenu() // nothing shows
	f.choose = func([]shellEntry) uint32 {
		st.closeMenu()
		return 0
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	st.closeMenu()
	if f.ended != 1 {
		t.Errorf("endMenu ran %d times", f.ended)
	}
	log.check(t, "open", "closed")
}

// Close while the menu shows closes it, and nothing runs afterwards.
func TestShellRemoveWhileShown(t *testing.T) {
	var log menuLog
	st, f := newShellTray(t, Options{OnMenu: log.onMenu, Menu: []*MenuItem{log.item("Item")}})
	f.choose = func(m []shellEntry) uint32 {
		st.remove()
		return m[0].id
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "open")
	if f.ended != 1 {
		t.Errorf("endMenu ran %d times", f.ended)
	}
}

// Another click on the icon while the menu shows, or while OnMenu runs a
// message loop, opens no second menu: OnMenu's calls take turns.
func TestShellOneMenuAtATime(t *testing.T) {
	var log menuLog
	var st *shellTray
	st, f := newShellTray(t, Options{Menu: []*MenuItem{log.item("Item")}, OnMenu: func(open bool) {
		log.onMenu(open)
		if open {
			callback(st, win32.WM_CONTEXTMENU, 1, 1)
		}
	}})
	f.choose = func([]shellEntry) uint32 {
		f.choose = nil
		callback(st, win32.WM_CONTEXTMENU, 1, 1)
		return 0
	}
	callback(st, win32.WM_CONTEXTMENU, 1, 1)
	log.check(t, "open", "closed")
	if len(f.menus) != 1 {
		t.Errorf("%d menus", len(f.menus))
	}
}

// shellRetries sets the pause between tries for a test; an hour means
// that only TaskbarCreated can end the wait.
func shellRetries(t *testing.T, d time.Duration) {
	a, b := shellRetry, shellRetryMax
	shellRetry, shellRetryMax = d, d
	t.Cleanup(func() { shellRetry, shellRetryMax = a, b })
}

// refusedTray is a tray whose shell refused the icon, and call, which
// stands in for the window's thread.
func refusedTray(t *testing.T) (*shellTray, *fakeShell, func(func() error) error) {
	t.Helper()
	f := newFakeShell()
	f.fail = errors.New("no taskbar")
	st := &shellTray{api: f, hwnd: 7, taskbarMsg: 0xC123, restarted: make(chan struct{}, 1)}
	var mu sync.Mutex
	call := func(fn func() error) error {
		mu.Lock()
		defer mu.Unlock()
		return fn()
	}
	if call(st.add) == nil {
		t.Fatal("add succeeded")
	}
	return st, f, call
}

func TestShellWaitRetries(t *testing.T) {
	shellRetries(t, time.Millisecond)
	st, f, call := refusedTray(t)
	tries := 0
	err := st.waitAdded(context.Background(), func(fn func() error) error {
		if tries++; tries == 3 {
			f.fail = nil
		}
		return call(fn)
	})
	if err != nil || tries != 3 || !st.added {
		t.Fatalf("%v after %d tries", err, tries)
	}
	if want := []uint32{win32.NIM_DELETE, win32.NIM_ADD, win32.NIM_SETVERSION}; !reflect.DeepEqual(f.calls, want) {
		t.Errorf("calls %v, want %v", f.calls, want)
	}
	if len(f.live) != 1 {
		t.Errorf("icons %v", f.live)
	}
}

func TestShellWaitTaskbarCreated(t *testing.T) {
	for _, early := range []bool{true, false} {
		shellRetries(t, time.Hour)
		st, f, call := refusedTray(t)
		taskbar := func() {
			_ = call(func() error {
				f.fail = nil
				st.handle(0xC123, 0, 0)
				return nil
			})
		}
		done := make(chan error, 1)
		if early { // between the first try and the wait
			taskbar()
		}
		go func() { done <- st.waitAdded(context.Background(), call) }()
		if !early {
			taskbar()
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("still waiting (early %v)", early)
		}
		if want := []uint32{win32.NIM_ADD, win32.NIM_SETVERSION}; !reflect.DeepEqual(f.calls, want) {
			t.Errorf("early %v: calls %v, want %v", early, f.calls, want)
		}
	}
}

func TestShellWaitEnds(t *testing.T) {
	shellRetries(t, time.Millisecond)
	st, _, call := refusedTray(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := st.waitAdded(ctx, call); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	gone := func(func() error) error { return errWindowGone }
	if err := st.waitAdded(context.Background(), gone); err != errWindowGone {
		t.Errorf("got %v", err)
	}
}

// busyShell takes the first NIM_ADD and reports that it failed, and then
// refuses to add the icon twice.
type busyShell struct {
	*fakeShell
	there bool
}

func (b *busyShell) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	switch {
	case msg == win32.NIM_DELETE:
		b.there = false
	case msg == win32.NIM_ADD && b.there:
		return errors.New("there already")
	case msg == win32.NIM_ADD:
		b.there = true
		if len(b.calls) == 0 {
			b.calls = append(b.calls, msg)
			return errors.New("timed out")
		}
	}
	return b.fakeShell.notifyIcon(msg, nid)
}

func TestShellWaitIconAlreadyThere(t *testing.T) {
	shellRetries(t, time.Millisecond)
	b := &busyShell{fakeShell: newFakeShell()}
	st := &shellTray{api: b}
	if st.add() == nil {
		t.Fatal("add succeeded")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := st.waitAdded(ctx, func(f func() error) error { return f() }); err != nil {
		t.Fatal(err)
	}
}
