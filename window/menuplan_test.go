package window

import (
	"fmt"
	"strings"
	"testing"
)

func TestKeyEquivalent(t *testing.T) {
	cmd := func(k Key) Shortcut { return Shortcut{Mods: ModSuper, Key: k} }
	tests := []struct {
		sc   Shortcut
		key  string
		mask uint64
		ok   bool
	}{
		{Shortcut{}, "", 0, false},
		{cmd(KeyS), "s", nsCommand, true},
		{Shortcut{Mods: ModSuper | ModShift, Key: KeyZ}, "z", nsCommand | nsShift, true},
		{Shortcut{Mods: ModCtrl | ModAlt | ModSuper, Key: KeyF}, "f", nsCommand | nsControl | nsOption, true},
		{cmd(Key7), "7", nsCommand, true},
		{cmd(KeyComma), ",", nsCommand, true},
		{cmd(KeyEqual), "=", nsCommand, true},
		{Shortcut{Mods: ModSuper, Key: KeyEqual, Plus: true}, "+", nsCommand, true},
		{cmd(KeyLeftBracket), "[", nsCommand, true},
		{cmd(KeyBackslash), "\\", nsCommand, true},
		{cmd(KeyGrave), "`", nsCommand, true},
		{Shortcut{Key: KeyF5}, "", 0, true},
		{cmd(KeyF1), "", nsCommand, true},
		{cmd(KeyF24), "", nsCommand, true},
		{cmd(KeyBackspace), "\b", nsCommand, true},
		{cmd(KeyDelete), "", nsCommand, true},
		{cmd(KeyEnter), "\r", nsCommand, true},
		{cmd(KeyEscape), "\x1b", nsCommand, true},
		{cmd(KeySpace), " ", nsCommand, true},
		{Shortcut{Mods: ModCtrl, Key: KeyTab}, "\t", nsControl, true},
		{cmd(KeyUp), "", nsCommand, true},
		{cmd(KeyRight), "", nsCommand, true},
		{cmd(KeyPageDown), "", nsCommand, true},
		{cmd(KeyHome), "", nsCommand, true},
		{cmd(KeyKPAdd), "", 0, false},
		{cmd(KeyKP1), "", 0, false},
		{cmd(KeyLeftShift), "", 0, false},
		{cmd(KeyCapsLock), "", 0, false},
	}
	for _, tt := range tests {
		key, mask, ok := keyEquivalent(tt.sc)
		if key != tt.key || mask != tt.mask || ok != tt.ok {
			t.Errorf("keyEquivalent(%+v) = %q, %#x, %v; want %q, %#x, %v", tt.sc, key, mask, ok, tt.key, tt.mask, tt.ok)
		}
	}
	// Every letter and digit maps to its lower-case character.
	for k := KeyA; k <= KeyZ; k++ {
		if key, _, _ := keyEquivalent(cmd(k)); key != strings.ToLower(k.String()) {
			t.Errorf("%v: %q", k, key)
		}
	}
	// The macOS parse of "Primary+…" gives Command.
	sc, ok := parseShortcutFor("Primary+Shift+S", true)
	if key, mask, _ := keyEquivalent(sc); !ok || key != "s" || mask != nsCommand|nsShift {
		t.Errorf("Primary+Shift+S on macOS = %q %#x", key, mask)
	}
}

