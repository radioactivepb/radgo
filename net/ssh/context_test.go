package ssh

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// stuck bounds how long a test waits for something that should happen
// almost at once, so that a regression fails instead of hanging until the
// go test timeout. It is a hang detector, not a timing assertion.
const stuck = 30 * time.Second

// recv receives from c, failing the test if nothing comes within stuck.
func recv[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(stuck):
		t.Fatalf("%s: nothing after %v", what, stuck)
		panic("unreachable")
	}
}

// errNotify is a context whose Err reports to blocked the first time it
// returns nil. Channel.waitCtx checks Err under ch.mu just before
// cond.Wait, so once blocked fires, a cancel can only wake the waiter
// through the context.AfterFunc callback.
type errNotify struct {
	context.Context
	blocked chan struct{}
	once    bool
}

func (c *errNotify) Err() error {
	err := c.Context.Err()
	if err == nil && !c.once {
		c.once = true
		close(c.blocked)
	}
	return err
}

// fakeServer is the server end of an authenticated, unencrypted
// connection: it reads every packet the client sends (net.Pipe writes
// block until read) and passes them to got.
type fakeServer struct {
	conn net.Conn
	got  chan []byte
}

func (s *fakeServer) send(t *testing.T, p []byte) {
	t.Helper()
	if err := (plainCipher{}).writePacket(0, s.conn, p); err != nil {
		t.Fatal(err)
	}
}

// next returns the next packet of type typ, skipping others.
func (s *fakeServer) next(t *testing.T, typ byte) []byte {
	t.Helper()
	timeout := time.After(stuck)
	for {
		select {
		case p, ok := <-s.got:
			if !ok {
				t.Fatalf("connection ended before message %d", typ)
			}
			if p[0] == typ {
				return p
			}
		case <-timeout:
			t.Fatalf("no message %d after %v", typ, stuck)
		}
	}
}

func newFakeClient(t *testing.T) (*Client, *fakeServer) {
	t.Helper()
	cl, sv := net.Pipe()
	t.Cleanup(func() { cl.Close(); sv.Close() })
	c := &Client{t: &transport{conn: cl, br: bufio.NewReader(cl), rc: plainCipher{}, wc: plainCipher{}},
		chans: map[uint32]*Channel{}, done: make(chan struct{}), globalCh: make(chan []byte, 1)}
	go c.loop()
	s := &fakeServer{conn: sv, got: make(chan []byte, 64)}
	go func() {
		defer close(s.got)
		br := bufio.NewReader(sv)
		for {
			p, err := (plainCipher{}).readPacket(0, br)
			if err != nil {
				return
			}
			s.got <- p
		}
	}()
	return c, s
}

// openChannel opens a session the fake server confirms with window win.
func openChannel(t *testing.T, c *Client, s *fakeServer, win uint32) *Channel {
	t.Helper()
	type res struct {
		ch  *Channel
		err error
	}
	done := make(chan res, 1)
	go func() {
		ch, err := c.OpenSessionContext(context.Background())
		done <- res{ch, err}
	}()
	p := s.next(t, msgChannelOpen)
	r := &rd{b: p[1:]}
	r.str()
	local := r.u32()
	s.send(t, buf{msgChannelOpenConfirm}.u32(local).u32(100+local).u32(win).u32(1<<15))
	got := recv(t, done, "OpenSessionContext")
	if got.err != nil {
		t.Fatal(got.err)
	}
	return got.ch
}

