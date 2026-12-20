//go:build unix

package wayland

import (
	"net"
	"syscall"
	"testing"
	"time"
)

func TestEncodeDecodeRoundtrip(t *testing.T) {
	var e Encoder
	e.Uint(7)
	e.Int(-3)
	e.Fixed(FixedFrom(1.5))
	e.String("xdg_wm_base")
	e.Array([]byte{1, 2, 3})
	if len(e.buf)%4 != 0 {
		t.Fatalf("body not padded: %d bytes", len(e.buf))
	}
	d := Decoder{b: e.buf}
	if v := d.Uint(); v != 7 {
		t.Errorf("Uint = %d", v)
	}
	if v := d.Int(); v != -3 {
		t.Errorf("Int = %d", v)
	}
	if v := d.Fixed().Float(); v != 1.5 {
		t.Errorf("Fixed = %v", v)
	}
	if v := d.String(); v != "xdg_wm_base" {
		t.Errorf("String = %q", v)
	}
	if v := d.Array(); string(v) != "\x01\x02\x03" {
		t.Errorf("Array = %v", v)
	}
	if d.Err != nil || len(d.b) != 0 {
		t.Errorf("err=%v rest=%d", d.Err, len(d.b))
	}
	d.Uint()
	if d.Err != ErrShortMessage {
		t.Errorf("read past end: err=%v", d.Err)
	}
}

// fakeServer answers get_registry with one global and sync with done.
func TestRegistryAndRoundtrip(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()

	go func() {
		buf := make([]byte, 4096)
		var registry uint32
		for {
			n, err := server.Read(buf)
			if err != nil {
				return
			}
			for p := buf[:n]; len(p) >= 8; {
				id, w := order.Uint32(p), order.Uint32(p[4:])
				size, op := int(w>>16), uint16(w)
				arg := order.Uint32(p[8:])
				if id == 1 && op == 1 { // get_registry
					registry = arg
					var e Encoder
					e.Uint(42)
					e.String("wl_compositor")
					e.Uint(6)
					server.Write(msg(registry, 0, e.buf))
				}
				if id == 1 && op == 0 { // sync
					var e Encoder
					e.Uint(0)
					server.Write(msg(arg, 0, e.buf))
					server.Write(msg(1, 1, order.AppendUint32(nil, arg))) // delete_id
				}
				p = p[size:]
			}
		}
	}()

	d := NewConn(client)
	reg, err := d.GetRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	g, ok := reg.Find("wl_compositor")
	if !ok || g.Name != 42 || g.Version != 6 {
		t.Fatalf("global = %+v, %v", g, ok)
	}
}

func msg(id uint32, op uint16, body []byte) []byte {
	b := order.AppendUint32(nil, id)
	b = order.AppendUint32(b, uint32(8+len(body))<<16|uint32(op))
	return append(b, body...)
}

func fileConn(t *testing.T, fd int) *net.UnixConn {
	t.Helper()
	f := osNewFile(fd)
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	return c.(*net.UnixConn)
}

