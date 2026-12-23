package widget

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// keymapTestActions returns save (Primary+S), find (Primary+F, F3) and
// wrap (none), each with an id and label.
func keymapTestActions() (save, find, wrap *Action) {
	save = NewAction("file.save", "Save", nil)
	save.SetShortcuts("Primary+S")
	find = NewAction("edit.find", "Find", nil)
	find.SetShortcuts("Primary+F", "F3")
	wrap = NewAction("view.wrap", "Word Wrap", nil)
	return
}

func TestKeymapSetResetState(t *testing.T) {
	save, find, wrap := keymapTestActions()
	noID := NewAction("", "No ID", nil)
	dup := NewAction("file.save", "Save Again", nil)
	k := NewKeymap(save, nil, noID, find, dup, wrap)
	if got := k.Actions(); !slices.Equal(got, []*Action{save, find, wrap}) {
		t.Fatalf("Actions = %v", got)
	}
	changes := 0
	k.OnChange = func() { changes++ }
	if s := k.State(); s.Shortcuts != nil {
		t.Fatalf("fresh State = %v", s)
	}

	k.Set(save, "Primary+Shift+S")
	k.Set(save, "Primary+Shift+S") // no change, no OnChange
	k.Set(noID, "F9")              // not in the keymap
	k.Set(wrap, "Alt+Z")
	if changes != 2 || noID.shortcut() != "" {
		t.Fatalf("changes %d, noID %q", changes, noID.Shortcuts())
	}
	if k.IsDefault(save) || !k.IsDefault(find) || !k.IsDefault(noID) {
		t.Errorf("IsDefault wrong")
	}
	if d := k.Defaults(find); !slices.Equal(d, []string{"Primary+F", "F3"}) || k.Defaults(noID) != nil {
		t.Errorf("Defaults = %q", d)
	}
	k.Set(find) // the user takes every shortcut away
	st := k.State()
	want := map[string][]string{"file.save": {"Primary+Shift+S"}, "edit.find": {}, "view.wrap": {"Alt+Z"}}
	if len(st.Shortcuts) != len(want) {
		t.Fatalf("State = %v", st.Shortcuts)
	}
	for id, w := range want {
		if g, ok := st.Shortcuts[id]; !ok || !slices.Equal(g, w) {
			t.Errorf("State[%s] = %q, want %q", id, g, w)
		}
	}

	// A shortcut written another way that means the same keys is the
	// default.
	if !macKeys {
		k.Set(save, "Ctrl+S")
		if !k.IsDefault(save) {
			t.Errorf("Ctrl+S is not Primary+S's default on this platform")
		}
	}

	// Restoring the state onto fresh actions gives the same shortcuts.
	s2, f2, w2 := keymapTestActions()
	k2 := NewKeymap(s2, f2, w2)
	n := 0
	k2.OnChange = func() { n++ }
	k2.Restore(st)
	if !slices.Equal(s2.Shortcuts(), []string{"Primary+Shift+S"}) || len(f2.Shortcuts()) != 0 || !slices.Equal(w2.Shortcuts(), []string{"Alt+Z"}) || n != 0 {
		t.Fatalf("restored %q %q %q (OnChange %d)", s2.Shortcuts(), f2.Shortcuts(), w2.Shortcuts(), n)
	}
	// Restoring nothing brings the defaults back.
	k2.Restore(SavedKeymap{})
	if !slices.Equal(f2.Shortcuts(), []string{"Primary+F", "F3"}) || !k2.IsDefault(s2) {
		t.Fatalf("Restore(zero): %q %q", s2.Shortcuts(), f2.Shortcuts())
	}

	changes = 0
	k.Reset(save)
	k.Reset(save)
	if changes != 1 || !k.IsDefault(save) {
		t.Fatalf("Reset: changes %d, %q", changes, save.Shortcuts())
	}
	k.ResetAll()
	k.ResetAll()
	if changes != 2 || k.State().Shortcuts != nil || !slices.Equal(find.Shortcuts(), []string{"Primary+F", "F3"}) {
		t.Fatalf("ResetAll: changes %d, state %v", changes, k.State())
	}
}

