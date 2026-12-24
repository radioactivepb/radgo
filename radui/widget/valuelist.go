package widget

import (
	"fmt"
	"slices"
)

// Choice is one option of a DropdownOf: the text shown for it and the
// value it stands for. T's values must be comparable at run time too: a
// T of interface type (such as any) holding a slice, map or func panics
// when compared. Values that are not equal to themselves (a float NaN)
// can never be found by value.
type Choice[T comparable] struct {
	Label string // shown in the dropdown and its menu
	Value T      // what SelectedItem returns when this option is chosen
}

// DropdownOf is a Dropdown whose options carry values, so the
// application reads and sets the choice by value instead of keeping its
// own slices of labels and values side by side. It is a Dropdown in
// every other way (keyboard, menu, accessibility: a combo box named by
// the chosen option's label). SelectedItem, SelectItem and OnChange
// work in values, with the same names as ListOf's; the embedded
// Dropdown's index forms (Selected, Select and d.Dropdown.OnChange,
// which is also called, with the index) still work. T has the same
// run-time limits as for Choice. Make one with NewDropdownOf.
//
// Validate (the embedded Dropdown's) receives the index, -1 when no
// option is chosen; use Options()[i].Value for the item:
//
//	opts := d.Options()
//	d.Validate = func(i int) error {
//		if i < 0 || i >= len(opts) || opts[i].Value == "" {
//			return errors.New("Choose a size")
//		}
//		return nil
//	}
type DropdownOf[T comparable] struct {
	*Dropdown
	// OnChange is called with the new value when the user picks another
	// option, if set, before the embedded Dropdown's OnChange.
	OnChange func(value T)

	options []Choice[T]
	bound   bindSlot[T] // BindSelectedItem
}

// NewDropdownOf returns a dropdown of options with the option whose
// Value is sel chosen (the first such option). A sel that no option has
// shows no text until the user picks one, as an out-of-range index does
// for NewDropdown. options is copied.
func NewDropdownOf[T comparable](options []Choice[T], sel T, onChange func(T)) *DropdownOf[T] {
	d := &DropdownOf[T]{OnChange: onChange, options: slices.Clone(options)}
	labels := make([]string, len(d.options))
	for i, o := range d.options {
		labels[i] = o.Label
	}
	d.Dropdown = NewDropdown(labels, d.indexOf(sel), nil)
	d.Dropdown.changeHook = func(i int) {
		if i < 0 || i >= len(d.options) {
			return
		}
		d.bound.report(d.options[i].Value, func() T { v, _ := d.SelectedItem(); return v }, func(v T) {
			if d.OnChange != nil {
				d.OnChange(v)
			}
		})
	}
	return d
}

func (d *DropdownOf[T]) indexOf(v T) int {
	for i, o := range d.options {
		if o.Value == v {
			return i
		}
	}
	return -1
}

// Options returns a copy of the dropdown's options.
func (d *DropdownOf[T]) Options() []Choice[T] { return slices.Clone(d.options) }

// SelectedItem returns the chosen option's value and true, or the zero
// T and false when no option is chosen. The bool tells a chosen zero
// value from none.
func (d *DropdownOf[T]) SelectedItem() (T, bool) {
	if i := d.Dropdown.Selected(); i >= 0 && i < len(d.options) {
		return d.options[i].Value, true
	}
	var zero T
	return zero, false
}

// SelectItem chooses the first option whose Value is v, without
// calling OnChange, and reports whether there was one. When there is
// none the dropdown shows no text and has no selection.
func (d *DropdownOf[T]) SelectItem(v T) bool {
	i := d.indexOf(v)
	d.Select(i)
	return i >= 0
}

// BindSelectedItem keeps the chosen option's value and v in step until
// unbind: the dropdown chooses v's value now and whenever it changes (as
// SelectItem: a value no option has shows no text; v keeps it), and the
// user's picks set v before OnChange is called. The embedded Dropdown's
// BindSelected binds the index instead. Binding again (or
// BindSelectedItem(nil)) ends the previous binding. See Bind.
//
// Experimental: see Value.
func (d *DropdownOf[T]) BindSelectedItem(v *Value[T]) (unbind func()) {
	return d.bound.bind(v, func(x T) {
		if cur, ok := d.SelectedItem(); !ok || cur != x {
			d.SelectItem(x)
		}
	})
}

