//go:build linux

package window

import "testing"

// SetMinSize, SetMaxSize and SetIcon commit nothing of their own while
// the window geometry waits for its frame: a commit without the buffer
// would apply it early, and Mutter then opens the window larger.
func TestWaylandNoCommitBeforeFrame(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	s := newWlFake(t, wlFakeOptions{Icons: true})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "fake", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	id := w.be.(*wlWindow).surface.ID()
	const attach, commit = 1, 6
	ops := func(op uint16) (n int) {
		for _, r := range s.requests("wl_surface") {
			if r.id == id && r.op == op {
				n++
			}
		}
		return n
	}
	mins := func() int {
		n := 0
		for _, r := range s.requests("xdg_toplevel") {
			if r.op == 8 { // set_min_size
				n++
			}
		}
		return n
	}
	// limits sets state and waits until the fake has it.
	limits := func(size int) {
		t.Helper()
		n := mins()
		if err := w.SetMinSize(size, size); err != nil {
			t.Fatal(err)
		}
		if err := w.SetIcon(demoIconImage(16)); err != nil {
			t.Fatal(err)
		}
		if err := w.SetMaxSize(2000, 2000); err != nil {
			t.Fatal(err)
		}
		wlPump(t, a, "limits", func() bool { return mins() >= n+2 }) // SetMaxSize sends it again
	}
	frame := func() {
		t.Helper()
		n := ops(attach)
		w.Framebuffer()
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
		wlPump(t, a, "frame", func() bool { return ops(attach) > n && ops(commit) > n })
	}
	limits(100)
	if n := ops(commit); n != 1 { // the one that asks for the first configure
		t.Errorf("%d commits before the first frame, want 1", n)
	}
	frame()

	// With a frame shown there is nothing to wait for.
	n := ops(commit)
	limits(110)
	wlPump(t, a, "a commit", func() bool { return ops(commit) >= n+3 })

	// A new size waits for its frame again.
	if err := w.SetSize(400, 300); err != nil {
		t.Fatal(err)
	}
	n = ops(commit)
	limits(120)
	if got := ops(commit); got != n {
		t.Errorf("%d commits between SetSize and its frame, want none", got-n)
	}
}