// dump writes a plan one item per line, indented by depth: the title,
// then [key mask] for a key equivalent, the action, the ID of an app
// item, and markers for disabled, checked and special submenus.
func dump(items []nativeItem) string {
	var sb strings.Builder
	var walk func(items []nativeItem, depth int)
	walk = func(items []nativeItem, depth int) {
		for _, it := range items {
			sb.WriteString(strings.Repeat("  ", depth))
			if it.separator {
				sb.WriteString("---\n")
				continue
			}
			sb.WriteString(it.title)
			if it.key != "" {
				fmt.Fprintf(&sb, " [%q %s]", it.key, maskString(it.mask))
			}
			names := [...]string{"", "app", "about", "hide", "hideOthers", "showAll", "quit", "minimize", "zoom", "close", "emoji"}
			if it.act != actNone {
				sb.WriteString(" " + names[it.act])
			}
			if it.act == actApp {
				fmt.Fprintf(&sb, "#%d", it.id)
			}
			if it.disabled {
				sb.WriteString(" disabled")
			}
			if it.checked {
				sb.WriteString(" checked")
			}
			switch it.special {
			case specialServices:
				sb.WriteString(" (services)")
			case specialWindows:
				sb.WriteString(" (windows)")
			case specialHelp:
				sb.WriteString(" (help)")
			}
			sb.WriteString("\n")
			walk(it.sub, depth+1)
		}
	}
	walk(items, 0)
	return sb.String()
}

func maskString(m uint64) string {
	s := ""
	for _, f := range []struct {
		bit  uint64
		name string
	}{{nsControl, "⌃"}, {nsOption, "⌥"}, {nsShift, "⇧"}, {nsCommand, "⌘"}} {
		if m&f.bit != 0 {
			s += f.name
		}
	}
	return s
}

func checkPlan(t *testing.T, got []nativeItem, want string) {
	t.Helper()
	want = strings.TrimLeft(want, "\n")
	if g := dump(got); g != want {
		t.Errorf("plan:\n%s\nwant:\n%s", g, want)
	}
}

func TestPlanMenuBarDefault(t *testing.T) {
	checkPlan(t, planMenuBar("Feed", nil), `
Feed
  About Feed about
  ---
  Services (services)
  ---
  Hide Feed ["h" ⌘] hide
  Hide Others ["h" ⌥⌘] hideOthers
  Show All showAll
  ---
  Quit Feed ["q" ⌘] quit
Edit
  Emoji & Symbols [" " ⌃⌘] emoji
Window (windows)
  Minimize ["m" ⌘] minimize
  Zoom zoom
  Close ["w" ⌘] close
`)
}

func TestPlanMenuBarApp(t *testing.T) {
	cmd := func(k Key) Shortcut { return Shortcut{Mods: ModSuper, Key: k} }
	menus := []MenuItem{
		{Label: "File", Submenu: []MenuItem{
			{Label: "New", ID: 1, Shortcut: cmd(KeyN)},
			{Separator: true},
			{Label: "Settings…", ID: 2, Role: MenuRoleSettings},
			{Separator: true},
			{Label: "Quit", ID: 3, Role: MenuRoleQuit, Shortcut: cmd(KeyQ)},
		}},
		{Label: "View", Submenu: []MenuItem{
			{Label: "Wrap", ID: 4, Checked: true},
			{Label: "Zoom", Submenu: []MenuItem{
				{Label: "In", ID: 5, Shortcut: Shortcut{Mods: ModSuper, Key: KeyEqual, Plus: true}},
				{Label: "Pad", ID: 6, Shortcut: cmd(KeyKPAdd)},
			}},
			{Label: "Hide Sidebar", ID: 7, Shortcut: cmd(KeyH), Disabled: true},
		}},
		{Label: "Tools", Submenu: []MenuItem{{Label: "About", ID: 8, Role: MenuRoleAbout}}},
		{Label: "Empty"},
		{Label: "Help", Submenu: []MenuItem{{Label: "Manual", ID: 9}}},
	}
	checkPlan(t, planMenuBar("Feed", menus), `
Feed
  About Feed app#8
  ---
  Settings… ["," ⌘] app#2
  ---
  Services (services)
  ---
  Hide Feed hide
  Hide Others ["h" ⌥⌘] hideOthers
  Show All showAll
  ---
  Quit Feed ["q" ⌘] app#3
File
  New ["n" ⌘] app#1
Edit
  Emoji & Symbols [" " ⌃⌘] emoji
View
  Wrap app#4 checked
  Zoom
    In ["+" ⌘] app#5
    Pad app#6
  Hide Sidebar ["h" ⌘] app#7 disabled
Window (windows)
  Minimize ["m" ⌘] minimize
  Zoom zoom
  Close ["w" ⌘] close
Help (help)
  Manual app#9
`)
}

