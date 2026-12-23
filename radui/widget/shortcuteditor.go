package widget

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// ShortcutEditor lets the user change the shortcuts of a Keymap's
// actions, as a preferences page would: a filter field, a table of the
// actions with a label (the command and its shortcuts), and buttons
// that change, add, clear and reset the selected action's shortcuts
// and reset all of them.
//
// Change (also Enter or a double click on a row) and Add record a
// shortcut: the next key press with any modifiers becomes the action's
// only shortcut, or one more of them. Escape cancels a recording, as
// does moving the focus away; pressing modifiers alone records
// nothing. Shortcuts are recorded with ShortcutOf, so Command-S on
// macOS and Control-S elsewhere are both kept as "Primary+S". A plain
// Tab or Shift+Tab is not recorded: it moves the focus as usual, which
// cancels the recording.
//
// While it records, the editor turns on its host's ShortcutCapturer
// (window.Window.SetShortcutCapture), so on macOS keys that the menu bar
// takes, such as Command-Q, Command-H or Command-W, are recorded rather
// than run.
//
// Two actions with a shortcut in common (Keymap.Conflicts) are both
// marked in the table, and the line under it names the other actions
// when one of them is selected; a key press then runs only the first
// registered one (see Root.AddActions). The editor does not stop the
// user from making such a conflict, as they may be about to change the
// other action too. Conflicts are only among the keymap's actions:
// actions not in it, and keys that widgets handle themselves (such as
// Ctrl+C in a text field), are not checked.
//
// Every change goes through the Keymap, so the app can save
// Keymap.State from Keymap.OnChange (which also hears the app's own
// Set and Reset calls) or from the editor's OnChange (which hears only
// the user). The texts come from the Root's Strings.
//
// Make one with NewShortcutEditor.
type ShortcutEditor struct {
	Flex

	// OnChange is called after the user changed shortcuts in the
	// editor (recorded, cleared or reset them), with the action whose
	// shortcuts changed, or nil after Reset All changed any. It is
	// called only for the user's edits, after Keymap.OnChange, and not
	// for the app's calls to the Keymap.
	OnChange func(a *Action)

	km     *Keymap
	filter *TextField
	table  *Table
	rows   []*Action // the actions shown, after the filter
	status *Label
	rec    *shortcutRecorder

	change, add, clearB, reset, resetAll *Button

	recording *Action // the action being recorded for, or nil
	recAdd    bool    // the recording adds a shortcut rather than replacing them
}

// NewShortcutEditor returns an editor of k's actions.
func NewShortcutEditor(k *Keymap) *ShortcutEditor {
	e := &ShortcutEditor{km: k}
	e.Axis = Vertical
	e.Align = AlignStretch
	e.Gap = -1

	e.filter = NewTextField("")
	e.filter.OnChange = func(string) { e.refilter() }
	e.table = NewTable([]TableColumn{{}, {}}, 0, e.cell)
	e.table.Grow = 1
	l := e.table.List()
	l.OnSelect = e.update
	l.OnActivate = func(i int) { e.record(e.rowAction(i), false) }
	e.status = NewLabel("")
	e.status.MinH = 28 // as tall as the recorder that takes its place
	e.rec = newShortcutRecorder(e)
	e.rec.SetHidden(true)

	e.change = NewButton("", func() { e.record(e.selected(), false) })
	e.add = NewButton("", func() { e.record(e.selected(), true) })
	e.clearB = NewButton("", func() {
		if a := e.selected(); a != nil {
			e.userEdit(a, func() { e.km.Set(a) })
			e.changed()
		}
	})
	e.reset = NewButton("", func() {
		if a := e.selected(); a != nil {
			e.userEdit(a, func() { e.km.Reset(a) })
			e.changed()
		}
	})
	e.resetAll = NewButton("", func() {
		e.userEdit(nil, e.km.ResetAll)
		e.changed()
	})
	buttons := Row(e.change, e.add, e.clearB, e.reset, NewSpacer(), e.resetAll).WithAlign(AlignCenter)
	buttons.Children()[4].WidgetBase().Grow = 1
	e.SetChildren(e.filter, e.table, e.status, e.rec, buttons)
	e.refilter()
	e.stringsChanged()
	return e
}

// Keymap returns the keymap the editor changes.
func (e *ShortcutEditor) Keymap() *Keymap { return e.km }

// Refresh shows the actions' labels and shortcuts again, after the app
// changed them other than through the editor.
func (e *ShortcutEditor) Refresh() { e.refilter() }

