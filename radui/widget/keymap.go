package widget

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/window"
)

// SavedKeymap is the shortcuts the user changed in a Keymap, as
// Keymap.State captures them, to keep between launches. It is plain
// data with toml tags, so it can be a field of an app's settings struct
// and saved with radlib's app/settings, as SavedState is (see
// ExampleKeymap). The zero SavedKeymap changes nothing.
//
// A file is user input: Keymap.Restore ignores what does not fit (an
// unknown action id, a shortcut it cannot read, lists and texts past
// MaxSavedShortcuts and MaxShortcutLen) rather than failing.
type SavedKeymap struct {
	// Shortcuts maps an action's id to its shortcuts, written as
	// Action.SetShortcuts takes them ("Primary+Shift+S"). Only actions
	// whose shortcuts differ from their defaults are kept; an empty
	// list is an action the user took every shortcut from.
	Shortcuts map[string][]string `toml:"shortcuts"`
}

// Limits on what Keymap.Restore takes from a SavedKeymap: an action
// with more than MaxSavedShortcuts shortcuts keeps its defaults, and a
// shortcut longer than MaxShortcutLen bytes is dropped.
const (
	MaxSavedShortcuts = 16
	MaxShortcutLen    = 64
)

// Keymap is the set of an app's actions whose shortcuts the user may
// change, with the shortcuts each had when the Keymap was made as its
// defaults. Change shortcuts with Set, Reset and ResetAll (or let a
// ShortcutEditor do it), save the changes with State and bring them
// back at the next launch with Restore. The actions' shortcuts change
// at once wherever the actions are shown or registered (Root.AddActions,
// menus, buttons, the command palette).
//
// Shortcuts are compared by the key and modifiers they stand for, not
// by how they are written: "Ctrl+S" and "Primary+S" are the same on
// Linux and Windows. Shortcuts the user records are written with
// Primary for the platform's main modifier (Command on macOS, Control
// elsewhere; see ShortcutOf), so a keymap saved on one platform means
// the same keys on another.
//
// Use a Keymap on the UI goroutine, like its actions.
type Keymap struct {
	// OnChange is called after Set, Reset or ResetAll changed an
	// action's shortcuts, for example to save State in the app's
	// settings. It is called for any such change, the app's own calls
	// included, not only the user's edits in a ShortcutEditor (see
	// ShortcutEditor.OnChange for those). Restore does not call it.
	OnChange func()

	entries []keymapEntry
}

type keymapEntry struct {
	act *Action
	def []string // the shortcuts the action had when NewKeymap saw it
}

// NewKeymap returns a keymap of actions, in order, taking each action's
// current shortcuts as its defaults: set the defaults before calling
// it. An action with no id is left out, since its changes could not be
// saved, and so are nil actions and every action after the first with
// a given id.
func NewKeymap(actions ...*Action) *Keymap {
	k := &Keymap{}
	for _, a := range actions {
		if a == nil || a.id == "" || k.find(a.id) >= 0 {
			continue
		}
		k.entries = append(k.entries, keymapEntry{act: a, def: slices.Clone(a.shortcuts)})
	}
	return k
}

// find returns the index of the entry with id, or -1.
func (k *Keymap) find(id string) int {
	for i, e := range k.entries {
		if e.act.id == id {
			return i
		}
	}
	return -1
}

// entry returns a's entry, or nil when a is not in the keymap.
func (k *Keymap) entry(a *Action) *keymapEntry {
	for i := range k.entries {
		if k.entries[i].act == a {
			return &k.entries[i]
		}
	}
	return nil
}

// Actions returns the keymap's actions in order. The slice is a copy.
func (k *Keymap) Actions() []*Action {
	out := make([]*Action, len(k.entries))
	for i, e := range k.entries {
		out[i] = e.act
	}
	return out
}