// ListOf is a List of items of type T: rows show label(item), and the
// selection is read and set as items, not indices. It owns its items,
// so a reorderable ListOf moves them itself. It is a List in every
// other way (virtualized rows, keyboard, Multi, PaintRow and Row, which
// still get row indices: use Item). SelectedItem, SelectedItems,
// SelectItem, OnActivate and OnMove work in items; the embedded List's
// index forms (Selected, SelectedIndex, Select, l.List.OnActivate and
// l.List.OnMove, which are also called, with indices) still work.
// Change the rows only with SetItems, InsertItems and RemoveItems:
// SetCount, InsertRows, RemoveRows and Text belong to ListOf. T has the
// same run-time limits as for Choice. A drag of its rows (OnDragStart)
// carries the dragged items, a []T, as Drag.Items. Make one with
// NewListOf.
type ListOf[T comparable] struct {
	*List
	// OnActivate is called with the item on a double click or Enter, if
	// set, before the embedded List's OnActivate.
	OnActivate func(item T)
	// OnMove is called with a copy of the items in their new order after
	// the user moved rows of a Reorderable list, if set, after the
	// embedded List's OnMove. ListOf has already reordered its items and
	// the selection already follows the moved rows, so SelectedItem
	// inside OnMove returns the moved item.
	OnMove func(items []T)

	items []T
	label func(T) string
	sets  int           // counts the calls of SetItems, InsertItems and RemoveItems
	bound bindSlot[[]T] // BindItems
}

// NewListOf returns a list of items, each row labeled label(item); a
// nil label uses fmt.Sprint. items is copied.
func NewListOf[T comparable](items []T, label func(T) string) *ListOf[T] {
	if label == nil {
		label = func(v T) string { return fmt.Sprint(v) }
	}
	l := &ListOf[T]{items: slices.Clone(items), label: label}
	l.List = NewList(len(l.items), func(i int) string {
		if i < 0 || i >= len(l.items) {
			return ""
		}
		return l.label(l.items[i])
	})
	l.List.activateHook = func(i int) bool {
		if l.OnActivate == nil || i < 0 || i >= len(l.items) {
			return false
		}
		l.OnActivate(l.items[i])
		return true
	}
	l.List.dragItemsHook = func(rows []int) any {
		out := make([]T, 0, len(rows))
		for _, i := range rows {
			if i >= 0 && i < len(l.items) {
				out = append(out, l.items[i])
			}
		}
		return out
	}
	l.List.moveHook = func(rows []int, to int) {
		l.items = MoveRows(l.items, rows, to)
	}
	// An OnMove of the embedded List may set the items in yet another
	// order (SetItems): the moved items are selected where they are then.
	l.List.followHook = func(rows []int, _, start int) func() (int, bool) {
		was, sets := slices.Clone(l.items), l.sets // moveHook has moved them
		return func() (int, bool) {
			if l.sets == sets {
				// By row. Comparing the items to find out would panic on
				// some, such as slices in a ListOf[any].
				return 0, false
			}
			now := rowsNow(was, l.items)
			at := make([]int, len(rows))
			for k := range at {
				if at[k] = now(start + k); at[k] < 0 {
					return 0, false // new values: by row
				}
			}
			clear(l.List.selected)
			for _, i := range at {
				l.List.selected[i] = true
			}
			l.List.cursor, l.List.anchor = at[0], at[0]
			return at[0], true
		}
	}
	l.List.movedHook = func(rows []int, to int) {
		l.bound.report(slices.Clone(l.items), func() []T { return slices.Clone(l.items) }, func(items []T) {
			if l.OnMove != nil {
				l.OnMove(items)
			}
		})
	}
	return l
}

// Items returns a copy of the list's items in row order.
func (l *ListOf[T]) Items() []T { return slices.Clone(l.items) }

// Item returns the item on row i, or the zero T when i is not one of
// the items' rows (out of range, or the rows were changed with SetCount
// instead of SetItems).
func (l *ListOf[T]) Item(i int) T {
	if i < 0 || i >= len(l.items) {
		var zero T
		return zero
	}
	return l.items[i]
}