func TestKeymapRestoreUntrusted(t *testing.T) {
	save, find, wrap := keymapTestActions()
	k := NewKeymap(save, find, wrap)
	many := make([]string, MaxSavedShortcuts+1)
	for i := range many {
		many[i] = "F1"
	}
	k.Restore(SavedKeymap{Shortcuts: map[string][]string{
		"nope":      {"F1"},
		"file.save": {"not a key", "Ctrl+" + strings.Repeat("A", MaxShortcutLen), " F2 "},
		"edit.find": many,
		"view.wrap": {"bogus", ""},
	}})
	if got := save.Shortcuts(); !slices.Equal(got, []string{"F2"}) {
		t.Errorf("save = %q, want the one readable shortcut", got)
	}
	if got := find.Shortcuts(); !slices.Equal(got, []string{"Primary+F", "F3"}) {
		t.Errorf("find = %q, want defaults for a list over the limit", got)
	}
	if got := wrap.Shortcuts(); len(got) != 0 {
		t.Errorf("wrap = %q, want its (empty) defaults", got)
	}
}

func FuzzKeymapRestore(f *testing.F) {
	f.Add("file.save", "Primary+S", "Ctrl++")
	f.Add("edit.find", "⇧⌘S", "KP+")
	f.Add("view.wrap", "", "Primary+")
	f.Fuzz(func(t *testing.T, id, a, b string) {
		save, find, wrap := keymapTestActions()
		k := NewKeymap(save, find, wrap)
		k.Restore(SavedKeymap{Shortcuts: map[string][]string{id: {a, b}}})
		for _, x := range k.Actions() {
			if len(x.shortcuts) > MaxSavedShortcuts {
				t.Fatalf("%s has %d shortcuts", x.id, len(x.shortcuts))
			}
			for _, s := range x.shortcuts {
				if _, err := window.ParseShortcut(s); err != nil || len(s) > MaxShortcutLen {
					t.Fatalf("%s kept %q", x.id, s)
				}
			}
		}
		k.Conflicts(save)
		k.Using(a)
		st := k.State()
		k2 := NewKeymap(keymapTestActions())
		k2.Restore(st)
		if st2 := k2.State(); len(st2.Shortcuts) != len(st.Shortcuts) {
			t.Fatalf("state does not round-trip: %v then %v", st, st2)
		}
	})
}

func TestKeymapConflicts(t *testing.T) {
	save, find, wrap := keymapTestActions()
	k := NewKeymap(save, find, wrap)
	if c := k.Conflicts(save); len(c) != 0 {
		t.Fatalf("Conflicts = %v", c)
	}
	k.Set(wrap, "F3", "Alt+Z")
	k.Set(save, "Ctrl++")
	if c := k.Conflicts(find); !slices.Equal(c, []*Action{wrap}) {
		t.Errorf("Conflicts(find) = %v", c)
	}
	if c := k.Conflicts(wrap); !slices.Equal(c, []*Action{find}) {
		t.Errorf("Conflicts(wrap) = %v", c)
	}
	if c := k.Conflicts(nil); c != nil {
		t.Errorf("Conflicts(nil) = %v", c)
	}
	if u := k.Using("F3"); !slices.Equal(u, []*Action{find, wrap}) {
		t.Errorf("Using(F3) = %v", u)
	}
	if u := k.Using("Ctrl+="); !slices.Equal(u, []*Action{save}) {
		t.Errorf("Using(Ctrl+=) = %v (Ctrl++ also fires on Ctrl+=)", u)
	}
	if u := k.Using("not a key"); u != nil {
		t.Errorf("Using(bad) = %v", u)
	}
}

