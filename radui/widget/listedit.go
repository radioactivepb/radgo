package widget

import (
	"slices"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Inline rename and type-ahead for List, the widgets built on it
// (Tree, ListOf, Table) and GridView (#270).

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

// listEdit is a List's or GridView's state for inline rename and
// type-ahead.
type listEdit struct {
	field *TextField // the rename editor, or nil
	row   int        // the row it edits
	col   int        // the Table column of a cell edit (Table.EditCell), or -1 for a rename
	orig  string     // the label it started from

	// committing is the field whose text OnEdit is deciding on: an end
	// of it from inside OnEdit (EndEdit, EditCell, a focus move) closes
	// it without asking OnEdit again, and OnEdit's answer stands.
	committing *TextField

	typeSearch // the type-ahead search

	slowRow    int    // the row a press may start a slow-click rename on, or -1
	slowCancel func() // cancels the pending slow-click rename
	freshFocus bool   // the list took the focus and no press or key came since
}

// typeSearch is a type-ahead search under way. List (and the widgets
// built on it), GridView and Dropdown search with it, so they share its
// pause and its matching.
type typeSearch struct {
	ahead   string    // the letters typed so far, folded to lower case
	aheadAt time.Time // when the last one came
}

// editHost is the widget inline rename and type-ahead serve: a List
// (and Tree, ListOf and Table, built on it) or a GridView. Its items
// are rows or tiles.
type editHost interface {
	WidgetBase() *Base
	editCount() int
	editCursor() int
	editLabel(i int) string
	editHasLabels() bool                  // whether items have labels to search
	editReveal(i int)                     // the cursor to item i, scrolled into view, the selection kept
	editSelect(i int)                     // select only item i, as a click does (OnSelect)
	editSole(i int) bool                  // item i is the cursor and the only item selected
	editRect(i int) gfx.Rect              // where item i's rename field goes, in content coordinates
	editAt(p gfx.Point) int               // the item a press at p is on (not on a scroll bar), or -1
	editDragging() bool                   // items are being dragged
	editRename() func(i int, text string) // OnRename
	editNoTypeAhead() bool
}

// editSkipper is an editHost with items type-ahead passes over: a
// List's section headers, a GridView's tiles in collapsed sections.
type editSkipper interface{ editSkip(i int) bool }

// begin starts an inline rename of item i of h (List.BeginEdit).
func (le *listEdit) begin(h editHost, i int) bool { return le.beginCell(h, i, -1) }

// editTable returns the Table h holds the rows of, or nil.
func editTable(h editHost) *Table {
	if l, ok := h.(*List); ok {
		return l.table
	}
	return nil
}

// beginCell opens the editor on item i of h: a rename for col < 0,
// else the cell in column col of the Table h is the rows of
// (Table.EditCell).
func (le *listEdit) beginCell(h editHost, i, col int) bool {
	if i < 0 || i >= h.editCount() {
		return false
	}
	le.end(h, true)
	if i >= h.editCount() { // OnRename changed the items
		return false
	}
	t := editTable(h)
	if col >= 0 && (t == nil || !t.editable(col)) { // OnEdit changed the columns
		return false
	}
	le.cancelSlow()
	h.editReveal(i)
	if t != nil && col >= 0 {
		t.ScrollToColumn(col)
	} else if t != nil && t.tree != nil {
		t.ScrollToColumn(t.tree.column()) // where the rename goes
	}
	b := h.WidgetBase()
	f := NewTextField("")
	var orig string
	if col >= 0 {
		orig = t.Cell(i, col)
		f.Label = t.editName(col)
	} else {
		orig = h.editLabel(i)
		f.Label = stringsOf(b).Rename
	}
	f.SetText(orig)
	f.Select(0, len(f.Text()))
	f.OnSubmit = func(string) { le.endKeep(h, true, true) }
	f.keyHook = func(e *KeyEvent) bool {
		if !e.Pressed || le.field != f {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		switch {
		case e.Key == window.KeyEscape:
			le.end(h, false)
			return true
		case e.Key == window.KeyTab && col >= 0 && m&^window.ModShift == 0:
			t.editStep(m == window.ModShift)
			return true
		}
		return false
	}
	f.focusHook = func(in bool) {
		if in || le.field != f {
			return
		}
		// A menu the field opened (its context menu) is part of the
		// edit, which goes on if the focus comes back when it closes.
		r := b.root
		if r.menuTookFocus(f, func() {
			if le.field == f && b.root == r && r.focus != Widget(f) {
				le.end(h, true)
			}
		}) {
			return
		}
		le.end(h, true) // the user clicked or tabbed away
	}
	le.field, le.row, le.col, le.orig = f, i, col, orig
	b.children = append(slices.Clone(b.children), f)
	b.attachChild(f)
	b.accessChanged()
	le.place(h)
	if r := b.root; r != nil && canFocus(f, r) {
		r.pressFocus(f) // a double click on a cell must not scroll
	}
	if r := b.root; r == nil || r.Focus() != Widget(f) {
		// An editor without the focus could not be typed in or left
		// by a click elsewhere: drop it.
		le.end(h, false)
		return false
	}
	b.Invalidate()
	return true
}

// end ends an inline rename of h, if one is open (List.EndEdit).
func (le *listEdit) end(h editHost, commit bool) { le.endKeep(h, commit, false) }

// endKeep is end. A Table cell edit whose text OnEdit rejects is
// dropped, or with keep left open (Enter, Tab), and endKeep then
// reports false.
func (le *listEdit) endKeep(h editHost, commit, keep bool) bool {
	f := le.field
	if f == nil {
		return true
	}
	if commit {
		f.finishComposing()
	}
	row, col, orig, text := le.row, le.col, le.orig, f.Text()
	t := editTable(h)
	if col >= 0 && commit && text != orig && row < h.editCount() && t != nil && t.OnEdit != nil && le.committing != f {
		prev := le.committing
		le.committing = f
		ok := t.OnEdit(row, col, text)
		le.committing = prev
		if le.field != f {
			// OnEdit ended the edit itself (EndEdit, EditCell, a focus
			// move), without asking OnEdit again: its answer stands.
			if ok {
				t.cells = nil
			}
			return ok
		}
		if !ok && keep {
			return false
		}
		commit = ok
	}
	le.field = nil // first: the focus move below runs the field's focus hook
	b := h.WidgetBase()
	r := b.root
	if r != nil {
		// Its context menu goes with it, and hands the focus back.
		r.closeMenus(func(l *Layer) bool { return l.Owner == Widget(f) })
	}
	if r.focusWithin(f) {
		if me := b.self; me != nil && canFocus(me, r) {
			r.setFocusReveal(me, false)
			le.freshFocus = false
		} else {
			r.setFocus(nil)
		}
	}
	b.children = slices.DeleteFunc(slices.Clone(b.children), func(w Widget) bool { return w == f })
	b.detachChild(f)
	b.accessChanged()
	b.Invalidate()
	if col >= 0 {
		if commit && text != orig && t != nil {
			t.cells = nil // the cell's text changed under its cached layout
		}
		return true
	}
	if on := h.editRename(); commit && text != orig && row < h.editCount() && on != nil {
		on(row, text)
	}
	return true
}

// finishComposing puts what an input method composes into the field,
// before its text is taken: what shows, or what a focus move took off
// the screen and has yet to commit (Root.endComposition), which would
// come too late.
func (f *TextField) finishComposing() {
	f.ed.finishPreedit()
	f.commitHeld(f.ed.held)
}

// editing returns the item a rename is open on, or -1. A Table cell
// edit is no rename: see Table.EditingCell.
func (le *listEdit) editing() int {
	if le.field == nil || le.col >= 0 {
		return -1
	}
	return le.row
}

// place puts the rename field over its item, in content coordinates
// (the host's ChildOffset scrolls it with the items).
func (le *listEdit) place(h editHost) {
	f := le.field
	if f == nil {
		return
	}
	r := h.editRect(le.row)
	if t := editTable(h); le.col >= 0 && t != nil && (t.tree == nil || t.tree.column() != le.col) {
		// A TreeTable's tree column keeps editRect's box, which leaves
		// out the indent, arrow, check box and icon.
		r = t.cellBox(le.col, r)
	}
	f.SetRect(r)
	arrangeTree(f)
}

// cancelSlow drops a pending slow-click rename.
func (le *listEdit) cancelSlow() {
	if le.slowCancel != nil {
		le.slowCancel()
		le.slowCancel = nil
	}
	le.slowRow = -1
}

// event handles the events of inline rename and type-ahead before the
// host's own handling, and reports whether it used e.
func (le *listEdit) event(h editHost, e Event) bool {
	b := h.WidgetBase()
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			le.cancelSlow()
			fresh := le.freshFocus
			le.freshFocus = false
			// A plain click on the item that is already the only one
			// selected, in a widget that had the focus, may rename it.
			if e.Button == window.ButtonLeft && e.Clicks == 1 && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 &&
				h.editRename() != nil && le.field == nil && !fresh {
				if i := h.editAt(e.Pos); i >= 0 && h.editSole(i) {
					le.slowRow = i
				}
			}
		case PointerUp:
			i := le.slowRow
			le.slowRow = -1
			if r := b.root; i >= 0 && r != nil && !h.editDragging() && e.Clicks == 1 && h.editAt(e.Pos) == i {
				presses := r.lastClick.presses
				le.slowCancel = r.After(slowClickDelay, func() {
					le.slowCancel = nil
					// Any press since (a double click's second one) or a
					// change of selection or focus calls it off. Presses
					// are counted, not timed: two presses can share a
					// clock reading (a test clock, a coarse timer).
					if r.lastClick.presses == presses && le.field == nil && i < h.editCount() &&
						h.editSole(i) && r.focusWithin(b.self) {
						le.begin(h, i)
					}
				})
			}
		case PointerCancel:
			le.cancelSlow()
		}
	case *KeyEvent:
		le.cancelSlow()
		le.freshFocus = false
		if !e.Pressed {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if le.field != nil {
			// Keys the editor left alone (Up, Down, Page Up) must not
			// move the items under it. Tab and shortcuts go on. A keypad
			// key that navigates goes to the editor as that key, as it is
			// used up here. The Menu key and Shift+F10 go on to the Root,
			// which opens the editor's context menu.
			menuKey := e.Key == window.KeyMenu && m == 0 || e.Key == window.KeyF10 && m == window.ModShift
			used := e.Key != window.KeyTab && !menuKey && m&(window.ModCtrl|window.ModAlt|window.ModSuper) == 0
			if n := e.navEvent(); used && n != nil {
				le.field.Event(n)
			}
			return used
		}
		if c := h.editCursor(); e.Key == window.KeyF2 && m == 0 && h.editRename() != nil && c < h.editCount() {
			return le.begin(h, c)
		}
	case *TextEvent:
		if le.field != nil {
			return true
		}
		return le.typeAhead(h, e.Text)
	case *FocusEvent:
		le.freshFocus = e.Focused
		if !e.Focused {
			le.cancelSlow()
		}
	}
	return false
}

// typingAhead reports whether a type-ahead search is under way, in
// which a space is part of the search, not a toggle or a click.
func (ts *typeSearch) typingAhead(r *Root) bool {
	if ts.ahead == "" {
		return false
	}
	now := ts.aheadAt
	if r != nil {
		now = r.now()
	}
	return now.Sub(ts.aheadAt) <= typeAheadPause
}

// next adds s to the search and returns the item of n to go to from
// item cur (-1 for none): the next one whose label starts with the
// letters typed so far. Typing the same letter again steps through the
// items that start with it. When no item matches, it returns -1 and the
// search is left as it was. Items skip (which may be nil) reports are
// passed over.
func (ts *typeSearch) next(r *Root, s string, n, cur int, label func(int) string, skip func(int) bool) int {
	if n == 0 || s == "" {
		return -1
	}
	now := time.Now()
	if r != nil {
		now = r.now()
	}
	if now.Sub(ts.aheadAt) > typeAheadPause {
		ts.ahead = ""
	}
	if ts.ahead == "" && s == " " {
		return -1 // a space starts no search
	}
	if cur < 0 || cur >= n {
		cur = -1
	}
	prevAhead, prevAt := ts.ahead, ts.aheadAt
	ts.aheadAt = now
	ts.ahead += s
	prefix, from := ts.ahead, max(cur, 0)
	if first, w := utf8.DecodeRuneInString(prefix); len(prefix) == w || sameRunes(prefix, first) {
		// A new search, or one letter typed again: the next match
		// after the cursor.
		prefix, from = prefix[:w], cur+1
		ts.ahead = prefix // "bbe" after stepping through the b's is "be"
	}
	for k := range n {
		i := (from + k) % n
		if skip != nil && skip(i) {
			continue
		}
		if hasFoldPrefix(label(i), prefix) {
			return i
		}
	}
	ts.ahead, ts.aheadAt = prevAhead, prevAt
	return -1
}

// typeAhead moves the selection to the next item whose label starts
// with the letters typed so far, and reports whether it used s. When no
// item matches, s is not used: it goes on to the host's parents, as
// before type-ahead.
func (le *listEdit) typeAhead(h editHost, s string) bool {
	if h.editNoTypeAhead() || h.editCount() == 0 || !h.editHasLabels() {
		return false
	}
	var skip func(int) bool
	if k, ok := h.(editSkipper); ok {
		skip = k.editSkip
	}
	i := le.next(h.WidgetBase().root, s, h.editCount(), h.editCursor(), h.editLabel, skip)
	if i < 0 {
		return false
	}
	h.editSelect(i)
	return true
}

// List's editHost.

func (l *List) editCount() int  { return l.count }
func (l *List) editCursor() int { return l.cursor }

// editLabel returns row i's label for type-ahead and rename: the
// wrapper's (a Tree's RowLabel), else Text, else "".
func (l *List) editLabel(i int) string {
	if l.labelHook != nil {
		return l.labelHook(i)
	}
	if l.Text != nil {
		return l.Text(i)
	}
	return ""
}

func (l *List) editHasLabels() bool { return l.Text != nil || l.labelHook != nil }

func (l *List) editReveal(i int) {
	l.cursor = i
	l.ScrollToRow(i)
}

func (l *List) editSelect(i int) { l.pick(i, 0, false) }

func (l *List) editSole(i int) bool { return i == l.cursor && l.selected[i] && len(l.selected) == 1 }

// editRect returns the row, or the part of it editBoxHook gives.
func (l *List) editRect(i int) gfx.Rect {
	y, h := l.rowSpan(i)
	r := gfx.Rect{Y: y, W: l.rect.W, H: h}
	if l.editBoxHook != nil {
		r = l.editBoxHook(i, r)
	}
	return r
}

func (l *List) editAt(p gfx.Point) int {
	if l.s.barAt(p) != 0 {
		return -1
	}
	return l.rowAt(p)
}

func (l *List) editDragging() bool                   { return l.dragging }
func (l *List) editRename() func(i int, text string) { return l.OnRename }
func (l *List) editNoTypeAhead() bool                { return l.NoTypeAhead }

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
func (l *List) BeginEdit(i int) bool { return l.rename.begin(l, i) }

// EndEdit ends an inline rename started by BeginEdit, if one is open.
// With commit set, a text that differs from the row's label is passed
// to OnRename; otherwise the edit is dropped. The list takes back the
// keyboard focus if the editor had it.
func (l *List) EndEdit(commit bool) { l.rename.end(l, commit) }

// EditingRow returns the row an inline rename is open on, or -1. For
// a Table's cell editor it returns -1: see Table.EditingCell.
func (l *List) EditingRow() int { return l.rename.editing() }

func (l *List) placeEditor()      { l.rename.place(l) }
func (l *List) cancelSlowEdit()   { l.rename.cancelSlow() }
func (l *List) typingAhead() bool { return l.rename.typingAhead(l.root) }

// editEvent handles inline rename and type-ahead, and Enter and F2
// (F2 alone with Table.EditOnF2) opening a Table's cell editor.
func (l *List) editEvent(e Event) bool {
	if l.rename.event(l, e) {
		return true
	}
	k, ok := e.(*KeyEvent)
	t := l.table
	if !ok || t == nil || t.OnEdit == nil || !k.Pressed || l.rename.field != nil || l.cursor >= l.count || t.Disabled() {
		return false
	}
	m := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	enter := k.Key == window.KeyEnter || k.Key == window.KeyKPEnter
	if m == 0 && (k.Key == window.KeyF2 || enter && !t.EditOnF2) {
		if c := t.editCol(); c >= 0 {
			return t.EditCell(l.cursor, c)
		}
	}
	return false
}

func (l *List) typeAhead(s string) bool { return l.rename.typeAhead(l, s) }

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

func (l *List) editSkip(i int) bool     { return l.IsSectionHeader(i) }
func (g *GridView) editSkip(i int) bool { return g.hidden(i) }
