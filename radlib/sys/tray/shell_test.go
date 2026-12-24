package tray

import (
	"errors"
	"image"
	"reflect"
	"testing"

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
	if f.choose == nil {
		return 0
	}
	return f.choose(m)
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

// A choice from a menu that SetMenu replaced while it showed runs the
// item the user saw, never one of the new menu (#390, #339).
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
			st.setMenu(copyMenu([]*MenuItem{{Label: "A", OnClick: wrong}, {Label: "B", OnClick: wrong}, {Label: "C", OnClick: wrong}}))
			return m[pick].id
		}
		callback(st, win32.WM_CONTEXTMENU, 0, 0)
	}
	want := []any{"quit", "R1", false, "R2", true}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("got %v, want %v", log, want)
	}
}