func TestPlanMenuBarStandardMenus(t *testing.T) {
	cmd := func(k Key) Shortcut { return Shortcut{Mods: ModSuper, Key: k} }
	menus := []MenuItem{
		{Label: "Edit", Submenu: []MenuItem{{Label: "Undo", ID: 1, Shortcut: cmd(KeyZ)}}},
		{Label: "Window", Submenu: []MenuItem{{Label: "Close Tab", ID: 2, Shortcut: cmd(KeyW)}}},
		{Label: "File", Submenu: []MenuItem{{Label: "Quit", ID: 3, Shortcut: cmd(KeyQ)}, {Label: "Prefs", ID: 4, Role: MenuRoleSettings, Shortcut: cmd(KeyComma)}, {Label: "More", ID: 5, Role: MenuRoleSettings}}},
	}
	// The app's Edit and Window menus get the standard items; the
	// app's Command-W and Command-Q (not a Quit role) take those keys
	// from Close and Quit; only the first Settings item would get
	// Command-Comma, and it has its own.
	checkPlan(t, planMenuBar("X", menus), `
X
  About X about
  ---
  Prefs ["," ⌘] app#4
  More app#5
  ---
  Services (services)
  ---
  Hide X ["h" ⌘] hide
  Hide Others ["h" ⌥⌘] hideOthers
  Show All showAll
  ---
  Quit X quit
Edit
  Undo ["z" ⌘] app#1
  ---
  Emoji & Symbols [" " ⌃⌘] emoji
Window (windows)
  Minimize ["m" ⌘] minimize
  Zoom zoom
  Close close
  ---
  Close Tab ["w" ⌘] app#2
File
  Quit ["q" ⌘] app#3
`)
}

func TestTidySeparators(t *testing.T) {
	s := MenuItem{Separator: true}
	a, b := MenuItem{Label: "a"}, MenuItem{Label: "b"}
	got := tidySeparators([]MenuItem{s, a, s, s, b, s})
	if len(got) != 3 || got[0].Label != "a" || !got[1].Separator || got[2].Label != "b" {
		t.Errorf("tidySeparators = %+v", got)
	}
	if got := tidySeparators([]MenuItem{s, s}); len(got) != 0 {
		t.Errorf("only separators: %+v", got)
	}
}

func TestSameShape(t *testing.T) {
	m := func(label string, disabled, checked bool, key Key) []MenuItem {
		return []MenuItem{{Label: "File", Submenu: []MenuItem{{Label: label, ID: 1, Disabled: disabled, Checked: checked, Shortcut: Shortcut{Mods: ModSuper, Key: key}}}}}
	}
	base := planMenuBar("A", m("Save", false, false, KeyS))
	if !sameShape(base, planMenuBar("A", m("Save As", true, true, KeyS))) {
		t.Error("labels and states changed the shape")
	}
	if sameShape(base, planMenuBar("A", m("Save", false, false, KeyD))) {
		t.Error("a new key equivalent kept the shape")
	}
	if sameShape(base, planMenuBar("A", nil)) {
		t.Error("removing a menu kept the shape")
	}
}

func TestCopyMenu(t *testing.T) {
	in := []MenuItem{{Label: "File", Submenu: []MenuItem{{Label: "a"}}}}
	out := copyMenu(in)
	in[0].Submenu[0].Label = "changed"
	if out[0].Submenu[0].Label != "a" {
		t.Error("copyMenu shares submenus")
	}
	if copyMenu([]MenuItem{}) != nil {
		t.Error("empty menus not nil")
	}
}

func TestSetMenuUnsupported(t *testing.T) {
	// A backend without a native menu bar says so and keeps nothing.
	a := &App{be: noMenuBackend{}}
	w := &Window{app: a}
	if w.SetMenu([]MenuItem{{Label: "File", Submenu: []MenuItem{{Label: "x"}}}}) {
		t.Error("SetMenu reported a native menu bar")
	}
}

type noMenuBackend struct{ backend }
