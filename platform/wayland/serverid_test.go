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