func TestShortcutOf(t *testing.T) {
	mods := []window.Mods{0, window.ModShift, window.ModCtrl, window.ModAlt, window.ModSuper,
		window.ModPrimary | window.ModShift, window.ModCtrl | window.ModAlt | window.ModShift | window.ModSuper}
	n := 0
	for k := window.KeyUnknown; k < window.KeyRightSuper+8; k++ {
		for _, m := range mods {
			e := &KeyEvent{Key: k, Pressed: true, Mods: m | window.ModCapsLock}
			s, ok := ShortcutOf(e)
			if ok != shortcutKey(k) {
				t.Fatalf("ShortcutOf(%v) ok %v", k, ok)
			}
			if !ok {
				continue
			}
			n++
			sc, err := window.ParseShortcut(s)
			if err != nil {
				t.Fatalf("ShortcutOf(%v, %v) = %q, which does not parse: %v", k, m, s, err)
			}
			we := window.KeyEvent{Key: k, Pressed: true, Mods: m}
			if !sc.Match(we) || sc.Key != k || sc.Mods != m {
				t.Fatalf("ShortcutOf(%v, %v) = %q parses to %+v", k, m, s, sc)
			}
		}
	}
	if n == 0 {
		t.Fatal("no key made a shortcut")
	}
	for _, k := range []window.Key{window.KeyLeftShift, window.KeyRightCtrl, window.KeyLeftSuper, window.KeyCapsLock, window.KeyUnknown} {
		if s, ok := ShortcutOf(&KeyEvent{Key: k, Pressed: true, Mods: window.ModCtrl}); ok {
			t.Errorf("modifier %v made %q", k, s)
		}
	}
	if _, ok := ShortcutOf(&KeyEvent{Key: window.KeyS, Mods: window.ModPrimary}); ok {
		t.Errorf("a release made a shortcut")
	}
	if _, ok := ShortcutOf(nil); ok {
		t.Errorf("nil made a shortcut")
	}
	if s, _ := ShortcutOf(&KeyEvent{Key: window.KeyS, Pressed: true, Mods: window.ModPrimary | window.ModShift}); s != "Primary+Shift+S" {
		t.Errorf("Primary+Shift+S recorded as %q", s)
	}
	// Both platforms' forms.
	if s := shortcutSpec(window.ModSuper|window.ModCtrl, window.KeyK, true); s != "Primary+Ctrl+K" {
		t.Errorf("mac Cmd+Ctrl+K = %q", s)
	}
	if s := shortcutSpec(window.ModSuper|window.ModCtrl|window.ModAlt, window.KeyK, false); s != "Primary+Alt+Super+K" {
		t.Errorf("Ctrl+Alt+Super+K = %q", s)
	}
}

// shortcutEditorTestRoot returns a Root showing an editor of save,
// find and wrap, with the actions registered.
func shortcutEditorTestRoot(t *testing.T) (*Root, *ShortcutEditor, *Keymap, [3]*Action) {
	t.Helper()
	save, find, wrap := keymapTestActions()
	k := NewKeymap(save, find, wrap)
	ed := NewShortcutEditor(k)
	r, _ := newTestRoot(t, 600, 400, ed)
	r.AddActions(k.Actions()...)
	frame(t, r)
	return r, ed, k, [3]*Action{save, find, wrap}
}

