package window

import "testing"

// TestReleases: the first release the app was not given is the one a late
// drag ends at, whatever waits behind it (#187).
func TestReleases(t *testing.T) {
	a := &App{}
	var r releases[int]
	push := func(n int) {
		for range n {
			a.push(ButtonEvent{})
		}
	}
	if r.next(a) != nil {
		t.Fatal("a release out of nothing")
	}
	push(2) // 1 a move, 2 its release
	r.add(a, true, 10)
	push(2) // 3 a press, 4 its release
	r.add(a, false, 20)
	push(2) // 5 and 6 another click
	r.add(a, true, 30)
	for _, c := range []struct {
		at   uint64
		want int
		drag bool
	}{{0, 10, true}, {1, 10, true}, {2, 20, false}, {3, 20, false}, {4, 30, true}, {5, 30, true}} {
		a.at = c.at
		if up := r.next(a); up == nil || up.at != c.want || up.drag != c.drag {
			t.Errorf("at event %d: %+v, want %d, %v", c.at, up, c.want, c.drag)
		}
	}
	// A used one stays in front of the click behind it.
	a.at = 1
	r.next(a).drag = false
	if up := r.next(a); up == nil || up.at != 10 || up.drag {
		t.Errorf("after its drag: %+v, want the same release, used", up)
	}
	a.at = 6
	if up := r.next(a); up != nil {
		t.Errorf("%+v after the app was given all", up)
	}
	push(1)
	if r.add(a, true, 40); len(r) != 1 {
		t.Errorf("%d releases kept, want the new one only", len(r))
	}
}