// stringsChanged takes the editor's texts from the Root's Strings.
func (e *ShortcutEditor) stringsChanged() {
	str := stringsOf(e)
	e.filter.Placeholder, e.filter.Label = str.FilterShortcuts, str.FilterShortcuts
	e.table.Columns[0].Title = str.Command
	e.table.Columns[1].Title = str.Shortcut
	e.table.List().Label = str.KeyboardShortcuts
	e.change.SetText(str.ChangeShortcut)
	e.add.SetText(str.AddShortcut)
	e.clearB.SetText(str.ClearShortcuts)
	e.reset.SetText(str.ResetShortcuts)
	e.resetAll.SetText(str.ResetAllShortcuts)
	e.rec.prompt(str.PressShortcut)
	e.table.Refresh()
	e.update()
}

// refilter picks the rows that match the filter, keeping the selected
// action selected when it still shows.
func (e *ShortcutEditor) refilter() {
	sel := e.selected()
	q := strings.ToLower(strings.TrimSpace(e.filter.Text()))
	e.rows = e.rows[:0]
	for _, a := range e.km.Actions() {
		if a.label == "" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(a.label), q) &&
			!strings.Contains(strings.ToLower(e.shortcutsText(a)), q) {
			continue
		}
		e.rows = append(e.rows, a)
	}
	e.table.SetCount(len(e.rows))
	e.table.Refresh()
	e.table.List().Select(e.rowOf(sel))
	e.update()
}

func (e *ShortcutEditor) rowAction(i int) *Action {
	if i < 0 || i >= len(e.rows) {
		return nil
	}
	return e.rows[i]
}

func (e *ShortcutEditor) rowOf(a *Action) int {
	for i, r := range e.rows {
		if r == a && a != nil {
			return i
		}
	}
	return -1
}

// selected returns the selected row's action, or nil.
func (e *ShortcutEditor) selected() *Action {
	if e.table == nil {
		return nil
	}
	return e.rowAction(e.table.List().SelectedIndex())
}

// shortcutsText is how an action's shortcuts show in the table: each
// in the platform's form, joined by commas.
func (e *ShortcutEditor) shortcutsText(a *Action) string {
	parts := make([]string, len(a.shortcuts))
	for i, s := range a.shortcuts {
		parts[i] = shortcutText(s)
	}
	return strings.Join(parts, ", ")
}

func (e *ShortcutEditor) cell(row, col int) string {
	a := e.rowAction(row)
	if a == nil {
		return ""
	}
	if col == 0 {
		return a.label
	}
	str := stringsOf(e)
	if a == e.recording {
		return str.PressShortcut
	}
	s := e.shortcutsText(a)
	if len(e.km.Conflicts(a)) > 0 {
		s += " " + str.ShortcutConflict
	}
	return s
}

// userEdit runs the user's edit f of a's shortcuts (of every action
// for a nil a) and calls OnChange when it changed them.
func (e *ShortcutEditor) userEdit(a *Action, f func()) {
	acts := []*Action{a}
	if a == nil {
		acts = e.km.Actions()
	}
	was := make([][]string, len(acts))
	for i, x := range acts {
		was[i] = slices.Clone(x.shortcuts)
	}
	f()
	for i, x := range acts {
		if !slices.Equal(x.shortcuts, was[i]) {
			if e.OnChange != nil {
				e.OnChange(a)
			}
			return
		}
	}
}

// changed redraws the table and buttons after a shortcut changed.
func (e *ShortcutEditor) changed() {
	e.table.Refresh()
	e.update()
}

// update enables the buttons for the selected action and shows its
// conflicts under the table.
func (e *ShortcutEditor) update() {
	a := e.selected()
	rec := e.recording != nil
	e.change.SetDisabled(a == nil || rec)
	e.add.SetDisabled(a == nil || rec || len(a.shortcuts) >= MaxSavedShortcuts)
	e.clearB.SetDisabled(a == nil || rec || len(a.shortcuts) == 0)
	e.reset.SetDisabled(a == nil || rec || e.km.IsDefault(a))
	allDefault := true
	for _, x := range e.km.Actions() {
		if !e.km.IsDefault(x) {
			allDefault = false
			break
		}
	}
	e.resetAll.SetDisabled(rec || allDefault)
	e.status.SetText(e.conflictText(a))
	e.status.SetHidden(rec)
	e.rec.SetHidden(!rec)
}

// conflictText names the actions that share a shortcut with a, or is
// "" when none do.
func (e *ShortcutEditor) conflictText(a *Action) string {
	if a == nil {
		return ""
	}
	others := e.km.Conflicts(a)
	if len(others) == 0 {
		return ""
	}
	names := make([]string, len(others))
	for i, o := range others {
		names[i] = o.label
		if names[i] == "" {
			names[i] = o.id
		}
	}
	return stringsOf(e).ShortcutUsedBy + ": " + strings.Join(names, ", ")
}

