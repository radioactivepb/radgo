package window

import "testing"

// The first state is what a window not yet on screen reads: no event
// before it has been visible, except when it is miniaturized.
func TestMacSuspended(t *testing.T) {
	const visible, hidden = 1<<13 | 1<<1, 1 << 13
	seen := false
	for i, c := range []struct {
		occlusion  uint64
		mini, want bool
	}{
		{hidden, false, false},
		{hidden, true, true},
		{hidden, false, false},
		{visible, false, false},
		{hidden, false, true}, // covered
		{visible, false, false},
		{visible, true, true}, // miniaturizing
		{hidden, true, true},
		{visible, false, false},
	} {
		if got := macSuspended(c.occlusion, c.mini, &seen); got != c.want {
			t.Errorf("step %d: %v, want %v", i, got, c.want)
		}
	}
}

func TestWinOwnerDown(t *testing.T) {
	const parentClosing, otherZoom, parentOpening, otherUnzoom = 1, 2, 3, 4
	for _, c := range []struct {
		was    bool
		status uintptr
		want   bool
	}{
		{false, parentClosing, true},
		{true, parentOpening, false},
		{false, 0, false}, // the app's own ShowWindow
		{true, 0, true},
		{false, otherZoom, false},
		{true, otherUnzoom, true},
	} {
		if got := winOwnerDown(c.was, c.status); got != c.want {
			t.Errorf("winOwnerDown(%v, %d) = %v", c.was, c.status, got)
		}
	}
}
