//go:build unix

package wayland

import (
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

// extObject is a binding written the way code outside the package
// writes one: it uses only exported names.
type extObject struct {
	Proxy
	events []uint16
}

func (o *extObject) Dispatch(op uint16, _ *Decoder) error {
	o.events = append(o.events, op)
	return nil
}

func pipeConn(t *testing.T) (*Conn, *net.UnixConn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	d := NewConn(client)
	t.Cleanup(func() { d.Conn().Close(); server.Close() })
	return d.Conn(), server
}

// readRequest reads one request from the server end of the socket.
func readRequest(t *testing.T, server *net.UnixConn) (id uint32, op uint16, body []byte) {
	t.Helper()
	server.SetReadDeadline(time.Now().Add(5 * time.Second))
	h := make([]byte, headerSize)
	if _, err := io.ReadFull(server, h); err != nil {
		t.Fatal(err)
	}
	id, w := order.Uint32(h), order.Uint32(h[4:])
	body = make([]byte, int(w>>16)-headerSize)
	if _, err := io.ReadFull(server, body); err != nil {
		t.Fatal(err)
	}
	return id, uint16(w), body
}

func TestSendDestructorDropsLateEvents(t *testing.T) {
	c, server := pipeConn(t)
	o := &extObject{}
	c.Register(&o.Proxy, o)
	id := o.ID()

	server.Write(msg(id, 2, nil))
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if len(o.events) != 1 {
		t.Fatalf("event before destroy: got %v", o.events)
	}

	if err := o.SendDestructor(3, func(e *Encoder) { e.Uint(5) }); err != nil {
		t.Fatal(err)
	}
	gid, gop, body := readRequest(t, server)
	if gid != id || gop != 3 || len(body) != 4 || order.Uint32(body) != 5 {
		t.Fatalf("request = id %d op %d body %v", gid, gop, body)
	}

	// An event the server sent before it saw the destructor.
	server.Write(msg(id, 2, nil))
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if len(o.events) != 1 {
		t.Errorf("event delivered after destructor: %v", o.events)
	}
	r := &extObject{}
	c.Register(&r.Proxy, r)
	if r.ID() == id {
		t.Error("id reused before delete_id")
	}
	server.Write(msg(1, 1, order.AppendUint32(nil, id))) // delete_id
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	n := &extObject{}
	c.Register(&n.Proxy, n)
	if n.ID() != id {
		t.Errorf("id %d not reused after delete_id (got %d)", id, n.ID())
	}
}

func TestSendDestructorServerObject(t *testing.T) {
	c, server := pipeConn(t)
	o := &extObject{}
	const sid = serverIDBase + 1
	c.registerServer(sid, &o.Proxy, o)
	if err := o.SendDestructor(0, nil); err != nil {
		t.Fatal(err)
	}
	if gid, gop, body := readRequest(t, server); gid != sid || gop != 0 || len(body) != 0 {
		t.Fatalf("request = id %#x op %d body %v", gid, gop, body)
	}
	if c.Lookup(sid) != nil {
		t.Error("server object still registered after its destructor")
	}
	server.Write(msg(sid, 0, nil))
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if len(o.events) != 0 {
		t.Errorf("event delivered after destructor: %v", o.events)
	}
}

func TestNewChildVersion(t *testing.T) {
	c, server := pipeConn(t)
	reg := &Registry{}
	c.Register(&reg.Proxy, reg)
	parent := &extObject{}
	if err := reg.Bind(Global{Name: 7, Interface: "ext_manager_v1", Version: 3}, 5, &parent.Proxy, parent); err != nil {
		t.Fatal(err)
	}
	readRequest(t, server) // bind
	if parent.Version() != 3 {
		t.Fatalf("bound version = %d, want 3", parent.Version())
	}
	child := &extObject{}
	parent.NewChild(&child.Proxy, child)
	if child.Version() != 3 {
		t.Errorf("child version = %d, want 3", child.Version())
	}
	if c.Lookup(child.ID()) != child {
		t.Error("child not registered")
	}
	if err := parent.Send(1, func(e *Encoder) { e.Uint(child.ID()) }); err != nil {
		t.Fatal(err)
	}
	if gid, gop, body := readRequest(t, server); gid != parent.ID() || gop != 1 || order.Uint32(body) != child.ID() {
		t.Fatalf("request = id %d op %d body %v", gid, gop, body)
	}
	server.Write(msg(child.ID(), 4, nil))
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if len(child.events) != 1 || child.events[0] != 4 {
		t.Errorf("child events = %v", child.events)
	}
	plain := &extObject{}
	c.Register(&plain.Proxy, plain)
	if plain.Version() != 0 {
		t.Errorf("Register version = %d, want 0", plain.Version())
	}
}

func TestEncoderNullString(t *testing.T) {
	var e Encoder
	e.NullString()
	e.String("")
	e.Uint(9)
	want := []byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 9, 0, 0, 0}
	if string(e.buf) != string(want) {
		t.Fatalf("encoded % x, want % x", e.buf, want)
	}
	d := Decoder{b: e.buf}
	if s := d.String(); s != "" {
		t.Errorf("null string decodes as %q", s)
	}
	if s := d.String(); s != "" {
		t.Errorf("empty string decodes as %q", s)
	}
	if v := d.Uint(); v != 9 || d.Err != nil {
		t.Errorf("next arg = %d, err %v", v, d.Err)
	}
}

// TestNullStringOnWire sends a request shaped like
// xdg_session_manager_v1.get_session(new_id, reason, session_id) with a
// null session_id.
func TestNullStringOnWire(t *testing.T) {
	c, server := pipeConn(t)
	m := &extObject{}
	c.Register(&m.Proxy, m)
	s := &extObject{}
	m.NewChild(&s.Proxy, s)
	err := m.Send(1, func(e *Encoder) {
		e.Uint(s.ID())
		e.Uint(1)
		e.NullString()
	})
	if err != nil {
		t.Fatal(err)
	}
	id, op, body := readRequest(t, server)
	if id != m.ID() || op != 1 || len(body) != 12 {
		t.Fatalf("request = id %d op %d body % x", id, op, body)
	}
	if order.Uint32(body) != s.ID() || order.Uint32(body[4:]) != 1 || order.Uint32(body[8:]) != 0 {
		t.Errorf("body % x", body)
	}
}