func TestWake(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()
	c := NewConn(client).conn

	// A wake before waiting is kept.
	c.Wake()
	start := time.Now()
	if got, err := c.DispatchTimeout(time.Minute); got || err != nil || time.Since(start) > time.Second {
		t.Fatalf("pending wake: %v %v after %v", got, err, time.Since(start))
	}
	// And used up.
	if got, err := c.DispatchTimeout(10 * time.Millisecond); got || err != nil {
		t.Fatalf("second wait: %v %v", got, err)
	}
	// A wake during an indefinite wait ends it.
	go func() { time.Sleep(50 * time.Millisecond); c.Wake() }()
	start = time.Now()
	if got, err := c.DispatchTimeout(-1); got || err != nil || time.Since(start) > 5*time.Second {
		t.Fatalf("woken wait: %v %v", got, err)
	}
	// A wake during a blocking Dispatch doesn't break it, and is kept.
	go func() {
		time.Sleep(50 * time.Millisecond)
		c.Wake()
		time.Sleep(50 * time.Millisecond)
		server.Write(msg(99, 0, nil)) // an event for no object
	}()
	if err := c.Dispatch(); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if got, err := c.DispatchTimeout(time.Minute); got || err != nil {
		t.Fatalf("wake kept through Dispatch: %v %v", got, err)
	}
	// Many wakes from many goroutines while waiting in a loop: no wait
	// sleeps through its last wake.
	for range 200 {
		done := make(chan bool)
		go func() { c.Wake(); close(done) }()
		<-done
		if _, err := c.DispatchTimeout(time.Minute); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDestroyedObjectEvents checks that events the server sent before it
// saw a destructor are dropped, and the id is reused only after
// delete_id.
func TestDestroyedObjectEvents(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()
	d := NewConn(client)
	c := d.conn
	x := &XdgSurface{}
	c.Register(&x.Proxy, x)
	configures := 0
	x.OnConfigure = func(uint32) { configures++ }
	id := x.ID()
	x.Destroy()
	server.Write(msg(id, 0, order.AppendUint32(nil, 7))) // a configure already on its way
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if configures != 0 {
		t.Error("configure delivered to a destroyed surface")
	}
	if r := (&Region{}); true {
		c.Register(&r.Proxy, r)
		if r.ID() == id {
			t.Error("id reused before delete_id")
		}
	}
	server.Write(msg(1, 1, order.AppendUint32(nil, id))) // delete_id
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	r := &Region{}
	c.Register(&r.Proxy, r)
	if r.ID() != id {
		t.Errorf("id %d not reused after delete_id (got %d)", id, r.ID())
	}
}

// An array length near 1<<31 is refused, not rounded up past the
// buffer: on 32-bit the rounding overflowed and the slice panicked (bug
// hunt 2, B9). GOARCH=386 runs this on the 32-bit path.
func TestArrayLengthOverflow(t *testing.T) {
	for _, n := range []uint32{0x7ffffffd, 0x7ffffffe, 0x7fffffff, 0x80000000, 0xffffffff, 5} {
		var e Encoder
		e.Uint(n)
		e.Uint(1)
		d := Decoder{b: e.buf}
		if s := d.String(); s != "" || d.Err == nil {
			t.Errorf("length %#x: %q, err %v", n, s, d.Err)
		}
	}
}

// DispatchTimeout(0) dispatches events already waiting on the socket
// (#153). The net package fails a read with a past deadline before trying
// the socket, so an implementation that polls with one reads nothing.
func TestDispatchTimeoutZeroReadsPending(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()
	c := NewConn(client).conn
	got := 0
	cb := &Callback{OnDone: func(uint32) { got++ }}
	c.Register(&cb.Proxy, cb)

	// Nothing waiting: returns at once with nothing read.
	if ok, err := c.DispatchTimeout(0); ok || err != nil {
		t.Fatalf("empty socket: %v %v", ok, err)
	}
	// A write on a Unix socketpair is in the peer's queue when it returns.
	if _, err := server.Write(msg(cb.id, 0, order.AppendUint32(nil, 5))); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.DispatchTimeout(0); !ok || err != nil || got != 1 {
		t.Fatalf("waiting event: %v %v, callbacks %d", ok, err, got)
	}
	// A pending Wake does not stop it reading, and is taken. done
	// destroyed cb, so the next event goes to a new callback.
	cb = &Callback{OnDone: func(uint32) { got++ }}
	c.Register(&cb.Proxy, cb)
	server.Write(msg(cb.id, 0, order.AppendUint32(nil, 6)))
	c.Wake()
	if ok, err := c.DispatchTimeout(0); !ok || err != nil || got != 2 {
		t.Fatalf("after Wake: %v %v, callbacks %d", ok, err, got)
	}
	if ok, err := c.DispatchTimeout(10 * time.Millisecond); ok || err != nil {
		t.Fatalf("wait after zero poll: %v %v", ok, err)
	}
	// A closed peer is reported.
	server.Close()
	if _, err := c.DispatchTimeout(0); err == nil {
		t.Fatal("closed peer: no error")
	}
}
