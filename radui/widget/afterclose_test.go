package widget

import "testing"

func TestAfterClose(t *testing.T) {
	// A host the Root can see close: run by the next Step(nil), once.
	h := &closableHost{testHost: newTestHost(100, 100)}
	r := NewRoot(h, testTheme(t, Light))
	var ran, dropped int
	r.AfterClose(func() { ran++ })
	stop := r.AfterClose(func() { dropped++ })
	stop()
	step := func() {
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	step()
	if ran != 0 {
		t.Fatal("ran while the window was open")
	}
	h.closed.Store(true)
	step()
	step()
	if ran != 1 || dropped != 0 {
		t.Errorf("ran %d, dropped one %d", ran, dropped)
	}

	// A root its loop lets go of without another step.
	h = &closableHost{testHost: newTestHost(100, 100)}
	r = NewRoot(h, testTheme(t, Light))
	ran = 0
	r.AfterClose(func() { ran++ })
	h.closed.Store(true)
	r.retire()
	if ran != 1 {
		t.Errorf("retired: ran %d", ran)
	}
}

// A Host that only has a Close method cannot be seen to close: the
// functions run inside Root.Close.
func TestAfterCloseHostWithClose(t *testing.T) {
	r := NewRoot(&closeOnlyHost{newTestHost(100, 100)}, testTheme(t, Light))
	ran := 0
	r.AfterClose(func() { ran++ })
	r.OnClose = func() bool { return false }
	r.Close()
	if ran != 0 {
		t.Fatal("ran though OnClose refused")
	}
	r.OnClose = nil
	r.Close()
	if ran != 1 {
		t.Errorf("ran %d times", ran)
	}
}

type closeOnlyHost struct{ *testHost }

func (*closeOnlyHost) Close() {}