// record starts recording a shortcut for a: the recorder takes the
// focus, and the next shortcut pressed replaces a's shortcuts, or is
// added to them when add is set. It reports whether the recording
// started: not for a nil action, nor when the recorder cannot take the
// focus (the editor is not in a window, or is hidden or disabled).
func (e *ShortcutEditor) record(a *Action, add bool) bool {
	if a == nil {
		return false
	}
	if e.recording != nil {
		e.stopRecording(false)
	}
	e.recording, e.recAdd = a, add
	e.rec.SetHidden(false)
	e.rec.Description = a.label
	r := e.root
	if r != nil && canFocus(e.rec, r) {
		r.pressFocus(e.rec) // a double click on a row must not scroll
	}
	if r == nil || r.Focus() != Widget(e.rec) {
		e.recording = nil
		e.rec.SetHidden(true)
		return false
	}
	// Only now: moving the focus may have ended another editor's
	// recording, which turns the capture off.
	e.rec.releaseKeys()
	if h, ok := r.host.(ShortcutCapturer); ok {
		h.SetShortcutCapture(true)
		e.rec.capture = h
	}
	e.changed()
	return true
}

// recorded ends the recording with the shortcut sc.
func (e *ShortcutEditor) recorded(sc string) {
	a := e.recording
	if a == nil {
		return
	}
	list := []string{sc}
	if e.recAdd {
		list = append(a.Shortcuts(), sc)
		k, _ := window.ParseShortcut(sc)
		for _, o := range a.keys {
			if sameKey(o, k) { // already one of a's shortcuts
				list = a.Shortcuts()
				break
			}
		}
	}
	e.userEdit(a, func() { e.km.Set(a, list...) })
	e.stopRecording(true)
}

// stopRecording ends a recording; with refocus set the table takes the
// focus back.
func (e *ShortcutEditor) stopRecording(refocus bool) {
	if e.recording == nil {
		return
	}
	e.recording = nil
	e.rec.releaseKeys()
	if refocus && e.root != nil {
		e.root.SetFocus(e.table.List())
	}
	e.changed()
}

// shortcutRecorder is the box that takes the focus while a
// ShortcutEditor records: it shows a prompt and takes every key.
type shortcutRecorder struct {
	Padding
	ed    *ShortcutEditor
	label *Label
	// Description is read out with the prompt: the action's label.
	Description string
	// capture is the host whose key capture is on, or nil: kept, since
	// the recorder may have left its Root when it turns it off.
	capture ShortcutCapturer
}

// releaseKeys gives the system its keys back.
func (r *shortcutRecorder) releaseKeys() {
	if r.capture != nil {
		r.capture.SetShortcutCapture(false)
		r.capture = nil
	}
}

// detachHook ends the recording when the editor leaves the tree, which
// takes the focus away without a FocusEvent.
func (r *shortcutRecorder) detachHook() { r.ed.stopRecording(false) }

func newShortcutRecorder(ed *ShortcutEditor) *shortcutRecorder {
	r := &shortcutRecorder{ed: ed, label: NewLabel("")}
	r.Insets = Insets{Left: 8, Right: 8}
	r.SetChildren(r.label)
	r.SetFocusable(true)
	r.MinH = 28
	return r
}

func (r *shortcutRecorder) prompt(s string) { r.label.SetText(s) }

// Paint draws a field-like box with the focus ring.
func (r *shortcutRecorder) Paint(p *Painter) {
	t := p.Theme
	b := r.Bounds()
	p.FillRound(b, t.Radius, t.Field)
	p.StrokeRound(b, t.Radius, t.BorderWidth, t.Accent)
	if r.Focused() {
		p.FocusRing(b, t.Radius)
	}
}

// Event records the first key press that makes a shortcut, and cancels
// on Escape or when the focus leaves. It takes every key while
// recording, so no other shortcut runs.
func (r *shortcutRecorder) Event(ev Event) bool {
	ed := r.ed
	switch e := ev.(type) {
	case *KeyEvent:
		if ed.recording == nil {
			return false
		}
		mods := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if e.Pressed && e.Key == window.KeyEscape && mods == 0 {
			ed.stopRecording(true)
			return true
		}
		if e.Key == window.KeyTab && mods&^window.ModShift == 0 {
			// Tab and Shift+Tab keep moving the focus (which ends the
			// recording): a shortcut on them would take keyboard
			// navigation away from the whole window.
			return false
		}
		if sc, ok := ShortcutOf(e); ok {
			ed.recorded(sc)
		}
		return true
	case *TextEvent:
		return ed.recording != nil
	case *FocusEvent:
		if !e.Focused && ed.recording != nil {
			ed.stopRecording(false)
		}
	}
	return false
}

// Access describes the recorder to assistive technology: a group named
// by the prompt, with the action as its description.
func (r *shortcutRecorder) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = r.label.Text()
	c.Node.Description = r.Description
}