func TestShortcutEditorRecord(t *testing.T) {
	r, ed, k, acts := shortcutEditorTestRoot(t)
	save, find, wrap := acts[0], acts[1], acts[2]
	saved := 0
	k.OnChange = func() { saved++ }
	ran := 0
	save.OnRun = func() { ran++ }

	if ed.Keymap() != k || len(ed.rows) != 3 {
		t.Fatalf("rows %d", len(ed.rows))
	}
	if !ed.change.Disabled() || !ed.resetAll.Disabled() {
		t.Errorf("buttons enabled with nothing selected or changed")
	}
	if got := ed.cell(1, 1); got != shortcutText("Primary+F")+", F3" {
		t.Errorf("find's cell = %q", got)
	}

	// Change: the next shortcut replaces save's; the key does not run
	// save while recording, and modifiers alone record nothing.
	ed.table.List().Select(0)
	ed.update()
	ed.change.OnClick()
	frame(t, r)
	snapshot(t, r, "shortcuteditor-recording")
	if ed.recording != save || r.Focus() != Widget(ed.rec) || ed.rec.Hidden() {
		t.Fatalf("not recording: %v, focus %T", ed.recording, r.Focus())
	}
	if got := ed.cell(0, 1); got != stringsOf(ed).PressShortcut {
		t.Errorf("recording cell = %q", got)
	}
	press(r, window.KeyLeftCtrl, window.ModCtrl)
	press(r, window.KeyS, window.ModPrimary)
	if ran != 0 || saved != 0 || !slices.Equal(save.Shortcuts(), []string{"Primary+S"}) { // the same as before
		t.Fatalf("after Primary+S: ran %d, saved %d, %q", ran, saved, save.Shortcuts())
	}
	if ed.recording != nil || r.Focus() != Widget(ed.table.List()) {
		t.Fatalf("still recording, focus %T", r.Focus())
	}
	// Recording again replaces it.
	ed.record(save, false)
	press(r, window.KeyD, window.ModPrimary|window.ModShift)
	if !slices.Equal(save.Shortcuts(), []string{"Primary+Shift+D"}) || saved != 1 {
		t.Fatalf("Change: %q, saved %d", save.Shortcuts(), saved)
	}
	if ed.reset.Disabled() || ed.resetAll.Disabled() {
		t.Errorf("Reset buttons disabled after a change")
	}
	// The new shortcut runs save.
	press(r, window.KeyD, window.ModPrimary|window.ModShift)
	if ran != 1 {
		t.Fatalf("new shortcut ran save %d times", ran)
	}

	// Add appends, once; Escape cancels.
	ed.add.OnClick()
	press(r, window.KeyF5, 0)
	ed.add.OnClick()
	press(r, window.KeyF5, 0)
	ed.record(save, true)
	press(r, window.KeyEscape, 0)
	if !slices.Equal(save.Shortcuts(), []string{"Primary+Shift+D", "F5"}) || ed.recording != nil {
		t.Fatalf("Add: %q", save.Shortcuts())
	}
	// Shift+Escape is a shortcut like any other.
	ed.record(wrap, false)
	press(r, window.KeyEscape, window.ModShift)
	if !slices.Equal(wrap.Shortcuts(), []string{"Shift+Escape"}) {
		t.Fatalf("Shift+Escape: %q", wrap.Shortcuts())
	}

	// A focus change cancels.
	ed.record(find, false)
	r.SetFocus(ed.filter)
	press(r, window.KeyG, window.ModPrimary)
	if ed.recording != nil || !k.IsDefault(find) {
		t.Fatalf("focus loss: recording %v, find %q", ed.recording, find.Shortcuts())
	}

	// Conflicts are marked in both rows and named under the table.
	ed.record(wrap, false)
	press(r, window.KeyF3, 0)
	str := stringsOf(ed)
	if !strings.HasSuffix(ed.cell(1, 1), str.ShortcutConflict) || !strings.HasSuffix(ed.cell(2, 1), str.ShortcutConflict) {
		t.Errorf("conflict not marked: %q / %q", ed.cell(1, 1), ed.cell(2, 1))
	}
	ed.table.List().Select(2)
	ed.update()
	frame(t, r)
	snapshot(t, r, "shortcuteditor")
	if got := ed.status.Text(); got != str.ShortcutUsedBy+": Find" {
		t.Errorf("status = %q", got)
	}

	// Clear, Reset, Reset All.
	ed.clearB.OnClick()
	if len(wrap.Shortcuts()) != 0 || !ed.clearB.Disabled() {
		t.Fatalf("Clear: %q", wrap.Shortcuts())
	}
	ed.table.List().Select(0)
	ed.update()
	ed.reset.OnClick()
	if !k.IsDefault(save) || !ed.reset.Disabled() {
		t.Fatalf("Reset: %q", save.Shortcuts())
	}
	ed.resetAll.OnClick()
	if k.State().Shortcuts != nil || !ed.resetAll.Disabled() {
		t.Fatalf("Reset All: %v", k.State())
	}
	frame(t, r)
}

