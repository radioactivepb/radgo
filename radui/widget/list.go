package widget

import (
	"math"
	"slices"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// RowState describes a row for painting.
type RowState struct {
	// Selected and Hovered say whether the row is selected and under
	// the pointer.
	Selected bool
	Hovered  bool
	Cursor   bool // the keyboard cursor is on it and the list has focus
}

// List is a virtualized, scrolling list of equal-height rows: only the
// rows on screen are painted or built, so it handles millions of rows.
// Rows show Text(i) by default; set PaintRow to draw them yourself, or
// Row to use widgets (built only for visible rows and recycled). Set Text
// also with Row: type-ahead goes by it, and on macOS VoiceOver names a row
// by it that is out of view, which it otherwise calls by its number.
//
// SetVariableHeight gives each row its own height, measured as it comes
// on screen (chat messages, mail previews, wrapped log lines), with the
// view held still when rows above it change and StickToBottom for lists
// that grow at the end. InsertRows, RemoveRows and RefreshRow tell
// either kind of list about changes to part of the model, keeping the
// selection and the view on their rows.
//
// Keyboard: arrows, Page Up/Down, Home and End move the cursor; Shift
// extends a multiple selection, Ctrl (Command) + Space toggles a row and
// Ctrl (Command) + A selects every row; Enter activates. Shift and Ctrl
// selection need Multi. Without Multi, Down selects the first row of a
// list with nothing selected. Typing letters moves the selection to the
// next row whose label (Text) starts with them (type-ahead; NoTypeAhead
// turns it off). Keys with Alt are left to the application's shortcuts,
// except that Alt+Up and Alt+Down move the rows of a Reorderable list,
// and that on macOS Option+Up and Option+Down go to the first and the
// last row.
//
// With OnRename set, F2 or a slow second click on the selected row
// renames it in place; see BeginEdit.
//
// SetSectionHeaders marks rows that head groups of rows (dates in a
// chat, letters in a contact list): the header of the group at the top
// stays pinned there while its rows scroll, and ScrollToSection jumps
// to a group.
//
// With Reorderable set, rows can be dragged to another place (all the
// selected rows when a selected row is dragged), or moved with Alt+Up
// and Alt+Down. The list does not own the data: it calls OnMove, the
// application moves its rows (MoveRows does it for a slice), and the
// list selects the rows at their new place. A Tree instead keeps the
// selection on the moved nodes, wherever Refresh or SetRoots found
// them. If the move gave them new values (paths, say), it selects the
// new nodes with the same labels, or none when it cannot tell which
// they are; OnMove can select them itself.
//
// With OnDragStart set, rows can be dragged to other widgets and out to
// other applications; OnDragOver and OnDrop make the list a drop
// target, between rows or onto one (see Drag). A Reorderable list does
// both, reordering its own rows and taking other drops.
//
// In a right-to-left layout (Base.Direction) the scroll bar is at the
// left and the default rows align their text to the right; Row widgets
// mirror themselves (a Row of them starts at the right), and a PaintRow
// callback can ask Painter.Direction.
//
// Make one with NewList; the zero List is not usable.
type List struct {
	Base
	s     scrollState
	count int
	// RowHeight is each row's height; 0 uses the theme's control height.
	RowHeight float64
	// Text returns row i's label for the default painter; nil leaves
	// the rows blank.
	Text func(i int) string
	// PaintRow, if set, draws row i inside r (list content coordinates).
	// It is called for the rows in the part of the list that is painted
	// again, which while it scrolls is mostly what came into view.
	PaintRow func(p *Painter, i int, r gfx.Rect, st RowState)
	// Row, if set, returns the widget for row i. reuse is a widget made
	// earlier for another row (or nil): update and return it to recycle.
	// The row that holds the keyboard focus is never passed as reuse.
	Row func(i int, reuse Widget) Widget
	// Multi allows selecting several rows.
	Multi bool
	// OnSelect is called when the user changes the selection (click,
	// keys, type-ahead, select all, a move of rows); OnActivate on a
	// double click or Enter. Select (ListOf.SelectItem, Tree.SelectNode)
	// does not call OnSelect, nor do SetCount, InsertRows and RemoveRows
	// (ListOf.SetItems) when they drop selected rows.
	OnSelect   func()
	OnActivate func(i int)
	// Reorderable lets the user move rows; see OnMove.
	Reorderable bool
	// OnMove is called when the user moves rows: rows are the indices
	// moved, in order, and to is the gap they go to, from 0 (before the
	// first row) to Count() (after the last), in indices from before
	// the move. Apply it with MoveRows.
	OnMove func(rows []int, to int)
	// OnDragStart, if set, lets the user drag rows to other widgets and
	// applications (see Drag): dragging a selected row drags the
	// selection, another row drags that row alone. It gets the rows, in
	// order, and returns the drag to start, or nil to refuse; the list
	// fills in Source, Items (the rows; a ListOf's items), Count and
	// Label where they are unset. A press on a row of a multiple selection then picks only on
	// release, so the whole selection can be dragged.
	OnDragStart func(rows []int) *Drag
	// OnDragOver, if set, makes the list a drop target: it returns what
	// dropping d at at would do (window.DragMove or DragCopy, usually
	// DragCopy when d.CopyKey()), or DragNone to refuse. The list asks
	// for a drop onto the row under the pointer, or into the gap nearest
	// it, whichever the pointer is closer to first, then the other.
	// OnDrop does the drop. A Reorderable list takes drags of its own
	// rows into gaps that OnDragOver refuses (or without it) as moves,
	// through OnMove.
	OnDragOver func(d *Drag, at DropAt) window.DragAction
	OnDrop     func(d *Drag, at DropAt, action window.DragAction)
	// OnRename is called when an inline rename (BeginEdit) is committed
	// with a new label for row i; the application renames its item and
	// calls Refresh, or leaves it as it was to reject the name. Setting
	// it turns on F2 and slow-click rename.
	OnRename func(i int, text string)
	// NoTypeAhead turns off type-ahead: letters typed in the list then
	// do not move the selection.
	NoTypeAhead bool

	// EstimatedRowHeight, MeasureRow and StickToBottom work in a
	// variable-height list (see SetVariableHeight); an equal-height
	// list ignores them.
	//
	// EstimatedRowHeight is the height assumed for a row not measured
	// yet; 0 uses the average of the rows measured so far (RowHeight
	// before any).
	EstimatedRowHeight float64
	// MeasureRow, if set, returns row i's height in logical pixels at
	// the given width. Without it the list measures the Row widget, or
	// the Text wrapped to the width; a PaintRow list without it has rows
	// of RowHeight. It is called only for rows that come on screen, and
	// again after Refresh, RefreshRow or a width change.
	MeasureRow func(i int, width float64) float64
	// StickToBottom keeps the view at the end while it is there: rows
	// added at the end, or that grow, scroll into view, as in a chat or
	// a log. Scrolling away from the end stops it; scrolling back to the
	// end (or ScrollToEnd) starts it again. A list starts at its end.
	StickToBottom bool

	vh *varRows // the heights of a variable-height list, or nil

	placeholder Widget // shown while there are no rows (SetPlaceholder)

	secRows []int // section header rows, sorted (SetSectionHeaders)

	// Unexported hooks for wrappers such as ListOf, called before the
	// exported callbacks so those stay free for the application.
	activateHook func(i int) bool         // reports whether it handled it
	moveHook     func(rows []int, to int) // the wrapper reorders its data
	movedHook    func(rows []int, to int) // runs after the selection follows the move
	// followHook, of a wrapper that knows what each row shows, is called
	// before OnMove with the moved rows, the gap they go to and the row
	// that puts the first on. What it returns runs after OnMove: done says it saw to
	// the selection, and show is the row to scroll to, or -1.
	followHook func(rows []int, to, start int) func() (show int, done bool)
	accessHook func(i int, n *a11y.Node) // adds to row i's accessible node
	// accKeys starts a new walk of the rows for the accessibility tree
	// and returns row i's key in it, and accRow is the row a key given out
	// in the last walk is for, -1 if it is gone. Nil where the key is the
	// row's number.
	accKeys        func() func(i int) int
	accRow         func(key int) int
	leftPickOnly   bool                             // only a left press picks (the wrapper runs a row on select, as a menu does)
	labelHook      func(i int) string               // row i's label for type-ahead and rename, in place of Text (Tree)
	editBoxHook    func(i int, r gfx.Rect) gfx.Rect // where row i's rename field goes, from the row r
	dropIndentHook func(gap int) float64            // the drop line's indent before row gap (Tree)
	dragItemsHook  func(rows []int) any             // a drag's default Items (ListOf: the items)
	springHook     func(i int) func()               // opens row i under a hovering drag, or nil (Tree)
	dnd            listDnd                          // drag and drop (list_dnd.go)
	rename         listEdit                         // inline rename and type-ahead (listedit.go)

	selected  map[int]bool
	picked    bool // the user has picked a row since the count last changed
	cursor    int
	anchor    int
	hoverRow  int
	rows      map[int]Widget // visible row widgets
	focusRow  int            // the row that held the focus when Refresh took the rows
	spare     []Widget
	textCache map[int]*text.Layout
	cacheRTL  bool       // the direction textCache was laid out for
	cacheFace *text.Face // the face textCache was laid out with (#219)
	table     *Table     // the table whose rows these are, if any

	// dragging rows to reorder them
	pressRow  int     // row pressed, or -1
	pressY    float64 // where, in content coordinates
	pressMods window.Mods
	dragging  bool
	dragGap   int // the gap the rows would go to
	dragPos   gfx.Point
	stopAuto  func()

	byNode bool // a Tree's rows: a move reaches them through Refresh
	// parentHook returns the row of the node that row i is in (Tree), or
	// -1. Nil where rows hold no rows.
	parentHook func(i int) int

	// clickRow is the row of the press being handled, or -1: OnSelect
	// may move or remove it before the press clicks or activates it.
	clickRow int
	// clickLost is how many rows SetCount took away on balance since.
	clickLost int
	// accPointed says that the arrow keys of the widget that keeps the
	// keyboard from the list moved its highlight: a screen reader's focus
	// is on that row then (accListKeyer).
	accPointed bool
}

// NewList returns a list of n rows labeled by label.
func NewList(n int, label func(i int) string) *List {
	l := &List{count: n, Text: label, selected: map[int]bool{}, hoverRow: -1, rows: map[int]Widget{}, pressRow: -1, clickRow: -1}
	l.rename.slowRow = -1
	l.dnd.spring = -1
	l.s.owner = &l.Base
	l.s.area = l.scrollArea
	l.s.pinned = func() gfx.Rect { _, r := l.stickyRow(); return r }
	l.s.v = true
	l.s.onScroll = l.scrolled
	l.SetFocusable(true)
	l.SetClip(true)
	return l
}

// Count returns the number of rows set by NewList or SetCount.
func (l *List) Count() int { return l.count }

// SetCount changes the number of rows (the model changed). Selections
// past the end are dropped, without calling OnSelect, and visible rows
// rebuilt. A change of the count ends a reorder drag without moving
// anything, since the rows it was moving may be gone.
func (l *List) SetCount(n int) {
	if n = max(0, n); n != l.count {
		l.picked = false
		// The pressed row named a row of the old model (#200).
		l.finishDrag(false)
		l.pressRow = -1
		l.dnd.outRows = nil // a drag out goes on, but no longer reorders
		l.forgetDrop(n)
	}
	l.clickLost += l.count - n
	l.resize(n)
}

// replaceRows is SetCount for a wrapper that knows which item each row
// showed: the pressed row and the rows of a drag follow their items
// instead of ending or, at the same count, naming others (#306). now
// gives the new row of an old one, -1 when its item is gone.
func (l *List) replaceRows(n int, now func(int) int) {
	if l.pressRow >= 0 {
		if l.pressRow = now(l.pressRow); l.pressRow < 0 {
			l.finishDrag(false)
		}
	}
	if l.clickRow >= 0 {
		l.clickRow = now(l.clickRow)
	}
	l.dragGap = min(l.dragGap, n) // the gap under the pointer
	if l.dnd.outRows != nil {
		// A new slice: a drag's Items may be the old one.
		var rows []int
		for _, i := range l.dnd.outRows {
			if j := now(i); j >= 0 {
				rows = append(rows, j)
			}
		}
		slices.Sort(rows)
		l.dnd.outRows = rows
	}
	l.dnd.held.follow(l.count, n, now)
	l.resize(n)
}

// replaceItems is replaceRows for a wrapper that keeps the selection and
// the cursor on its items itself: an open rename or cell editor follows
// its item too, or ends with it. now may be nil if followsRows is false.
func (l *List) replaceItems(n int, now func(int) int) {
	if l.rename.field != nil {
		if row := now(l.rename.row); row < 0 {
			l.EndEdit(false)
		} else {
			l.rename.row = row
		}
	}
	if row := l.rename.slowRow; row >= 0 && now(row) != row {
		l.cancelSlowEdit() // the click was on another item's row
		l.rename.slowRow = -1
	}
	l.replaceRows(n, now)
	if l.rename.field != nil {
		l.placeEditor()
	}
}

// followsRows reports whether replaceItems has anything to follow.
func (l *List) followsRows() bool {
	return l.rename.field != nil || l.rename.slowRow >= 0 || l.holdsRows()
}

// followItems is replaceItems for a wrapper whose now knows every row: the
// selection, the cursor and the anchor of a Shift range follow as well. A
// cursor whose item is gone goes to the first selected row, or the first.
func (l *List) followItems(n int, now func(int) int) {
	selected, first := make(map[int]bool, len(l.selected)), -1
	for i := range l.selected {
		if j := now(i); j >= 0 {
			selected[j] = true
			if first < 0 || j < first {
				first = j
			}
		}
	}
	l.selected = selected
	if l.cursor = now(l.cursor); l.cursor < 0 {
		l.cursor = max(first, 0)
		if first < 0 {
			l.picked = false // as after SetCount: Down starts at the first row
		}
	}
	if l.anchor = now(l.anchor); l.anchor < 0 {
		l.anchor = l.cursor
	}
	l.replaceItems(n, now)
}

// holdsRows reports whether a press, a drag or a waiting drop names rows by number,
// which replaceRows has to follow.
func (l *List) holdsRows() bool {
	return l.pressRow >= 0 || l.clickRow >= 0 || l.dnd.outRows != nil || l.dnd.held.d != nil
}

// rowsNow returns, for rows that showed was and now show is, where the
// item of each old row is: the k-th item equal to v stays the k-th, as
// the selection does, and -1 is one that is gone.
func rowsNow[T comparable](was, is []T) func(int) int {
	type occ struct {
		v T
		k int
	}
	seen := make(map[T]int, len(is))
	at := make(map[occ]int, len(is))
	for i, v := range is {
		at[occ{v, seen[v]}] = i
		seen[v]++
	}
	clear(seen)
	to := make([]int, len(was))
	for i, v := range was {
		j, ok := at[occ{v, seen[v]}]
		if !ok {
			j = -1
		}
		to[i] = j
		seen[v]++
	}
	return func(i int) int {
		if i < 0 || i >= len(to) {
			return -1
		}
		return to[i]
	}
}

// resize is SetCount with what names a row by its number seen to.
func (l *List) resize(n int) {
	if l.table != nil {
		l.table.cells = nil // as Table.SetCount does (#310)
	}
	l.count = n
	for i := range l.selected {
		if i >= l.count {
			delete(l.selected, i)
		}
	}
	if k := len(l.secRows); k > 0 && l.secRows[k-1] >= l.count {
		l.secRows = l.secRows[:sort.SearchInts(l.secRows, l.count)]
	}
	l.cursor = min(l.cursor, max(0, l.count-1))
	l.anchor = min(l.anchor, max(0, l.count-1))
	if v := l.vh; v != nil {
		v.resize(l.count)
		if v.anchor >= l.count {
			v.anchor, v.dy = max(0, l.count-1), 0
		}
	}
	if l.rename.field != nil && l.rename.row >= l.count {
		l.EndEdit(false) // its row is gone
	}
	// Keep the scroll content in step so ScrollToRow before the next
	// layout reveals against the new height (Arrange sets it again).
	// After a shrink the offset may sit past the new maximum until then;
	// Arrange re-clamps it, and every setOffset clamps too.
	l.s.content.H = l.contentH()
	l.Refresh()
}

// Refresh redraws rows and rebuilds row widgets after the data changed.
func (l *List) Refresh() {
	l.textCache = nil
	if l.vh != nil {
		l.vh.stale() // measured again as they come on screen
	}
	for i, w := range l.rows {
		if l.root.focusWithin(w) {
			l.focusRow = i
		}
		delete(l.rows, i)
		if i < l.count {
			l.root.heir(w, l.self)
		}
		l.spare = append(l.spare, w)
	}
	l.Relayout()
	l.Invalidate()
}

// keepFocus returns a function to call once the rows are built. A
// rebuilt row takes the focused widget out of the tree, and with it the
// focus: a cell editor that Row puts into the new row gets it back, and if
// the widget is gone the list takes the focus, as when its row scrolls
// away (setRowKids).
func (l *List) keepFocus() func() {
	r, me := l.root, l.self
	if r == nil || me == nil || r.focus == me || !r.focusWithin(me) {
		return func() {}
	}
	w := r.focus
	return func() {
		if r.focus != nil || l.root != r {
			return // kept, or moved on by the way
		}
		for p := w; p != nil; p = p.WidgetBase().parent {
			if p == me && canFocus(w, r) {
				r.setFocusReveal(w, false)
				return
			}
		}
		if canFocus(me, r) {
			if i := min(l.focusRow, l.count-1); i >= 0 {
				l.cursor, l.anchor = i, i
			}
			r.setFocusReveal(me, false)
		}
	}
}

func (l *List) rowH() float64 {
	if l.RowHeight > 0 {
		return l.RowHeight
	}
	if t := l.Theme(); t != nil {
		return t.ControlHeight - 2
	}
	return 28
}

// Selected returns the selected rows in order.
func (l *List) Selected() []int {
	out := make([]int, 0, len(l.selected))
	for i := range l.selected {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// SelectedIndex returns the first selected row, or -1.
func (l *List) SelectedIndex() int {
	first := -1
	for i := range l.selected {
		if first < 0 || i < first {
			first = i
		}
	}
	return first
}

// IsSelected reports whether row i is selected.
func (l *List) IsSelected(i int) bool { return l.selected[i] }

// Select selects only row i and moves the cursor there, scrolling it
// into view, without calling OnSelect. An i outside the rows (-1, say)
// clears the selection.
func (l *List) Select(i int) {
	clear(l.selected)
	if i >= 0 && i < l.count {
		l.selected[i] = true
		l.cursor, l.anchor = i, i
		l.ScrollToRow(i)
	}
	l.Invalidate()
}

// SetSelected selects the rows in rows and no others, without calling
// OnSelect: Select for several rows, to put a selection back after the
// app sorted or reloaded them, say. The cursor and the anchor of a Shift
// range go to the first one selected, which is scrolled into view, so
// give the row the cursor belongs on first. Rows outside the list and
// section headers are passed over, and a list without Multi takes only
// the first. No rows clears the selection.
func (l *List) SetSelected(rows []int) {
	clear(l.selected)
	first := -1
	for _, i := range rows {
		if i < 0 || i >= l.count || l.IsSectionHeader(i) {
			continue
		}
		l.selected[i] = true
		if first < 0 {
			first = i
		}
		if !l.Multi {
			break
		}
	}
	if first >= 0 {
		l.cursor, l.anchor = first, first
		l.ScrollToRow(first)
	}
	l.Invalidate()
}

// ScrollToRow scrolls the least distance that shows row i completely, and stops any
// scroll animation in progress. It does not select the row. A row
// taller than the list shows its top. The offset is clamped to the
// content. In a list with section headers the row is shown clear of the
// header pinned at the top.
//
// In a variable-height list the row is measured on the way, so it
// lands where asked even when its height was only estimated.
func (l *List) ScrollToRow(i int) {
	if s := &l.s; s.h && s.stopAnim != nil && s.target.X != s.off.X {
		// A Table on its way sideways to a whole column gets there.
		x := s.target.X
		defer func() { s.scrollBy(gfx.Point{X: x - s.off.X}, true) }()
	}
	if l.vh != nil {
		l.scrollToVar(i)
		return
	}
	h := l.rowH()
	above := l.pinnedAbove(i)
	l.s.reveal(gfx.Rect{X: l.s.physX(), Y: float64(i)*h - above, W: 1, H: h + above + l.barRoom()})
	l.syncRows()
}

// Measure returns the size the List wants within c (Widget).
func (l *List) Measure(c Constraints) Size {
	return c.Clamp(Size{max(c.MinW, 200), min(max(c.MinH, 8*l.rowH()), c.MaxH)})
}

// Arrange places the List's children in its bounds (Widget).
func (l *List) Arrange() {
	if l.rect.W != l.s.view.W {
		l.textCache = nil // truncation depends on the width
	}
	l.s.view = l.Size()
	if l.vh != nil {
		l.s.content.W = l.contentW()
		l.syncVar()
		l.placeEditor()
		return
	}
	l.s.content = Size{l.contentW(), l.contentH()}
	l.s.clampNow()
	l.syncRows()
	l.placeEditor()
}

// ChildOffset returns the offset, in logical pixels, that moves the row
// widgets with the scroll position (Widget).
func (l *List) ChildOffset() gfx.Point { return gfx.Point{X: 0, Y: -l.s.off.Y} }

// visible returns the range of rows on screen.
func (l *List) visible() (first, last int) {
	if v := l.vh; v != nil {
		if l.count == 0 {
			return 0, 0
		}
		est := l.estH()
		y0, y1 := l.s.off.Y, l.s.off.Y+l.rect.H
		first = v.index(y0, est)
		last = v.index(y1, est)
		if v.top(last, est) < y1 {
			last++
		}
		return first, min(max(last, first), l.count)
	}
	h := l.rowH()
	first = max(0, int(l.s.off.Y/h))
	last = min(l.count, int(math.Ceil((l.s.off.Y+l.rect.H)/h)))
	return
}

// takeSpare returns a spare row widget for Row to rebind, or nil. It
// never returns the row that holds the keyboard focus (a row that just
// left the visible range in this pass, not yet detached): rebinding it
// would leave the focus, and the composition of an input method, on a
// field that now shows another row (#62 review 6157 S2). That row stays
// spare, so it is detached like any row that leaves; the Root then
// moves the focus to the list (or clears it when the list can't take it)
// and ends the composition, and its commit goes to the row the field was
// bound to.
func (l *List) takeSpare() Widget {
	for k := len(l.spare) - 1; k >= 0; k-- {
		w := l.spare[k]
		if l.root.focusWithin(w) {
			continue
		}
		l.spare = append(l.spare[:k], l.spare[k+1:]...)
		return w
	}
	return nil
}

// syncRows builds, recycles and places row widgets for the visible rows.
func (l *List) syncRows() {
	if l.vh != nil {
		l.syncVar()
		return
	}
	if l.Row == nil && l.placeholder == nil && len(l.children) == 0 {
		return
	}
	// A row dropped while its field is composing queues a commit (see
	// Root.endComposition). Outside an event or layout pass it is
	// delivered when this call returns, before a later call can bind
	// the spare field to another row.
	r := l.root
	r.hold()
	defer r.release()
	defer l.keepFocus()()
	first, last := l.visible()
	sticky, sr := l.stickyRow()
	focusRow := -1 // the row that holds the focus and scrolls out
	for i, w := range l.rows {
		if (i < first || i >= last) && i != sticky {
			if r != nil && r.focusWithin(w) {
				focusRow = i
			}
			delete(l.rows, i)
			r.heir(w, l.self)
			l.spare = append(l.spare, w)
		}
	}
	h := l.rowH()
	kids := make([]Widget, 0, last-first+1)
	for i := first; i < last && l.Row != nil; i++ {
		w, ok := l.rows[i]
		if !ok {
			w = l.Row(i, l.takeSpare())
			l.rows[i] = w
		}
		kids = append(kids, w)
	}
	kids = l.stickyKids(kids, first, last, sticky)
	l.setRowKids(kids, focusRow)
	for i := first; i < last && l.Row != nil; i++ {
		w := l.rows[i]
		w.WidgetBase().SetRect(gfx.Rect{Y: float64(i) * h, W: l.rect.W, H: h})
		arrangeTree(w)
	}
	l.placeSticky(sticky, sr)
}

// setRowKids makes kids, the visible rows' widgets in order, the list's
// children. focusRow is a row that held the focus and has left the
// view, or -1. While the list has no rows it adds the placeholder
// (SetPlaceholder) and places it over the whole list.
func (l *List) setRowKids(kids []Widget, focusRow int) {
	r := l.root
	ph := l.shownPlaceholder()
	if ph != nil {
		kids = append(kids, ph)
	} else {
		l.leavePlaceholder()
	}
	// The row that holds the focus has scrolled out of view (takeSpare
	// kept it unbound): the list takes the focus, so its arrow keys
	// keep working, and its cursor goes to that row. The composition is
	// committed into the row's field first (setFocus queues it). The
	// outer widget takes it (a Tree embeds the List), and no ancestor
	// scrolls: the user scrolled the list, not them.
	if me := l.self; focusRow >= 0 && me != nil && canFocus(me, r) {
		l.cursor, l.anchor = focusRow, focusRow
		r.setFocusReveal(me, false)
	}
	if f := l.rename.field; f != nil {
		kids = append(kids, f) // the rename editor stays a child
	}
	changed := len(kids) != len(l.children)
	for k := 0; !changed && k < len(kids); k++ {
		changed = kids[k] != l.children[k]
	}
	if changed {
		// Swap children without a relayout of the whole tree: only the
		// list's own rows change.
		for _, c := range l.children {
			if !containsWidget(kids, c) {
				l.detachChild(c)
			}
		}
		old := l.children
		l.children = kids
		l.accessChanged()
		for _, c := range kids {
			if !containsWidget(old, c) {
				l.attachChild(c)
			}
		}
	}
	if ph != nil {
		// Over the whole list, whatever the scroll offset.
		ph.WidgetBase().SetRect(gfx.Rect{Y: l.s.off.Y, W: l.rect.W, H: l.rect.H})
		arrangeTree(ph)
	}
}

func (l *List) rowAt(p gfx.Point) int {
	if h, r := l.stickyRow(); h >= 0 && p.Y >= r.Y && p.Y < r.Y+r.H {
		return h // the pinned header covers the rows under it
	}
	if l.vh != nil {
		y := p.Y + l.s.off.Y
		if p.Y < 0 || l.count == 0 || y >= l.contentH()-l.barRoom() {
			return -1
		}
		return l.vh.index(y, l.estH())
	}
	i := int((p.Y + l.s.off.Y) / l.rowH())
	if p.Y < 0 || i < 0 || i >= l.count {
		return -1
	}
	return i
}

// Paint draws the List (Widget).
func (l *List) Paint(p *Painter) {
	t := p.Theme
	focused := l.focused && l.Root().WindowFocused()
	p.FillRound(l.Bounds(), t.Radius, t.Field)
	p.Save()
	p.Clip(l.Bounds().Inset(1))
	defer p.Restore()
	first, last := l.visible()
	face := t.Body()
	view := p.view()
	for i := first; i < last; i++ {
		y, h := l.rowSpan(i)
		r := gfx.Rect{X: 0, Y: y - l.s.off.Y, W: l.rect.W, H: h}
		if !touches(view, r, overflowMargin) {
			continue
		}
		st := RowState{Selected: l.selected[i], Hovered: i == l.hoverRow && !l.IsSectionHeader(i), Cursor: focused && i == l.cursor}
		row := r.Inset(1)
		switch {
		case st.Selected && l.dragging:
			p.FillRound(row, 3, Mix(t.Selection, t.Field, 0.65))
		case st.Selected && focused:
			p.FillRound(row, 3, t.Selection)
		case st.Selected:
			p.FillRound(row, 3, Mix(t.Selection, t.Field, 0.45))
		case st.Hovered:
			p.FillRound(row, 3, t.Hover)
		}
		if st.Cursor && (l.Multi || !st.Selected) {
			// Without it a focused list with no selection shows nothing.
			p.StrokeRound(row, 3, 1, t.Accent.WithAlpha(150))
		}
		if l.PaintRow != nil {
			p.Save()
			p.Translate(0, -l.s.off.Y)
			l.PaintRow(p, i, gfx.Rect{Y: y, W: l.rect.W, H: h}, st)
			p.Restore()
			continue
		}
		if l.Row == nil && l.Text != nil {
			lay := l.layoutRow(face, i)
			col := t.Text
			if st.Selected {
				col = t.SelectionText
			}
			p.DrawLayout(lay, t.Padding, r.Y+(h-lay.Height)/2, col)
		}
	}
}

func (l *List) layoutRow(face *text.Face, i int) *text.Layout {
	// A theme change (font, size) gives a new face: drop the layouts
	// made with the old one (#219).
	if rtl := l.rtl(); l.textCache == nil || len(l.textCache) > 512 || rtl != l.cacheRTL || face != l.cacheFace {
		l.textCache, l.cacheRTL, l.cacheFace = map[int]*text.Layout{}, rtl, face
	}
	if lay := l.textCache[i]; lay != nil {
		return lay
	}
	// A variable-height list wraps the text; the row grows to fit.
	lay := face.Layout(l.Text(i), text.Options{MaxWidth: max(1, l.rect.W-2*l.Theme().Padding), Truncate: l.vh == nil, Align: l.visualAlign(text.AlignStart)})
	l.textCache[i] = lay
	return lay
}

// PaintOver draws over the List's children (OverPainter).
func (l *List) PaintOver(p *Painter) {
	l.paintSticky(p)
	l.paintDrop(p)
	// No line where the drop would do nothing: inside a moved folder.
	if l.dragging && !l.intoItself(l.dragGap, func(i int) bool {
		// The rows that move (moved), without listing them.
		return i == l.pressRow || l.selected[l.pressRow] && l.selected[i]
	}) {
		t := p.Theme
		y := l.rowTop(l.dragGap) - l.s.off.Y
		y = clamp(y, 1, l.rect.H-1)
		p.Fill(gfx.Rect{X: 4, Y: y - 1, W: l.rect.W - 8, H: 2}, t.Accent)
		dot := 5.0 // at the start of the line
		if l.rtl() {
			dot = l.rect.W - 5
		}
		p.FillCircle(dot, y, 3, t.Accent)
	}
	l.s.paintBars(p)
	p.StrokeRound(l.Bounds(), p.Theme.Radius, 1, p.Theme.Border)
}

// scrollArea is the part that moves rigidly when the rows scroll: none
// while PaintOver shows where a drop would go, which is kept in view.
func (l *List) scrollArea() gfx.Rect {
	if _, drop := l.dnd.held.shown(l.root, l.dnd.at, l.dnd.show); drop || l.dragging {
		return gfx.Rect{}
	}
	return fieldScrollArea(&l.Base)
}

// Overflows reports that the List draws outside its rectangle (Overflower).
func (l *List) Overflows() bool { return false }

// Intercepts reports whether the List takes a press at p from its children (Interceptor).
func (l *List) Intercepts(p gfx.Point) bool { return l.s.barAt(p) != 0 || l.s.dragBar != 0 }

func (l *List) notify() {
	l.Invalidate()
	if l.OnSelect != nil {
		l.OnSelect()
	}
}

// pick applies a click or key move to row i.
func (l *List) pick(i int, mods window.Mods, toggle bool) {
	if i < 0 || i >= l.count || l.IsSectionHeader(i) {
		return
	}
	switch {
	case l.Multi && mods.Has(window.ModShift):
		clear(l.selected)
		a, b := min(l.anchor, i), max(l.anchor, i)
		b = min(b, l.count-1)
		for k := a; k <= b; k++ {
			if !l.IsSectionHeader(k) {
				l.selected[k] = true
			}
		}
	case l.Multi && toggle:
		if l.selected[i] {
			delete(l.selected, i)
		} else {
			l.selected[i] = true
		}
		l.anchor = i
	default:
		clear(l.selected)
		l.selected[i] = true
		l.anchor = i
	}
	l.cursor, l.picked = i, true
	l.ScrollToRow(i)
	l.notify()
}

// Event handles an input event for the List and reports whether it used it (Widget).
func (l *List) Event(e Event) bool {
	if l.editEvent(e) {
		return true
	}
	switch e := e.(type) {
	case *PointerEvent:
		if l.s.event(e) {
			return true
		}
		switch e.Kind {
		case PointerMove, PointerEnter:
			if l.pressed && l.pressRow >= 0 {
				if l.OnDragStart != nil && !l.dragging {
					if l.beginDragOut(e.Pos) {
						return true
					}
					if !l.Reorderable {
						l.pressRow = -1
						return true
					}
				}
				l.dragTo(e.Pos)
				return true
			}
			if i := l.rowAt(e.Pos); i != l.hoverRow {
				l.hoverRow = i
				l.Invalidate()
			}
		case PointerLeave:
			l.hoverRow = -1
			l.Invalidate()
		case PointerDown:
			i := l.rowAt(e.Pos)
			if i < 0 {
				// A right press goes on to the Root, which opens
				// Base.ContextMenu (#289).
				return e.Button != window.ButtonRight
			}
			l.pressRow, l.pressY, l.pressMods = -1, e.Pos.Y+l.s.off.Y, e.Mods
			if e.Button == window.ButtonLeft && l.usesDrag() && !l.IsSectionHeader(i) {
				l.pressRow, l.dnd.pressX = i, e.Pos.X
			}
			// A press on a row of a multiple selection may start a drag
			// of all of them, so it picks only on release, also with Ctrl
			// (Command on macOS), which would take the row out.
			deferPick := l.usesDrag() && l.selected[i] && len(l.selected) > 1 && !e.Mods.Has(window.ModShift)
			l.dnd.deferred = deferPick && e.Button == window.ButtonLeft
			// Another button picks an unselected row, for its context
			// menu, unless picking a row runs it.
			if (e.Button == window.ButtonLeft || !l.selected[i] && !l.leftPickOnly) && !deferPick {
				l.clickRow, l.clickLost = i, 0
				l.pick(i, e.Mods, e.Mods.Has(window.ModPrimary))
				// OnSelect may have moved or removed the row (#324).
				i, l.clickRow = l.clickRow, -1
				if i < 0 || i >= l.count || l.clickLost > 0 {
					// Gone, or SetCount left fewer rows, and which ones
					// went is not known.
					return e.Button != window.ButtonRight
				}
			}
			if t := l.table; t != nil && e.Button == window.ButtonLeft {
				if c := t.colAt(e.Pos.X); c >= 0 {
					t.curCol = c
				}
				if e.Clicks != 2 && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 {
					t.cellClick(i, e.Pos.X)
				}
				// A double click on a cell that can be edited edits it
				// instead of activating the row.
				if c := t.colAt(e.Pos.X); e.Clicks == 2 && !t.EditOnF2 && t.editable(c) && !t.Disabled() && t.EditCell(i, c) {
					return true
				}
			}
			if e.Clicks == 2 && e.Button == window.ButtonLeft {
				l.activate(i)
			}
			// Picked above, a right press goes on to the Root, which
			// opens Base.ContextMenu on the List or a widget around it
			// (a Table, a Tree) (#289).
			return e.Button != window.ButtonRight
		case PointerUp:
			if l.dragging {
				l.finishDrag(true)
			} else if l.pressRow >= 0 && l.dnd.deferred && l.selected[l.pressRow] {
				l.pick(l.pressRow, l.pressMods, l.pressMods.Has(window.ModPrimary))
			}
			l.pressRow = -1
			return true
		case PointerCancel:
			l.finishDrag(false)
			l.pressRow = -1
		}
	case *KeyEvent:
		if !e.Pressed || l.count == 0 {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if l.dragging && e.Key == window.KeyEscape {
			l.finishDrag(false)
			l.pressRow = -1 // further motion with the button down must not restart the drag
			return true
		}
		if l.Reorderable && m == window.ModAlt && (e.Key == window.KeyUp || e.Key == window.KeyDown) {
			l.moveSelection(e.Key == window.KeyDown)
			return true
		}
		if m.Has(window.ModCtrl) && (e.Key == window.KeyPageUp || e.Key == window.KeyPageDown) {
			return false // next or previous tab (Tabs)
		}
		key, ok := altNav(e.Key, m, macKeys)
		if !ok {
			return false
		}
		next := -1
		switch key {
		case window.KeyDown:
			next = l.cursor + 1
		case window.KeyUp:
			next = l.cursor - 1
		case window.KeyPageDown:
			next = l.pageFrom(l.cursor, 1)
		case window.KeyPageUp:
			next = l.pageFrom(l.cursor, -1)
		case window.KeyHome:
			next = 0
		case window.KeyEnd:
			next = l.count - 1
		case window.KeySpace:
			if l.Multi && m.Has(window.ModPrimary) {
				l.pick(l.cursor, 0, true)
				return true
			}
			return false
		case window.KeyA:
			if l.Multi && m == window.ModPrimary {
				for k := 0; k < l.count; k++ {
					if !l.IsSectionHeader(k) {
						l.selected[k] = true
					}
				}
				l.notify()
				return true
			}
			return false
		case window.KeyEnter, window.KeyKPEnter:
			if l.cursor < l.count && l.activate(l.cursor) {
				return true
			}
			return false
		default:
			return false
		}
		if !l.Multi && !l.picked && key == window.KeyDown && len(l.selected) == 0 && l.cursor == l.selectableFrom(0, 1) {
			next = l.cursor // nothing selected yet: start at the first row, do not pass over it
		}
		next = max(0, min(next, l.count-1))
		if dir := next - l.cursor; len(l.secRows) > 0 {
			// Pass over headers, the way the key moved (Home forward,
			// End back).
			switch {
			case key == window.KeyHome:
				dir = 1
			case key == window.KeyEnd:
				dir = -1
			case dir == 0:
				dir = 1
			}
			if next = l.selectableFrom(next, sign(dir)); next < 0 {
				return true // nothing but headers
			}
		}
		if m.Has(window.ModPrimary) && l.Multi {
			l.cursor = next // move the cursor without selecting
			l.ScrollToRow(next)
			l.Invalidate()
			return true
		}
		l.pick(next, m, false)
		return true
	case *FocusEvent:
		l.Invalidate()
	}
	return false
}

// altNav decides whether a List or GridView takes a key pressed with
// the modifiers m, and as which key. A press with Alt belongs to the
// application's shortcuts (Alt+Up to the parent folder, Alt+Home), so
// it is left alone. On macOS (mac), where the lists of the system take
// Option+Up and Option+Down to the first and the last item, those two
// act as Home and End.
func altNav(k window.Key, m window.Mods, mac bool) (window.Key, bool) {
	if !m.Has(window.ModAlt) {
		return k, true
	}
	if mac && m&^window.ModShift == window.ModAlt {
		switch k {
		case window.KeyUp:
			return window.KeyHome, true
		case window.KeyDown:
			return window.KeyEnd, true
		}
	}
	return k, false
}

// moved returns the rows a drag or Alt+arrow moves: the selection when
// it holds row i, else row i alone.
func (l *List) moved(i int) []int {
	if l.selected[i] {
		return l.Selected()
	}
	return []int{i}
}

// dragTo follows the pointer during a reorder drag.
func (l *List) dragTo(pos gfx.Point) {
	if !l.dragging {
		if math.Abs(pos.Y+l.s.off.Y-l.pressY) < l.Root().slop() {
			return
		}
		l.dragging = true
		if !l.selected[l.pressRow] {
			l.pick(l.pressRow, 0, false)
			if !l.dragging {
				return // OnSelect changed the rows and ended it
			}
		}
	}
	l.dragPos = pos
	h := l.rowH()
	l.dragGap = l.gapAt(pos.Y + l.s.off.Y)
	l.Invalidate()
	// Scroll when the pointer is near or past the top or bottom edge.
	edge := h
	if (pos.Y < edge || pos.Y > l.rect.H-edge) && l.stopAuto == nil && l.Root() != nil {
		last := time.Time{}
		l.stopAuto = l.Root().Animate(func(now time.Time) bool {
			if !l.dragging {
				l.stopAuto = nil
				return false
			}
			dt := 0.016
			if !last.IsZero() {
				dt = min(now.Sub(last).Seconds(), 0.1)
			}
			last = now
			p := l.dragPos
			var v float64
			switch {
			case p.Y < edge:
				v = -(edge - p.Y) * 12
			case p.Y > l.rect.H-edge:
				v = (p.Y - (l.rect.H - edge)) * 12
			default:
				l.stopAuto = nil
				return false
			}
			l.s.setOffset(gfx.Point{X: l.s.off.X, Y: l.s.off.Y + v*dt})
			l.syncRows()
			l.dragGap = l.gapAt(p.Y + l.s.off.Y)
			l.Invalidate()
			return true
		})
	}
}

// finishDrag ends a reorder drag, moving the rows if apply is set and
// the gap is outside the dragged block.
func (l *List) finishDrag(apply bool) {
	if !l.dragging {
		return
	}
	l.dragging = false
	if l.stopAuto != nil {
		l.stopAuto()
		l.stopAuto = nil
	}
	l.Invalidate()
	if apply && l.pressRow >= 0 {
		l.move(l.moved(l.pressRow), l.dragGap)
	}
}

// moveSelection moves the selected rows (or the cursor row) up or down
// by one.
func (l *List) moveSelection(down bool) {
	rows := l.moved(l.cursor)
	if len(rows) == 0 || slices.ContainsFunc(rows, l.IsSectionHeader) {
		return // section headers stay where the app put them
	}
	to := rows[0] - 1
	if down {
		end := rows[len(rows)-1] + 1
		for end < l.count && l.intoItself(end, movingRows(rows)) {
			end++ // past what is in an open folder, which moves along
		}
		to = end + 1
	}
	if to < 0 || to > l.count {
		return
	}
	l.move(rows, to)
}

// intoItself reports whether the gap before row at, or row at itself, is
// inside a Tree's node that is being moved: under a row moving reports.
func (l *List) intoItself(at int, moving func(int) bool) bool {
	if l.parentHook == nil || at >= l.count {
		return false
	}
	for p := l.parentHook(at); p >= 0; p = l.parentHook(p) {
		if moving(p) {
			return true
		}
	}
	return false
}

// movingRows is intoItself's moving for rows, which are sorted.
func movingRows(rows []int) func(int) bool {
	return func(i int) bool {
		_, ok := slices.BinarySearch(rows, i)
		return ok
	}
}

// activate calls the activate hook and OnActivate for row i and
// reports whether either handled it. A section header is not activated.
func (l *List) activate(i int) bool {
	if i >= l.count || l.IsSectionHeader(i) {
		return false
	}
	handled := false
	if l.activateHook != nil {
		handled = l.activateHook(i)
	}
	if l.OnActivate != nil && i < l.count { // the hook may remove rows
		l.OnActivate(i)
		handled = true
	}
	return handled
}

// move reports a move to the application and selects the rows at their
// new place.
func (l *List) move(rows []int, to int) {
	if len(rows) == 0 {
		return
	}
	if l.intoItself(to, movingRows(rows)) {
		return // a folder does not go into itself
	}
	// A gap inside or at the edges of a contiguous block moves nothing.
	if rows[len(rows)-1]-rows[0] == len(rows)-1 && to >= rows[0] && to <= rows[len(rows)-1]+1 {
		return
	}
	before := 0
	for _, r := range rows {
		if r < to {
			before++
		}
	}
	start := to - before
	// The place of a waiting drop moves with its row. A Tree's follows
	// its node in Refresh instead.
	held, heldTo := &l.dnd.held, -1
	if held.d != nil && held.at.Index < l.count && !l.byNode {
		order := make([]int, l.count)
		for i := range order {
			order[i] = i
		}
		heldTo = slices.Index(MoveRows(order, rows, to), held.at.Index)
	}
	if l.moveHook != nil {
		l.moveHook(rows, to)
		if heldTo >= 0 {
			held.at.Index = heldTo // OnMove may set the moved rows anew
		}
	}
	heldWas := *held
	var follow func() (int, bool)
	if l.followHook != nil {
		follow = l.followHook(rows, to, start)
	}
	if l.OnMove != nil {
		l.OnMove(rows, to)
		if l.moveHook == nil && heldTo >= 0 && *held == heldWas {
			held.at.Index = heldTo // unless RemoveRows and InsertRows did it
		}
	}
	show, done := 0, false
	if follow != nil {
		show, done = follow()
	}
	if !done {
		// By row number; OnMove may have left fewer rows (#323).
		clear(l.selected)
		for k := range rows {
			if start+k < l.count {
				l.selected[start+k] = true
			}
		}
		show = max(0, min(start, l.count-1))
		l.cursor, l.anchor = show, show
	}
	if show >= 0 {
		l.ScrollToRow(show)
	}
	if l.movedHook != nil {
		l.movedHook(rows, to)
	}
	l.Refresh()
	l.notify()
}

// MoveRows applies a List move to s: the elements at rows (sorted,
// distinct indices) go, in order, to the gap before the element that
// was at index to (len(s) for the end). It reorders s in place and
// returns it.
//
//	list.OnMove = func(rows []int, to int) { widget.MoveRows(items, rows, to) }
func MoveRows[T any](s []T, rows []int, to int) []T {
	if len(rows) == 0 {
		return s
	}
	in := make(map[int]bool, len(rows))
	moved := make([]T, 0, len(rows))
	for _, r := range rows {
		if r >= 0 && r < len(s) && !in[r] {
			in[r] = true
			moved = append(moved, s[r])
		}
	}
	rest := make([]T, 0, len(s)-len(moved))
	at := 0
	for i, v := range s {
		if i == to {
			at = len(rest)
		}
		if !in[i] {
			rest = append(rest, v)
		}
	}
	if to >= len(s) {
		at = len(rest)
	}
	n := copy(s, rest[:at])
	n += copy(s[n:], moved)
	copy(s[n:], rest[at:])
	return s
}