// TestOpenSessionContextCancel (#151): a cancelled OpenSessionContext
// returns ctx.Err(), and a confirmation that arrives later is answered
// with CHANNEL_CLOSE.
func TestOpenSessionContextCancel(t *testing.T) {
	c, s := newFakeClient(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.OpenSessionContext(ctx)
		done <- err
	}()
	p := s.next(t, msgChannelOpen)
	cancel()
	if err := recv(t, done, "OpenSessionContext"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	r := &rd{b: p[1:]}
	r.str()
	local := r.u32()
	s.send(t, buf{msgChannelOpenConfirm}.u32(local).u32(7).u32(1<<20).u32(1<<15))
	cl := s.next(t, msgChannelClose)
	if r := (&rd{b: cl[1:]}); r.u32() != 7 {
		t.Fatalf("CHANNEL_CLOSE for the wrong channel: %x", cl)
	}
}

// TestChannelContextCancel (#151): ReadContext, WriteContext (no peer
// window), WaitContext and ExecContext return ctx.Err() when ctx ends;
// ExecContext then closes the channel.
func TestChannelContextCancel(t *testing.T) {
	c, s := newFakeClient(t)
	ch := openChannel(t, c, s, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := ch.ReadContext(ctx, make([]byte, 8)); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadContext: (%d, %v)", n, err)
	}
	if n, err := ch.WriteContext(ctx, []byte("x")); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteContext: (%d, %v)", n, err)
	}
	if st, err := ch.WaitContext(ctx); st != -1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitContext: (%d, %v)", st, err)
	}

	// Waiting, then cancelled: cancel only once ReadContext is past its
	// ctx check and about to wait, so the AfterFunc wakeup is what ends it.
	ctx, cancel = context.WithCancel(context.Background())
	nctx := &errNotify{Context: ctx, blocked: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := ch.ReadContext(nctx, make([]byte, 8))
		done <- err
	}()
	recv(t, nctx.blocked, "ReadContext blocking")
	cancel()
	if err := recv(t, done, "blocked ReadContext"); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked ReadContext: %v", err)
	}

	// Data that arrives is still read with a live ctx.
	s.send(t, buf{msgChannelData}.u32(ch.local).str("hi"))
	b := make([]byte, 8)
	if n, err := ch.ReadContext(context.Background(), b); err != nil || string(b[:n]) != "hi" {
		t.Fatalf("ReadContext after data: %q, %v", b[:n], err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	go func() {
		done <- ch.ExecContext(ctx, "true")
	}()
	s.next(t, msgChannelRequest)
	cancel()
	if err := recv(t, done, "ExecContext"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecContext: %v", err)
	}
	s.next(t, msgChannelClose)
}

// TestNewClientContextCancel (#151): the handshake with a server that
// never speaks ends with ctx.Err(), and Dial checks its config first.
func TestNewClientContextCancel(t *testing.T) {
	cl, sv := net.Pipe()
	defer cl.Close()
	defer sv.Close()
	heard := make(chan struct{})
	go func() { // read the client's version line and say nothing
		b := make([]byte, 256)
		for first := true; ; first = false {
			if _, err := sv.Read(b); err != nil {
				return
			}
			if first {
				close(heard)
			}
		}
	}()
	cfg := &ClientConfig{HostKeyCallback: func(string, net.Addr, PublicKey) error { return nil }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := NewClientContext(ctx, cl, "x:22", cfg)
		done <- err
	}()
	// Cancel only once the handshake has started, so the cancel has to
	// reach it through the deadline that the AfterFunc sets.
	recv(t, heard, "client version line")
	cancel()
	if err := recv(t, done, "NewClientContext"); !errors.Is(err, context.Canceled) {
		t.Fatalf("NewClientContext: %v", err)
	}
	if _, err := Dial(context.Background(), "tcp", "127.0.0.1:1", nil); err == nil {
		t.Fatal("Dial with a nil config succeeded")
	}
}

// TestDialContextCancel: Dial to a listener that never answers the
// handshake returns ctx.Err().
func TestDialContextCancel(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		cancel()
		b := make([]byte, 256)
		for {
			if _, err := c.Read(b); err != nil {
				return
			}
		}
	}()
	cfg := &ClientConfig{HostKeyCallback: func(string, net.Addr, PublicKey) error { return nil }}
	done := make(chan error, 1)
	go func() {
		_, err := Dial(ctx, "tcp", l.Addr().String(), cfg)
		done <- err
	}()
	if err := recv(t, done, "Dial"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial: %v", err)
	}
}

// TestChannelCloseWakes (review S2): Close wakes a Read, a Stderr read
// and a Wait blocked on the channel without waiting for the peer's
// CHANNEL_CLOSE, which this fake server never sends.
func TestChannelCloseWakes(t *testing.T) {
	c, s := newFakeClient(t)
	ch := openChannel(t, c, s, 1<<20)
	type res struct {
		what string
		err  error
	}
	done := make(chan res, 3)
	var blocked []chan struct{}
	start := func(what string, f func(context.Context) error) {
		ctx := &errNotify{Context: context.Background(), blocked: make(chan struct{})}
		blocked = append(blocked, ctx.blocked)
		go func() { done <- res{what, f(ctx)} }()
	}
	start("Read", func(ctx context.Context) error {
		_, err := ch.ReadContext(ctx, make([]byte, 8))
		return err
	})
	start("Wait", func(ctx context.Context) error {
		_, err := ch.WaitContext(ctx)
		return err
	})
	for _, b := range blocked {
		recv(t, b, "waiter blocking")
	}
	go func() { // no Context variant: before or after Close, it must end
		_, err := ch.Stderr().Read(make([]byte, 8))
		done <- res{"Stderr", err}
	}()
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	s.next(t, msgChannelClose)
	for range 3 {
		r := recv(t, done, "waiter after Close")
		if !errors.Is(r.err, net.ErrClosed) {
			t.Errorf("%s after Close: %v, want net.ErrClosed", r.what, r.err)
		}
	}
	if _, err := ch.Read(make([]byte, 1)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Read after Close: %v", err)
	}
	if _, err := ch.Write([]byte("x")); err != io.ErrClosedPipe {
		t.Errorf("Write after Close: %v", err)
	}
}
