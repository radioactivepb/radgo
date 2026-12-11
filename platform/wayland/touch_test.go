//go:build unix

package wayland

import (
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"
)

func touchPair(t *testing.T) (*Conn, *net.UnixConn) {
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

func readReq(t *testing.T, server *net.UnixConn) (id uint32, op uint16, body []byte) {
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

func TestTouch(t *testing.T) {
	c, server := touchPair(t)
	seat := &Seat{}
	c.Register(&seat.Proxy, seat)
	seat.ver = 9

	// The compositor announces touch.
	server.Write(msg(seat.ID(), 0, order.AppendUint32(nil, SeatPointer|SeatTouch)))
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if seat.Capabilities&SeatTouch == 0 {
		t.Fatal("touch capability not seen")
	}
	touch, err := seat.GetTouch()
	if err != nil {
		t.Fatal(err)
	}
	if id, op, body := readReq(t, server); id != seat.ID() || op != 2 || len(body) != 4 || order.Uint32(body) != touch.ID() {
		t.Fatalf("get_touch = id %d op %d body %v", id, op, body)
	}
	if touch.Version() != 9 {
		t.Errorf("touch version = %d, want the seat's 9", touch.Version())
	}

	var log []string
	add := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	touch.OnDown = func(serial, tm, surf uint32, id int32, x, y Fixed) {
		add("down %d %d %d %d %v %v", serial, tm, surf, id, x.Float(), y.Float())
	}
	touch.OnUp = func(serial, tm uint32, id int32) { add("up %d %d %d", serial, tm, id) }
	touch.OnMotion = func(tm uint32, id int32, x, y Fixed) { add("motion %d %d %v %v", tm, id, x.Float(), y.Float()) }
	touch.OnFrame = func() { add("frame") }
	touch.OnCancel = func() { add("cancel") }
	touch.OnShape = func(id int32, major, minor Fixed) { add("shape %d %v %v", id, major.Float(), minor.Float()) }
	touch.OnOrientation = func(id int32, o Fixed) { add("orientation %d %v", id, o.Float()) }

	ev := func(op uint16, build func(e *Encoder)) {
		var e Encoder
		build(&e)
		server.Write(msg(touch.ID(), op, e.buf))
	}
	ev(0, func(e *Encoder) {
		e.Uint(11)
		e.Uint(1000)
		e.Uint(5)
		e.Int(-2)
		e.Fixed(FixedFrom(10.5))
		e.Fixed(FixedFrom(-3.25))
	})
	ev(5, func(e *Encoder) { e.Int(-2); e.Fixed(FixedFrom(8)); e.Fixed(FixedFrom(4.5)) })
	ev(6, func(e *Encoder) { e.Int(-2); e.Fixed(FixedFrom(-90)) })
	ev(3, func(*Encoder) {})
	ev(2, func(e *Encoder) { e.Uint(1016); e.Int(-2); e.Fixed(FixedFrom(12)); e.Fixed(FixedFrom(0.5)) })
	ev(3, func(*Encoder) {})
	ev(1, func(e *Encoder) { e.Uint(12); e.Uint(1032); e.Int(-2) })
	ev(3, func(*Encoder) {})
	ev(4, func(*Encoder) {})
	for len(log) < 9 {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"down 11 1000 5 -2 10.5 -3.25",
		"shape -2 8 4.5",
		"orientation -2 -90",
		"frame",
		"motion 1016 -2 12 0.5",
		"frame",
		"up 12 1032 -2",
		"frame",
		"cancel",
	}
	if strings.Join(log, "\n") != strings.Join(want, "\n") {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}

	// A short event is a decoding error, not a call with zero values.
	server.Write(msg(touch.ID(), 1, order.AppendUint32(nil, 13)))
	if err := c.Dispatch(); err == nil {
		t.Error("short up event: no error")
	}
}

func TestTouchRelease(t *testing.T) {
	c, server := touchPair(t)
	seat := &Seat{}
	c.Register(&seat.Proxy, seat)
	seat.ver = 7
	touch, _ := seat.GetTouch()
	readReq(t, server)
	frames := 0
	touch.OnFrame = func() { frames++ }
	if err := touch.Release(); err != nil {
		t.Fatal(err)
	}
	if id, op, body := readReq(t, server); id != touch.ID() || op != 0 || len(body) != 0 {
		t.Fatalf("release = id %d op %d body %v", id, op, body)
	}
	server.Write(msg(touch.ID(), 3, nil)) // a frame already on its way
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if frames != 0 {
		t.Error("event delivered after Release")
	}

	// Before v3 wl_touch has no release request: nothing is sent.
	old := &Seat{}
	c.Register(&old.Proxy, old)
	old.ver = 2
	ot, _ := old.GetTouch()
	readReq(t, server)
	if err := ot.Release(); err != nil {
		t.Fatal(err)
	}
	old.Send(9, nil) // marker: the next thing on the wire
	if id, op, _ := readReq(t, server); id != old.ID() || op != 9 {
		t.Errorf("v2 Release sent a request (id %d op %d)", id, op)
	}
}