func TestShortcutEditorFilterAndStrings(t *testing.T) {
	r, ed, _, acts := shortcutEditorTestRoot(t)
	ed.table.List().Select(1)
	ed.filter.SetText("fi")
	if len(ed.rows) != 1 || ed.rows[0] != acts[1] || ed.selected() != acts[1] {
		t.Fatalf("filter fi: %d rows, selected %v", len(ed.rows), ed.selected())
	}
	ed.filter.SetText("F3") // matches the shortcut text
	if len(ed.rows) != 1 || ed.rows[0] != acts[1] {
		t.Fatalf("filter F3: %d rows", len(ed.rows))
	}
	ed.filter.SetText("zzz")
	if len(ed.rows) != 0 || ed.selected() != nil || !ed.change.Disabled() {
		t.Fatalf("filter zzz: %d rows", len(ed.rows))
	}
	if ed.record(nil, false) {
		t.Errorf("recorded for nil")
	}
	ed.filter.SetText("")
	acts[2].SetLabel("Wrap Lines")
	ed.Refresh()
	if ed.cell(2, 0) != "Wrap Lines" {
		t.Errorf("Refresh: %q", ed.cell(2, 0))
	}

	r.SetStrings(Strings{ChangeShortcut: "Ändern", Shortcut: "Tastenkürzel"})
	if ed.change.Text() != "Ändern" || ed.table.Columns[1].Title != "Tastenkürzel" || ed.add.Text() != "Add" {
		t.Errorf("strings: %q %q %q", ed.change.Text(), ed.table.Columns[1].Title, ed.add.Text())
	}
	frame(t, r)

	// Not in a window: recording cannot start.
	lone := NewShortcutEditor(NewKeymap(keymapTestActions()))
	if lone.record(lone.rows[0], false) || lone.recording != nil {
		t.Errorf("recording started without a Root")
	}
}

// TestShortcutEditorOnChangeUserOnly: the editor's OnChange hears the
// user's record, clear, reset and reset-all, and not the app's own
// Keymap calls or edits that change nothing.
func TestShortcutEditorOnChangeUserOnly(t *testing.T) {
	r, ed, k, acts := shortcutEditorTestRoot(t)
	save, find := acts[0], acts[1]
	var got []*Action
	ed.OnChange = func(a *Action) { got = append(got, a) }
	k.Set(save, "F9")
	k.Reset(save)
	k.ResetAll()
	if len(got) != 0 {
		t.Fatalf("app's Keymap calls fired OnChange %d times", len(got))
	}
	ed.record(save, false)
	press(r, window.KeyS, window.ModPrimary) // the same as before
	if len(got) != 0 {
		t.Fatalf("unchanged recording fired OnChange")
	}
	ed.record(save, false)
	press(r, window.KeyF9, 0)
	ed.table.List().Select(0)
	ed.update()
	ed.reset.OnClick()
	ed.table.List().Select(1)
	ed.update()
	ed.clearB.OnClick()
	ed.resetAll.OnClick()
	ed.resetAll.OnClick() // nothing left to reset
	if want := []*Action{save, save, find, nil}; !slices.Equal(got, want) {
		t.Fatalf("OnChange calls %v, want %v", got, want)
	}
}

// TestShortcutEditorRefusesTab: a plain Tab or Shift+Tab is not
// recorded; it moves the focus, which ends the recording.
func TestShortcutEditorRefusesTab(t *testing.T) {
	r, ed, k, acts := shortcutEditorTestRoot(t)
	save := acts[0]
	for _, m := range []window.Mods{0, window.ModShift} {
		ed.record(save, false)
		press(r, window.KeyTab, m)
		if !k.IsDefault(save) || ed.recording != nil || r.Focus() == Widget(ed.rec) {
			t.Fatalf("mods %v: save %q, recording %v, focus %T", m, save.Shortcuts(), ed.recording, r.Focus())
		}
	}
	// Ctrl+Tab is still a shortcut.
	ed.record(save, false)
	press(r, window.KeyTab, window.ModCtrl)
	want := "Primary+Tab"
	if window.ModPrimary != window.ModCtrl {
		want = "Ctrl+Tab" // macOS: Control is not Primary there
	}
	if !slices.Equal(save.Shortcuts(), []string{want}) {
		t.Fatalf("Ctrl+Tab: %q", save.Shortcuts())
	}
}
