package a11y

// focusReplies keeps what each window's content view answers when
// AppKit asks it for accessibilityFocusedUIElement (macOS). The answer
// is stored on the view itself (see nsax_darwin.go), so each view, and
// so each Adapter, answers for its own window; focusReplies only
// remembers the last answer per view to skip setting it again. It has
// no build tag so that it is tested on every platform.
type focusReplies struct {
	set  func(view, answer uintptr, retain bool) // stores answer on view; retain for an element, not the window
	last map[uintptr]uintptr                     // view -> answer last set
}

// update makes view answer focus, its focused element, or win, its
// window, when nothing in it has focus: a nil answer would say that
// nothing has focus at all.
func (f *focusReplies) update(view, focus, win uintptr) {
	want := focus
	if want == 0 {
		want = win
	}
	if old, ok := f.last[view]; ok && old == want {
		return
	}
	if f.last == nil {
		f.last = map[uintptr]uintptr{}
	}
	f.last[view] = want
	f.set(view, want, want == focus)
}

// forget drops view, which may be gone, without touching it.
func (f *focusReplies) forget(view uintptr) { delete(f.last, view) }

// release makes view, which must still be alive, answer win, its window,
// as when nothing has focus, and forgets it. The view then retains no
// element (issue #24).
func (f *focusReplies) release(view, win uintptr) {
	f.forget(view)
	f.set(view, win, false)
}
