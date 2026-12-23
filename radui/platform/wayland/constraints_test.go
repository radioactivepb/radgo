//go:build unix

package wayland

import "testing"

func TestPointerLockBindings(t *testing.T) {
	c, server := pipeConn(t)
	ptr, surf := &Pointer{}, &Surface{}
	c.Register(&ptr.Proxy, ptr)
	c.Register(&surf.Proxy, surf)
	rm, pc := &RelativePointerManager{}, &PointerConstraints{}
	c.Register(&rm.Proxy, rm)
	c.Register(&pc.Proxy, pc)

	rel, err := rm.GetRelativePointer(ptr)
	if err != nil {
		t.Fatal(err)
	}
	if id, op, body := readRequest(t, server); id != rm.ID() || op != 1 || len(body) != 8 ||
		order.Uint32(body) != rel.ID() || order.Uint32(body[4:]) != ptr.ID() {
		t.Fatalf("get_relative_pointer = id %d op %d body %v", id, op, body)
	}
	lp, err := pc.LockPointer(surf, ptr, LifetimeOneshot)
	if err != nil {
		t.Fatal(err)
	}
	if id, op, body := readRequest(t, server); id != pc.ID() || op != 1 || len(body) != 20 ||
		order.Uint32(body) != lp.ID() || order.Uint32(body[4:]) != surf.ID() || order.Uint32(body[8:]) != ptr.ID() ||
		order.Uint32(body[12:]) != 0 || order.Uint32(body[16:]) != LifetimeOneshot {
		t.Fatalf("lock_pointer = id %d op %d body %v", id, op, body)
	}

	var got []any
	rel.OnRelativeMotion = func(usec uint64, dx, dy, ux, uy Fixed) {
		got = append(got, usec, dx.Float(), dy.Float(), ux.Float(), uy.Float())
	}
	lp.OnLocked = func() { got = append(got, "locked") }
	lp.OnUnlocked = func() { got = append(got, "unlocked") }
	var b []byte
	for _, v := range []uint32{1, 2, uint32(FixedFrom(1.5)), uint32(FixedFrom(-2)), uint32(FixedFrom(3)), uint32(FixedFrom(-4))} {
		b = order.AppendUint32(b, v)
	}
	server.Write(msg(rel.ID(), 0, b))
	server.Write(msg(lp.ID(), 0, nil))
	server.Write(msg(lp.ID(), 1, nil))
	want := []any{uint64(1)<<32 | 2, 1.5, -2.0, 3.0, -4.0, "locked", "unlocked"}
	for len(got) < len(want) {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event value %d = %v, want %v", i, got[i], want[i])
		}
	}
	if err := lp.SetCursorPositionHint(FixedFrom(1), FixedFrom(2)); err != nil {
		t.Fatal(err)
	}
	if id, op, body := readRequest(t, server); id != lp.ID() || op != 1 || len(body) != 8 {
		t.Fatalf("set_cursor_position_hint = id %d op %d body %v", id, op, body)
	}
}
