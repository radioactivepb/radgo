package a11y

import "testing"

// fakeViews stands in for the Objective-C runtime's per-object storage
// that accessibilityFocusedUIElement reads on macOS.
type fakeViews struct {
	answer map[uintptr]uintptr
	retain map[uintptr]bool
	sets   int
}

func (v *fakeViews) set(view, answer uintptr, retain bool) {
	if v.retain == nil {
		v.retain = map[uintptr]bool{}
	}
	v.retain[view] = retain
	if v.answer == nil {
		v.answer = map[uintptr]uintptr{}
	}
	v.answer[view] = answer
	v.sets++
}

// Two adapters, each with its own window, answer each its own focused
// element whatever order they update in (issue #7: with one global
// reply the last one to poll won).
func TestFocusRepliesPerAdapter(t *testing.T) {
	views := &fakeViews{}
	a := &focusReplies{set: views.set}
	b := &focusReplies{set: views.set}
	const (
		viewA, winA, elemA = 0x100, 0x110, 0x120
		viewB, winB, elemB = 0x200, 0x210, 0x220
	)
	a.update(viewA, elemA, winA)
	b.update(viewB, elemB, winB)
	a.update(viewA, elemA, winA)
	if views.answer[viewA] != elemA || views.answer[viewB] != elemB {
		t.Fatalf("answers %#x, want A %#x and B %#x", views.answer, elemA, elemB)
	}
	if views.sets != 2 {
		t.Errorf("%d sets, want 2: an unchanged answer is not set again", views.sets)
	}
	// Nothing focused in B: B answers its window, A is untouched.
	b.update(viewB, 0, winB)
	if views.answer[viewB] != winB || views.answer[viewA] != elemA {
		t.Errorf("answers %#x, want A %#x and B its window %#x", views.answer, elemA, winB)
	}
	// An element is retained by its view; the window, which owns the
	// view, is not (that would be a cycle).
	if !views.retain[viewA] || views.retain[viewB] {
		t.Errorf("retain %v, want A true and B false", views.retain)
	}
	// A forgotten view is set again when it comes back.
	a.forget(viewA)
	a.update(viewA, elemA, winA)
	if views.sets != 4 {
		t.Errorf("%d sets after forget, want 4", views.sets)
	}
}

// Releasing a view that is still alive makes it answer its window,
// unretained, so it keeps no element alive, and forgets it (issue #24).
func TestFocusRepliesRelease(t *testing.T) {
	views := &fakeViews{}
	f := &focusReplies{set: views.set}
	const view, win, elem = 0x100, 0x110, 0x120
	f.update(view, elem, win)
	f.release(view, win)
	if views.answer[view] != win || views.retain[view] {
		t.Fatalf("after release: answer %#x retain %v, want the window %#x unretained", views.answer[view], views.retain[view], win)
	}
	if _, ok := f.last[view]; ok {
		t.Error("released view still remembered")
	}
	// A view adopted again (a new Adapter) is set again.
	f.update(view, elem, win)
	if views.answer[view] != elem || !views.retain[view] {
		t.Errorf("after update: answer %#x retain %v", views.answer[view], views.retain[view])
	}
}