// Defaults returns a's default shortcuts, or nil when a is not in the
// keymap.
func (k *Keymap) Defaults(a *Action) []string {
	if e := k.entry(a); e != nil {
		return slices.Clone(e.def)
	}
	return nil
}

// IsDefault reports whether a's shortcuts are its defaults, in the same
// order. It is true for an action not in the keymap.
func (k *Keymap) IsDefault(a *Action) bool {
	e := k.entry(a)
	return e == nil || sameShortcuts(a.shortcuts, e.def)
}

// Set gives a, which must be in the keymap, the shortcuts given, in the
// form Action.SetShortcuts takes, and calls OnChange. It does nothing
// for an action not in the keymap, or when a already has them.
func (k *Keymap) Set(a *Action, shortcuts ...string) {
	if k.entry(a) == nil || slices.Equal(a.shortcuts, shortcuts) {
		return
	}
	a.SetShortcuts(shortcuts...)
	k.changed()
}

// Reset gives a its default shortcuts back, calling OnChange when that
// changed them.
func (k *Keymap) Reset(a *Action) {
	if e := k.entry(a); e != nil {
		k.Set(a, e.def...)
	}
}

// ResetAll gives every action its default shortcuts back, calling
// OnChange once when that changed any.
func (k *Keymap) ResetAll() {
	changed := false
	for _, e := range k.entries {
		if !slices.Equal(e.act.shortcuts, e.def) {
			e.act.SetShortcuts(e.def...)
			changed = true
		}
	}
	if changed {
		k.changed()
	}
}

func (k *Keymap) changed() {
	if k.OnChange != nil {
		k.OnChange()
	}
}

// Conflicts returns the other actions of the keymap that share one of
// a's shortcuts, in keymap order. A key press runs only one of them
// (see Root.AddActions), so a ShortcutEditor marks them for the user to
// sort out. Only the keymap's actions are checked: not actions outside
// it, nor keys that widgets handle themselves, such as Ctrl+C in a
// text field.
func (k *Keymap) Conflicts(a *Action) []*Action {
	if a == nil {
		return nil
	}
	var out []*Action
	for _, e := range k.entries {
		if e.act != a && shareKey(a, e.act) {
			out = append(out, e.act)
		}
	}
	return out
}

// Using returns the actions of the keymap that have shortcut, compared
// by key and modifiers ("Ctrl+S" finds an action with "Primary+S" on
// Linux), in keymap order. It returns nil for a shortcut
// window.ParseShortcut cannot read.
func (k *Keymap) Using(shortcut string) []*Action {
	sc, err := window.ParseShortcut(shortcut)
	if err != nil {
		return nil
	}
	var out []*Action
	for _, e := range k.entries {
		if slices.ContainsFunc(e.act.keys, func(o window.Shortcut) bool { return sameKey(o, sc) }) {
			out = append(out, e.act)
		}
	}
	return out
}

// State returns the shortcuts of the actions whose shortcuts are not
// their defaults, to save and pass to Restore at the next launch.
func (k *Keymap) State() SavedKeymap {
	var s SavedKeymap
	for _, e := range k.entries {
		if sameShortcuts(e.act.shortcuts, e.def) {
			continue
		}
		if s.Shortcuts == nil {
			s.Shortcuts = map[string][]string{}
		}
		s.Shortcuts[e.act.id] = append([]string{}, e.act.shortcuts...)
	}
	return s
}

// Restore sets the actions' shortcuts from saved, as State captured
// them; actions saved has nothing for keep their defaults. It does not
// call OnChange. Since a file is user input, it ignores ids that name
// no action of the keymap, drops shortcuts that window.ParseShortcut
// cannot read or that are longer than MaxShortcutLen, and keeps an
// action's defaults when its list is longer than MaxSavedShortcuts or
// none of a non-empty list could be read.
func (k *Keymap) Restore(saved SavedKeymap) {
	for _, e := range k.entries {
		list, ok := saved.Shortcuts[e.act.id]
		good := e.def
		if ok && len(list) <= MaxSavedShortcuts {
			good = restoreList(list, e.def)
		}
		if !slices.Equal(e.act.shortcuts, good) {
			e.act.SetShortcuts(good...)
		}
	}
}

