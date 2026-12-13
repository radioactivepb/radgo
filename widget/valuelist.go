package widget

import "fmt"

// Option is one choice of a DropdownOf: the text shown for it and the
// value it stands for.
type Option[T comparable] struct {
	Label string // shown in the dropdown and its menu
	Value T      // what Selected returns when this option is chosen
}

// DropdownOf is a Dropdown whose options carry values, so the
// application reads and sets the choice by value instead of keeping its
// own slices of labels and values side by side. It is a Dropdown in
// every other way (keyboard, menu, accessibility: a combo box named by
// the chosen option's label), and the embedded Dropdown's index methods
// still work. Make one with NewDropdownOf.
type DropdownOf[T comparable] struct {
	*Dropdown
	// OnChange is called with the new value when the user picks another
	// option, if set. It replaces the embedded Dropdown's OnChange,
	// which DropdownOf uses itself: do not set d.Dropdown.OnChange.
	OnChange func(value T)

	options []Option[T]
}

// NewDropdownOf returns a dropdown of options with the option whose
// Value is sel chosen (the first such option). A sel that no option has
// shows no text until the user picks one, as an out-of-range index does
// for NewDropdown. options is copied.
func NewDropdownOf[T comparable](options []Option[T], sel T, onChange func(T)) *DropdownOf[T] {
	d := &DropdownOf[T]{OnChange: onChange, options: append([]Option[T](nil), options...)}
	labels := make([]string, len(d.options))
	for i, o := range d.options {
		labels[i] = o.Label
	}
	d.Dropdown = NewDropdown(labels, d.indexOf(sel), func(i int) {
		if d.OnChange != nil && i >= 0 && i < len(d.options) {
			d.OnChange(d.options[i].Value)
		}
	})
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

// Options returns the dropdown's options. The slice is the dropdown's
// own: do not modify it.
func (d *DropdownOf[T]) Options() []Option[T] { return d.options }

// Selected returns the chosen option's value, or the zero T when no
// option is chosen (see HasSelection).
func (d *DropdownOf[T]) Selected() T {
	if i := d.Dropdown.Selected(); i >= 0 && i < len(d.options) {
		return d.options[i].Value
	}
	var zero T
	return zero
}

// HasSelection reports whether an option is chosen, telling a chosen
// zero value from none.
func (d *DropdownOf[T]) HasSelection() bool {
	i := d.Dropdown.Selected()
	return i >= 0 && i < len(d.options)
}

// SetSelected chooses the first option whose Value is v, without
// calling OnChange, and reports whether there was one. When there is
// none the dropdown shows no text and has no selection.
func (d *DropdownOf[T]) SetSelected(v T) bool {
	i := d.indexOf(v)
	d.Select(i)
	return i >= 0
}

// ListOf is a List of items of type T: rows show label(item), and the
// selection is read and set as items, not indices. It owns its items,
// so a reorderable ListOf moves them itself. It is a List in every
// other way (virtualized rows, keyboard, Multi, PaintRow and Row, which
// still get row indices: use Item), and the embedded List's index
// methods still work. Make one with NewListOf.
type ListOf[T comparable] struct {
	*List
	// OnActivate is called with the item on a double click or Enter, if
	// set. It replaces the embedded List's OnActivate, which ListOf uses
	// itself: do not set l.List.OnActivate.
	OnActivate func(item T)
	// OnMove is called with the items in their new order after the user
	// moved rows of a Reorderable list, if set. ListOf has already
	// reordered its items, and Items returns the same slice. It replaces
	// the embedded List's OnMove, which ListOf uses itself: do not set
	// l.List.OnMove.
	OnMove func(items []T)

	items []T
	label func(T) string
}

// NewListOf returns a list of items, each row labeled label(item); a
// nil label uses fmt.Sprint. items is copied.
func NewListOf[T comparable](items []T, label func(T) string) *ListOf[T] {
	if label == nil {
		label = func(v T) string { return fmt.Sprint(v) }
	}
	l := &ListOf[T]{items: append([]T(nil), items...), label: label}
	l.List = NewList(len(l.items), func(i int) string {
		if i < 0 || i >= len(l.items) {
			return ""
		}
		return l.label(l.items[i])
	})
	l.List.OnActivate = func(i int) {
		if l.OnActivate != nil && i >= 0 && i < len(l.items) {
			l.OnActivate(l.items[i])
		}
	}
	l.List.OnMove = func(rows []int, to int) {
		l.items = MoveRows(l.items, rows, to)
		if l.OnMove != nil {
			l.OnMove(l.items)
		}
	}
	return l
}

// Items returns the list's items in row order. The slice is the list's
// own: do not modify it; use SetItems.
func (l *ListOf[T]) Items() []T { return l.items }

// Item returns the item on row i, which must be in range.
func (l *ListOf[T]) Item(i int) T { return l.items[i] }

// SetItems replaces the items (items is copied) and redraws the rows.
// The selection is kept by value: items that were selected stay
// selected wherever they now are, and selected items that are gone are
// dropped, without calling OnSelect. The cursor stays on its item if it
// is still there.
func (l *ListOf[T]) SetItems(items []T) {
	sel := make(map[T]bool, len(l.List.selected))
	for i := range l.List.selected {
		if i < len(l.items) {
			sel[l.items[i]] = true
		}
	}
	var cur T
	hasCur := l.List.cursor >= 0 && l.List.cursor < len(l.items)
	if hasCur {
		cur = l.items[l.List.cursor]
	}
	l.items = append([]T(nil), items...)
	clear(l.List.selected)
	cursor, anchor := -1, -1
	for i, v := range l.items {
		if sel[v] {
			l.List.selected[i] = true
			if anchor < 0 {
				anchor = i
			}
		}
		if hasCur && cursor < 0 && v == cur {
			cursor = i
		}
	}
	if cursor < 0 {
		cursor = max(anchor, 0)
	}
	if anchor < 0 {
		anchor = cursor
	}
	l.List.cursor, l.List.anchor = cursor, anchor
	l.List.SetCount(len(l.items))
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
