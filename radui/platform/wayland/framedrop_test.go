//go:build unix

package wayland

import "testing"

// A compositor drops the frame callbacks of a destroyed surface without a
// done event: only delete_id comes. The callback, and through OnDone the
// whole window, used to stay in memory for as long as the program ran.
func TestDestroyedSurfaceDropsFrames(t *testing.T) {
	c, server := serverPair(t)
	s := &Surface{}
	c.Register(&s.Proxy, s)
	done := 0
	frame := func() *Callback {
		t.Helper()
		cb, err := s.Frame()
		if err != nil {
			t.Fatal(err)
		}
		cb.OnDone = func(uint32) { done++ }
		return cb
	}
	deleteID := func(id uint32) []byte { return msg(1, 1, order.AppendUint32(nil, id)) }
	dispatch := func(b []byte) {
		t.Helper()
		server.Write(b)
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	first := frame()
	dispatch(append(msg(first.ID(), 0, order.AppendUint32(nil, 5)), deleteID(first.ID())...))
	if done != 1 || len(s.frames) != 0 {
		t.Fatalf("done %d times, %d callbacks kept", done, len(s.frames))
	}

	objects := len(c.objects)
	second := frame()
	if err := s.Destroy(); err != nil {
		t.Fatal(err)
	}
	if o, ok := c.Lookup(second.ID()).(*Callback); ok {
		t.Errorf("callback %d is still kept", o.ID())
	}
	// A done event that was on its way is dropped.
	dispatch(append(msg(second.ID(), 0, order.AppendUint32(nil, 6)), append(deleteID(s.ID()), deleteID(second.ID())...)...))
	if done != 1 {
		t.Error("OnDone called after the surface was destroyed")
	}
	if got := len(c.objects); got != objects-1 {
		t.Errorf("%d objects, want %d", got, objects-1)
	}
	if len(c.deleted) != 0 {
		t.Errorf("%d ids wait for their object's end", len(c.deleted))
	}
}