// SetItems replaces the items (items is copied) and redraws the rows.
// It is the way to change a ListOf's rows: the embedded List's SetCount
// and Text belong to ListOf, and changing them leaves the rows out of
// step with the items.
//
// The selection is kept by value: items that were selected stay
// selected wherever they now are, and selected items that are gone are
// dropped, without calling OnSelect. Equal items are told apart by
// occurrence: if the k-th item equal to v was selected, the k-th item
// equal to v in the new items is selected, if there is one. The cursor
// stays on its item the same way, or else goes to the first item equal
// to it, the first selected row, or row 0. So SetItems(l.Items())
// changes nothing, and a list without Multi never ends up with more than
// one selected row. Values that are not equal to themselves (a float
// NaN) never match, so they lose their selection.
//
// A drag of the list's rows goes on with the same items, told apart the
// same way. It moves nothing if the pressed item of a reorder is gone,
// and no longer reorders if all the items of a drag of OnDragStart are.
func (l *ListOf[T]) SetItems(items []T) {
	type occ struct {
		v T
		k int // the k-th item equal to v, from 0
	}
	// Where each old row stands among its equals.
	old := make([]occ, len(l.items))
	seen := make(map[T]int, len(l.items))
	for i, v := range l.items {
		old[i] = occ{v, seen[v]}
		seen[v]++
	}
	at := func(i int) (occ, bool) {
		if i >= 0 && i < len(old) {
			return old[i], true
		}
		return occ{}, false
	}
	sel := make(map[occ]bool, len(l.List.selected))
	for i := range l.List.selected {
		if o, ok := at(i); ok {
			sel[o] = true
		}
	}
	cur, hasCur := at(l.List.cursor)
	anc, hasAnc := at(l.List.anchor)

	was := l.items
	l.sets++
	l.items = append([]T(nil), items...)
	clear(l.List.selected)
	clear(seen)
	cursor, anchor, firstCur, firstSel := -1, -1, -1, -1
	for i, v := range l.items {
		o := occ{v, seen[v]}
		seen[v]++
		if sel[o] && (l.Multi || firstSel < 0) {
			l.List.selected[i] = true
			if firstSel < 0 {
				firstSel = i
			}
		}
		if hasCur && v == cur.v {
			if firstCur < 0 {
				firstCur = i
			}
			if o.k == cur.k {
				cursor = i
			}
		}
		if hasAnc && o == anc {
			anchor = i
		}
	}
	switch {
	case cursor >= 0:
	case firstCur >= 0:
		cursor = firstCur
	default:
		cursor = max(firstSel, 0)
	}
	if anchor < 0 {
		anchor = firstSel
	}
	if anchor < 0 {
		anchor = cursor
	}
	l.List.cursor, l.List.anchor = cursor, anchor
	var now func(int) int
	editing := l.List.rename.field != nil
	if editing || l.List.rename.slowRow >= 0 || l.List.holdsRows() {
		now = rowsNow(was, l.items)
	}
	if editing {
		// The rename follows its item, or ends with it.
		if row := now(l.List.rename.row); row < 0 {
			l.List.EndEdit(false)
		} else {
			l.List.rename.row = row
		}
	}
	if row := l.List.rename.slowRow; row >= 0 && now(row) != row {
		l.List.cancelSlowEdit() // the click was on another item's row
		l.List.rename.slowRow = -1
	}
	l.List.replaceRows(len(l.items), now)
	if l.List.rename.field != nil {
		l.List.placeEditor()
	}
}

// BindItems keeps the list's items and v in step until unbind: the list
// shows v's items now and whenever they change (as SetItems, so the
// selection stays on its items), and when the user moves rows of a
// Reorderable list, v is set to a copy of the items in their new order
// before OnMove is called. Make v with NewValueFunc(items,
// slices.Equal[[]T]), and replace its slice rather than change it in
// place: SetItems copies what v holds, so a change in place is not seen.
// Binding again (or BindItems(nil)) ends the previous binding. See
// Bind.
//
// Experimental: see Value.
func (l *ListOf[T]) BindItems(v *Value[[]T]) (unbind func()) {
	return l.bound.bind(v, func(items []T) {
		if !slices.Equal(l.items, items) {
			l.SetItems(items)
		}
	})
}

// InsertItems inserts items before row at (0 for the top, the item
// count for the end; at is clamped) and adds their rows with
// List.InsertRows: the selection, the cursor and the view stay on their
// items, as when a chat loads older messages or a log grows.
func (l *ListOf[T]) InsertItems(at int, items ...T) {
	if len(items) == 0 {
		return
	}
	at = min(max(at, 0), len(l.items))
	l.sets++
	l.items = slices.Insert(l.items, at, items...)
	l.List.InsertRows(at, len(items))
}

// RemoveItems removes the n items from row at and their rows, with
// List.RemoveRows: the selection, the cursor and the view stay on the
// items left. Items outside the list are ignored.
func (l *ListOf[T]) RemoveItems(at, n int) {
	if at < 0 {
		n += at
		at = 0
	}
	n = min(n, len(l.items)-at)
	if n <= 0 {
		return
	}
	l.sets++
	l.items = slices.Delete(l.items, at, at+n)
	l.List.RemoveRows(at, n)
}

// SelectedItem returns the first selected item and true, or the zero T
// and false when no row is selected.
func (l *ListOf[T]) SelectedItem() (T, bool) {
	if i := l.SelectedIndex(); i >= 0 && i < len(l.items) {
		return l.items[i], true
	}
	var zero T
	return zero, false
}

// SelectedItems returns the selected items in row order.
func (l *ListOf[T]) SelectedItems() []T {
	rows := l.Selected()
	out := make([]T, 0, len(rows))
	for _, i := range rows {
		if i < len(l.items) {
			out = append(out, l.items[i])
		}
	}
	return out
}

// SelectItem selects only the first row whose item is v, moving the
// cursor there and scrolling it into view, without calling OnSelect,
// and reports whether there was one. When there is none the selection
// is cleared.
func (l *ListOf[T]) SelectItem(v T) bool {
	for i, it := range l.items {
		if it == v {
			l.Select(i)
			return true
		}
	}
	l.Select(-1)
	return false
}
