//go:build unix

package wayland

import (
	"strings"
	"syscall"
	"testing"
)

// serverPair returns a Conn and the compositor's end of its socket.
func serverPair(t *testing.T) (*Conn, interface{ Write([]byte) (int, error) }) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := NewConn(fileConn(t, fds[0])).conn
	server := fileConn(t, fds[1])
	t.Cleanup(func() { c.Close(); server.Close() })
	return c, server
}

// A server new_id outside the server's range, or already in use, is a
// protocol violation. It used to replace the live object, so a data_offer
// naming id 1 took wl_display's place (#157).
func TestServerNewIDChecked(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   func(dev *DataDevice) uint32
		want string
	}{
		{"display", func(*DataDevice) uint32 { return 1 }, "not in the server's range"},
		{"client object", func(d *DataDevice) uint32 { return d.ID() }, "not in the server's range"},
		{"zero", func(*DataDevice) uint32 { return 0 }, "not in the server's range"},
		{"in use", func(*DataDevice) uint32 { return serverIDBase }, "already in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, server := serverPair(t)
			dev := &DataDevice{}
			c.Register(&dev.Proxy, dev)
			offers := 0
			dev.OnDataOffer = func(*DataOffer) { offers++ }
			// A first, valid offer takes serverIDBase.
			server.Write(msg(dev.ID(), 0, order.AppendUint32(nil, serverIDBase)))
			if err := c.Dispatch(); err != nil || offers != 1 {
				t.Fatalf("valid offer: %v, %d offers", err, offers)
			}
			display := c.Lookup(1)
			id := tc.id(dev)
			before := c.Lookup(id)
			server.Write(msg(dev.ID(), 0, order.AppendUint32(nil, id)))
			err := c.Dispatch()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("new_id %#x: err %v, want %q", id, err, tc.want)
			}
			if offers != 1 || c.Lookup(1) != display || c.Lookup(id) != before {
				t.Fatalf("new_id %#x replaced an object: %d offers, id now %T", id, offers, c.Lookup(id))
			}
		})
	}
	// A primary-selection offer is checked the same way.
	c, server := serverPair(t)
	dev := &PrimaryDevice{}
	c.Register(&dev.Proxy, dev)
	server.Write(msg(dev.ID(), 0, order.AppendUint32(nil, 1)))
	if err := c.Dispatch(); err == nil {
		t.Fatal("primary offer with new_id 1: no error")
	}
	if _, ok := c.Lookup(1).(*Display); !ok {
		t.Fatalf("object 1 is %T", c.Lookup(1))
	}
}

// wl_display.delete_id for the display's id or a server id is ignored:
// freeing them let Register hand out id 1 or an id from the server's
// range (#157).
func TestDeleteIDOutsideClientRange(t *testing.T) {
	c, server := serverPair(t)
	dev := &DataDevice{}
	c.Register(&dev.Proxy, dev)
	// One write, so one read takes all three events.
	var batch []byte
	batch = append(batch, msg(dev.ID(), 0, order.AppendUint32(nil, serverIDBase))...)
	batch = append(batch, msg(1, 1, order.AppendUint32(nil, 1))...)
	batch = append(batch, msg(1, 1, order.AppendUint32(nil, serverIDBase))...)
	server.Write(batch)
	if err := c.Dispatch(); err != nil || len(c.rbuf) != 0 {
		t.Fatalf("dispatch: %v, %d bytes left", err, len(c.rbuf))
	}
	if _, ok := c.Lookup(1).(*Display); !ok {
		t.Fatalf("object 1 is %T after delete_id 1", c.Lookup(1))
	}
	if _, ok := c.Lookup(serverIDBase).(*DataOffer); !ok {
		t.Fatalf("server object is %T after delete_id", c.Lookup(serverIDBase))
	}
	cb := &Callback{}
	c.Register(&cb.Proxy, cb)
	if cb.ID() == 1 || cb.ID() >= serverIDBase {
		t.Fatalf("Register handed out id %#x", cb.ID())
	}
}

// wl_display.delete_id for a live client object does not free its id, as
// in libwayland: it used to, so the next Register gave the id to a second
// object and requests on the first acted on it (#157). The id is freed
// when the client destroys the object.
func TestDeleteIDLiveObject(t *testing.T) {
	c, server := serverPair(t)
	s := &Surface{}
	c.Register(&s.Proxy, s)
	id := s.ID()
	server.Write(msg(1, 1, order.AppendUint32(nil, id))) // delete_id
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if c.Lookup(id) != Object(s) {
		t.Fatalf("live surface is %T after delete_id", c.Lookup(id))
	}
	r := &Region{}
	c.Register(&r.Proxy, r)
	if r.ID() == id {
		t.Fatal("live surface's id reused after delete_id")
	}
	// Destroying it frees the id at once: no second delete_id comes.
	s.Destroy()
	if c.Lookup(id) != nil || c.deleted[id] {
		t.Fatalf("destroyed surface still known: %T, deleted=%v", c.Lookup(id), c.deleted[id])
	}
	r2 := &Region{}
	c.Register(&r2.Proxy, r2)
	if r2.ID() != id {
		t.Errorf("id %d not reused after destroy (got %d)", id, r2.ID())
	}
}

// A delete_id for a destroyed object (a zombie) frees its id at once, as
// before.
func TestDeleteIDZombie(t *testing.T) {
	c, server := serverPair(t)
	s := &Surface{}
	c.Register(&s.Proxy, s)
	id := s.ID()
	s.Destroy()
	if _, ok := c.Lookup(id).(zombie); !ok {
		t.Fatalf("destroyed surface is %T, want zombie", c.Lookup(id))
	}
	server.Write(msg(1, 1, order.AppendUint32(nil, id))) // delete_id
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if c.Lookup(id) != nil || len(c.deleted) != 0 {
		t.Fatalf("after delete_id: %T, deleted %v", c.Lookup(id), c.deleted)
	}
	r := &Region{}
	c.Register(&r.Proxy, r)
	if r.ID() != id {
		t.Errorf("id %d not reused after delete_id (got %d)", id, r.ID())
	}
}

// wl_callback.done destroys the callback, so frame callbacks, one per
// frame, do not grow the object map or the id space, whichever order
// done and delete_id come in.
func TestCallbackChurn(t *testing.T) {
	c, server := serverPair(t)
	objects, next := len(c.objects), c.nextID
	done := 0
	for i := 0; i < 1000; i++ {
		cb := &Callback{OnDone: func(uint32) { done++ }}
		c.Register(&cb.Proxy, cb)
		ev := [][]byte{
			msg(cb.ID(), 0, order.AppendUint32(nil, uint32(i))), // done
			msg(1, 1, order.AppendUint32(nil, cb.ID())),         // delete_id
		}
		if i%2 == 1 { // a compositor that deletes the id first
			ev[0], ev[1] = ev[1], ev[0]
		}
		server.Write(append(ev[0], ev[1]...))
		if err := c.Dispatch(); err != nil || len(c.rbuf) != 0 {
			t.Fatalf("dispatch %d: %v, %d bytes left", i, err, len(c.rbuf))
		}
	}
	if done != 1000 {
		t.Errorf("%d done events delivered, want 1000", done)
	}
	if len(c.objects) != objects || len(c.deleted) != 0 || c.nextID > next+1 {
		t.Errorf("leak: objects %d->%d, deleted %d, nextID %d->%d",
			objects, len(c.objects), len(c.deleted), next, c.nextID)
	}
}
