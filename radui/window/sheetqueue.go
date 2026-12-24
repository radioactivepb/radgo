package window

import "slices"

// sheetQueue holds the dialogs that one window shows as sheets
// (Options.Sheet): at most one is up, and the others wait in the order
// they asked. AppKit would queue a second sheet itself, but then
// radui would not know which of them is on the screen, and hiding or
// closing a waiting one would depend on AppKit's queue. The zero T
// means no sheet. It has no platform code, so that it is tested
// everywhere.
type sheetQueue[T comparable] struct {
	up      T
	waiting []T
}

// add puts s at the end of the queue, unless it is up or waits already.
func (q *sheetQueue[T]) add(s T) {
	if q.up != s && !slices.Contains(q.waiting, s) {
		q.waiting = append(q.waiting, s)
	}
}

// remove takes s out and reports whether it was up, so that the caller
// takes it off the screen.
func (q *sheetQueue[T]) remove(s T) (wasUp bool) {
	var none T
	if s == none {
		return false
	}
	if q.up == s {
		q.up = none
		return true
	}
	if i := slices.Index(q.waiting, s); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
	}
	return false
}

// waits reports whether a sheet waits and none is up.
func (q *sheetQueue[T]) waits() bool {
	var none T
	return q.up == none && len(q.waiting) > 0
}

// next puts the sheet that waited longest up and returns it, when none
// is up.
func (q *sheetQueue[T]) next() (s T, ok bool) {
	if !q.waits() {
		return s, false
	}
	s = q.waiting[0]
	q.waiting = slices.Delete(q.waiting, 0, 1)
	q.up = s
	return s, true
}
