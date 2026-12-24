package window

import "testing"

// One sheet is up at a time, the others come in the order they asked,
// and one that is taken out while it waits never comes (Options.Sheet).
func TestSheetQueue(t *testing.T) {
	var q sheetQueue[string]
	if _, ok := q.next(); ok || q.waits() {
		t.Fatal("an empty queue has a sheet")
	}
	q.add("a")
	q.add("b")
	q.add("a") // twice is once
	q.add("c")
	next := func(want string) {
		t.Helper()
		if s, ok := q.next(); !ok || s != want || q.up != want {
			t.Errorf("next: %q, %v; up %q; want %q", s, ok, q.up, want)
		}
	}
	next("a")
	q.add("a") // up already: it does not wait behind itself
	if s, ok := q.next(); ok || q.waits() {
		t.Errorf("a second sheet %q while one is up", s)
	}
	if q.remove("b") {
		t.Error("a waiting sheet was said to be up")
	}
	if !q.remove("a") {
		t.Error("the sheet up was not said to be")
	}
	if !q.waits() {
		t.Error("c does not wait once a is gone")
	}
	next("c") // b was taken out
	if q.remove("b") || q.remove("") || q.up != "c" {
		t.Errorf("removing what is not there changed the queue: up %q", q.up)
	}
	q.remove("c")
	if q.waits() || q.up != "" {
		t.Errorf("queue not empty: up %q, waiting %v", q.up, q.waiting)
	}
	// Hidden and shown again, a sheet goes to the back.
	q.add("a")
	q.add("b")
	next("a")
	q.remove("a")
	q.add("a")
	next("b")
}