// restoreList returns the shortcuts of list that can be read, or def
// when list is not empty and none can.
func restoreList(list, def []string) []string {
	good := []string{}
	for _, s := range list {
		if len(s) > MaxShortcutLen {
			continue
		}
		if _, err := window.ParseShortcut(s); err == nil {
			good = append(good, strings.TrimSpace(s))
		}
	}
	if len(list) > 0 && len(good) == 0 {
		return def
	}
	return good
}

// sameKey reports whether two parsed shortcuts are the same key and
// modifiers. "Ctrl++" and "Ctrl+=" are the same: both match Ctrl+=.
func sameKey(a, b window.Shortcut) bool {
	return a.Key != window.KeyUnknown && a.Key == b.Key && a.Mods == b.Mods
}

// shareKey reports whether actions a and b have a shortcut in common.
func shareKey(a, b *Action) bool {
	for _, x := range a.keys {
		for _, y := range b.keys {
			if sameKey(x, y) {
				return true
			}
		}
	}
	return false
}

// sameShortcuts reports whether two shortcut lists stand for the same
// keys in the same order: read with window.ParseShortcut, or compared
// as written when they cannot be read.
func sameShortcuts(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, ex := window.ParseShortcut(a[i])
		y, ey := window.ParseShortcut(b[i])
		switch {
		case ex != nil || ey != nil:
			if a[i] != b[i] {
				return false
			}
		case x != y:
			return false
		}
	}
	return true
}

// ShortcutOf returns the shortcut a key press makes, written as
// Action.SetShortcuts takes it, with Primary for the platform's main
// modifier: Command-S on macOS and Control-S elsewhere both give
// "Primary+S". Control on macOS is "Ctrl", and the Super (Windows) key
// elsewhere is "Super". Caps Lock and Num Lock are ignored. It reports
// false for a release, a modifier key alone (Shift, Control, Alt,
// Super, Caps Lock, Num Lock) and an unknown key, which make no
// shortcut. A ShortcutEditor records shortcuts with it.
func ShortcutOf(e *KeyEvent) (string, bool) {
	if e == nil || !e.Pressed || !shortcutKey(e.Key) {
		return "", false
	}
	return shortcutSpec(e.Mods, e.Key, macKeys), true
}

// shortcutKey reports whether k can be the key of a recorded shortcut.
func shortcutKey(k window.Key) bool {
	switch k {
	case window.KeyUnknown, window.KeyCapsLock, window.KeyNumLock, window.KeyScrollLock,
		window.KeyLeftShift, window.KeyRightShift, window.KeyLeftCtrl, window.KeyRightCtrl,
		window.KeyLeftAlt, window.KeyRightAlt, window.KeyLeftSuper, window.KeyRightSuper:
		return false
	}
	return k > window.KeyUnknown && !strings.HasPrefix(k.String(), "Key(")
}

// shortcutSpec writes mods and k as ParseShortcut reads them, with
// Primary for the main modifier of macOS (mac) or of Linux and Windows.
func shortcutSpec(mods window.Mods, k window.Key, mac bool) string {
	primary := window.ModCtrl
	if mac {
		primary = window.ModSuper
	}
	var b strings.Builder
	for _, m := range [...]struct {
		m window.Mods
		s string
	}{{primary, "Primary"}, {window.ModCtrl, "Ctrl"}, {window.ModAlt, "Alt"}, {window.ModShift, "Shift"}, {window.ModSuper, "Super"}} {
		if mods&m.m != 0 {
			mods &^= m.m
			b.WriteString(m.s)
			b.WriteByte('+')
		}
	}
	b.WriteString(k.String())
	return b.String()
}
