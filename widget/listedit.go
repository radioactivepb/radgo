package widget

import (
	"slices"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// Inline rename and type-ahead for List and the widgets built on it
// (Tree, ListOf) (#270).

const (
	// typeAheadPause is how long after the last letter typed the next
	// one starts a new search instead of extending it (Windows and GTK
	// use about a second).
	typeAheadPause = time.Second
	// slowClickDelay is how long after the release of a click on the
	// selected row the rename starts, unless another press came: longer
	// than the Root's double click time, so a double click activates.
	slowClickDelay = 500 * time.Millisecond
)

// listEdit is a List's state for inline rename and type-ahead.
type listEdit struct {
	field *TextField // the rename editor, or nil
	row   int        // the row it edits
	col   int        // the Table column of a cell edit (Table.EditCell), or -1 for a rename
	orig  string     // the label it started from

	ahead   string    // the letters typed so far, folded to lower case
	aheadAt time.Time // when the last one came

	slowRow    int    // the row a press may start a slow-click rename on, or -1
	slowCancel func() // cancels the pending slow-click rename
	freshFocus bool   // the list took the focus and no press or key came since
}

// label returns row i's label for type-ahead and rename: the wrapper's
// (a Tree's RowLabel), else Text, else "".
func (l *List) label(i int) string {
	if l.labelHook != nil {
		return l.labelHook(i)
	}
	if l.Text != nil {
		return l.Text(i)
	}
	return ""
}

// BeginEdit starts an inline rename of row i: a text field holding the
// row's label, all of it selected, covers the row and takes the
// keyboard focus. Enter, or a click elsewhere, commits it and Escape
// cancels it; a commit that changed the text calls OnRename. The label
// comes from Text (a Tree's RowLabel), which a list that draws its rows
// with PaintRow or Row can set for this. BeginEdit scrolls the row
// into view and puts the keyboard cursor on it, without changing the
// selection. An edit already open is committed first. The field's
// accessible name is Strings.Rename ("Rename"). It reports whether the edit is open:
// false when i is not a row, or when the field could not take the
// focus (the list is not in a window, or hidden or disabled), in which
// case no edit is left open.
//
// F2 on the cursor row and a slow second click on the selected row
// call BeginEdit when OnRename is set; call it yourself for a Rename
// menu item.
func (l *List) BeginEdit(i int) bool {
	return l.beginEdit(i, -1)
}

// beginEdit opens the editor on row i: a rename for col < 0, else the
// cell of the list's Table in column col (Table.EditCell).
func (l *List) beginEdit(i, col int) bool {
	if i < 0 || i >= l.count {
		return false
	}
	l.EndEdit(true)
	if i >= l.count { // OnRename changed the rows
		return false
	}
	t := l.table
	if col >= 0 && (t == nil || !t.editable(col)) { // OnEdit changed the columns
		return false
	}
	l.cancelSlowEdit()
	l.cursor = i
	l.ScrollToRow(i)
	f := NewTextField("")
	var orig string
	if col >= 0 {
		orig = t.Cell(i, col)
		f.Label = t.editName(col)
	} else {
		orig = l.label(i)
		f.Label = stringsOf(l).Rename
	}
	f.SetText(orig)
	f.Select(0, len(f.Text()))
	f.OnSubmit = func(string) { l.endEdit(true, true) }
	f.keyHook = func(e *KeyEvent) bool {
		if !e.Pressed || l.rename.field != f {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		switch {
		case e.Key == window.KeyEscape:
			l.EndEdit(false)
			return true
		case e.Key == window.KeyTab && col >= 0 && m&^window.ModShift == 0:
			l.table.editStep(m == window.ModShift)
			return true
		}
		return false
	}
	f.focusHook = func(in bool) {
		if !in && l.rename.field == f {
			l.EndEdit(true) // the user clicked or tabbed away
		}
	}
	l.rename.field, l.rename.row, l.rename.col, l.rename.orig = f, i, col, orig
	l.children = append(slices.Clone(l.children), f)
	l.attachChild(f)
	l.accessChanged()
	l.placeEditor()
	if r := l.root; r != nil && canFocus(f, r) {
		r.SetFocus(f)
	}
	if r := l.root; r == nil || r.Focus() != Widget(f) {
		// An editor without the focus could not be typed in or left
		// by a click elsewhere: drop it.
		l.EndEdit(false)
		return false
	}
	l.Invalidate()
	return true
}

// EndEdit ends an inline rename started by BeginEdit, if one is open.
// With commit set, a text that differs from the row's label is passed
// to OnRename; otherwise the edit is dropped. The list takes back the
// keyboard focus if the editor had it.
func (l *List) EndEdit(commit bool) { l.endEdit(commit, false) }

// endEdit is EndEdit. A Table cell edit whose text OnEdit rejects is
// dropped, or with keep left open (Enter, Tab), and endEdit then
// reports false.
func (l *List) endEdit(commit, keep bool) bool {
	f := l.rename.field
	if f == nil {
		return true
	}
	row, col, orig, text := l.rename.row, l.rename.col, l.rename.orig, f.Text()
	if t := l.table; col >= 0 && commit && text != orig && row < l.count && t != nil && t.OnEdit != nil {
		ok := t.OnEdit(row, col, text)
		if l.rename.field != f {
			return ok // OnEdit ended the edit itself
		}
		if !ok && keep {
			return false
		}
		commit = ok
	}
	l.rename.field = nil // first: the focus move below runs the field's focus hook
	r := l.root
	if r.focusWithin(f) {
		if me := l.self; me != nil && canFocus(me, r) {
			r.setFocusReveal(me, false)
			l.rename.freshFocus = false
		} else {
			r.setFocus(nil)
		}
	}
	l.children = slices.DeleteFunc(slices.Clone(l.children), func(w Widget) bool { return w == f })
	l.detachChild(f)
	l.accessChanged()
	l.Invalidate()
	if col >= 0 {
		if t := l.table; commit && text != orig && t != nil {
			t.cells = nil // the cell's text changed under its cached layout
		}
		return true
	}
	if commit && text != orig && row < l.count && l.OnRename != nil {
		l.OnRename(row, text)
	}
	return true
}

// EditingRow returns the row an inline rename is open on, or -1. For
// a Table's cell editor it returns -1: see Table.EditingCell.
func (l *List) EditingRow() int {
	if l.rename.field == nil || l.rename.col >= 0 {
		return -1
	}
	return l.rename.row
}

// placeEditor puts the rename field over its row, in content
// coordinates (ChildOffset scrolls it with the rows).
func (l *List) placeEditor() {
	f := l.rename.field
	if f == nil {
		return
	}
	y, h := l.rowSpan(l.rename.row)
	r := gfx.Rect{Y: y, W: l.rect.W, H: h}
	if t := l.table; l.rename.col >= 0 && t != nil {
		r = t.cellBox(l.rename.col, r)
	} else if l.editBoxHook != nil {
		r = l.editBoxHook(l.rename.row, r)
	}
	f.SetRect(r)
	arrangeTree(f)
}

// cancelSlowEdit drops a pending slow-click rename.
func (l *List) cancelSlowEdit() {
	if l.rename.slowCancel != nil {
		l.rename.slowCancel()
		l.rename.slowCancel = nil
	}
	l.rename.slowRow = -1
}

// editEvent handles the events of inline rename and type-ahead before
// the List's own handling, and reports whether it used e.
func (l *List) editEvent(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			l.cancelSlowEdit()
			fresh := l.rename.freshFocus
			l.rename.freshFocus = false
			// A plain click on the row that is already the only one
			// selected, in a list that had the focus, may rename it.
			if e.Button == window.ButtonLeft && e.Clicks == 1 && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 &&
				l.OnRename != nil && l.rename.field == nil && !fresh && l.s.barAt(e.Pos) == 0 {
				if i := l.rowAt(e.Pos); i >= 0 && i == l.cursor && l.selected[i] && len(l.selected) == 1 {
					l.rename.slowRow = i
				}
			}
		case PointerUp:
			i := l.rename.slowRow
			l.rename.slowRow = -1
			if r := l.root; i >= 0 && r != nil && !l.dragging && e.Clicks == 1 && l.rowAt(e.Pos) == i {
				presses := r.lastClick.presses
				l.rename.slowCancel = r.After(slowClickDelay, func() {
					l.rename.slowCancel = nil
					// Any press since (a double click's second one) or a
					// change of selection or focus calls it off. Presses
					// are counted, not timed: two presses can share a
					// clock reading (a test clock, a coarse timer).
					if r.lastClick.presses == presses && l.rename.field == nil && i < l.count && i == l.cursor &&
						l.selected[i] && len(l.selected) == 1 && r.focusWithin(l.self) {
						l.BeginEdit(i)
					}
				})
			}
		case PointerCancel:
			l.cancelSlowEdit()
		}
	case *KeyEvent:
		l.cancelSlowEdit()
		l.rename.freshFocus = false
		if !e.Pressed {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if l.rename.field != nil {
			// Keys the editor left alone (Up, Down, Page Up) must not
			// move the list under it. Tab and shortcuts go on.
			return e.Key != window.KeyTab && m&(window.ModCtrl|window.ModAlt|window.ModSuper) == 0
		}
		if e.Key == window.KeyF2 && m == 0 && l.OnRename != nil && l.cursor < l.count {
			return l.BeginEdit(l.cursor)
		}
		if t := l.table; t != nil && t.OnEdit != nil && m == 0 && l.cursor < l.count &&
			(e.Key == window.KeyF2 || e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) {
			if c := t.editCol(); c >= 0 && !t.Disabled() {
				return t.EditCell(l.cursor, c)
			}
		}
	case *TextEvent:
		if l.rename.field != nil {
			return true
		}
		return l.typeAhead(e.Text)
	case *FocusEvent:
		l.rename.freshFocus = e.Focused
		if !e.Focused {
			l.cancelSlowEdit()
		}
	}
	return false
}

// typingAhead reports whether a type-ahead search is under way, in
// which a space is part of the search, not a toggle.
func (l *List) typingAhead() bool {
	if l.rename.ahead == "" {
		return false
	}
	now := l.rename.aheadAt
	if r := l.root; r != nil {
		now = r.now()
	}
	return now.Sub(l.rename.aheadAt) <= typeAheadPause
}

// typeAhead moves the selection to the next row whose label starts with
// the letters typed so far, and reports whether it used s. Typing the
// same letter again steps through the rows that start with it. When no
// row matches, s is not used (it goes on to the list's parents, as
// before type-ahead) and the search is left as it was.
func (l *List) typeAhead(s string) bool {
	if l.NoTypeAhead || l.count == 0 || (l.Text == nil && l.labelHook == nil) || s == "" {
		return false
	}
	now := time.Now()
	if r := l.root; r != nil {
		now = r.now()
	}
	if now.Sub(l.rename.aheadAt) > typeAheadPause {
		l.rename.ahead = ""
	}
	if l.rename.ahead == "" && s == " " {
		return false // a space starts no search
	}
	prevAhead, prevAt := l.rename.ahead, l.rename.aheadAt
	l.rename.aheadAt = now
	l.rename.ahead += s
	prefix, from := l.rename.ahead, l.cursor
	if first, n := utf8.DecodeRuneInString(prefix); len(prefix) == n || sameRunes(prefix, first) {
		// A new search, or one letter typed again: the next match
		// after the cursor.
		prefix, from = prefix[:n], l.cursor+1
		l.rename.ahead = prefix // "bbe" after stepping through the b's is "be"
	}
	for k := range l.count {
		i := (from + k) % l.count
		if hasFoldPrefix(l.label(i), prefix) {
			l.pick(i, 0, false)
			return true
		}
	}
	l.rename.ahead, l.rename.aheadAt = prevAhead, prevAt
	return false
}

// sameRunes reports whether s is r repeated.
func sameRunes(s string, r rune) bool {
	for _, c := range s {
		if c != r {
			return false
		}
	}
	return true
}

// hasFoldPrefix reports whether s starts with prefix, ignoring case.
func hasFoldPrefix(s, prefix string) bool {
	for _, p := range prefix {
		c, n := utf8.DecodeRuneInString(s)
		if n == 0 {
			return false
		}
		s = s[n:]
		if c != p && unicode.ToLower(c) != unicode.ToLower(p) && unicode.ToUpper(c) != unicode.ToUpper(p) {
			return false
		}
	}
	return true
}
