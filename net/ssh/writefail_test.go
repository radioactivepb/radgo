package ssh

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
)

var errTestWrite = errors.New("test: write failed")

// failConn is a net.Conn whose writes fail with errTestWrite once fail
// is set; reads are not affected.
type failConn struct {
	net.Conn
	fail atomic.Bool
}

func (c *failConn) Write(p []byte) (int, error) {
	if c.fail.Load() {
		return 0, errTestWrite
	}
	return c.Conn.Write(p)
}

// newFailClient is newFakeClient over a failConn.
func newFailClient(t *testing.T) (*Client, *fakeServer, *failConn) {
	t.Helper()
	cl, sv := net.Pipe()
	t.Cleanup(func() { cl.Close(); sv.Close() })
	fc := &failConn{Conn: cl}
	c := &Client{t: &transport{conn: fc, br: bufio.NewReader(fc), rc: plainCipher{}, wc: plainCipher{}},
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
	return c, s, fc
}

// wantWriteErr fails the test unless err is the test write error.
func wantWriteErr(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, errTestWrite) {
		t.Fatalf("%s: err = %v, want %v", what, err, errTestWrite)
	}
}

// waitFailed waits for the client's reader to end and checks that the
// client failed with the write error and closed the connection.
func waitFailed(t *testing.T, c *Client, s *fakeServer) {
	t.Helper()
	recv(t, c.done, "client loop")
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	wantWriteErr(t, "Client.err", err)
	// The client closed its end, so the server's reader ends.
	for range s.got {
	}
}

// checkFailFast checks that later calls return the write error without
// writing anything, even once the connection would accept writes again.
func checkFailFast(t *testing.T, c *Client, fc *failConn, ch *Channel) {
	t.Helper()
	fc.fail.Store(false)
	_, err := c.OpenSession()
	wantWriteErr(t, "OpenSession after failure", err)
	wantWriteErr(t, "Exec after failure", ch.Exec("true"))
	_, err = ch.Write([]byte("x"))
	wantWriteErr(t, "Write after failure", err)
	_, err = ch.Read(make([]byte, 1))
	wantWriteErr(t, "Read after failure", err)
	_, err = ch.Wait()
	wantWriteErr(t, "Wait after failure", err)
	if err := c.Close(); err != nil {
		t.Fatalf("Close after failure: %v", err)
	}
}

// TestWriteFailureFailsClient (#208): a failed write marks the client
// failed and closes the connection; every pending open, request, read
// and wait returns the write error, and later calls fail fast.
func TestWriteFailureFailsClient(t *testing.T) {
	c, s, fc := newFailClient(t)
	ch := openChannel(t, c, s, 1<<20)
	ch2 := openChannel(t, c, s, 1<<20)

	read := make(chan error, 1)
	go func() {
		_, err := ch.Read(make([]byte, 1))
		read <- err
	}()
	wait := make(chan error, 1)
	go func() {
		_, err := ch.Wait()
		wait <- err
	}()
	exec := make(chan error, 1)
	go func() { exec <- ch2.Exec("sleep 1") }()
	s.next(t, msgChannelRequest)
	open := openAsync(c)
	s.next(t, msgChannelOpen)

	fc.fail.Store(true)
	_, err := ch.Write([]byte("hello"))
	wantWriteErr(t, "Write", err)

	wantWriteErr(t, "pending Read", recv(t, read, "Read"))
	wantWriteErr(t, "pending Wait", recv(t, wait, "Wait"))
	wantWriteErr(t, "pending Exec", recv(t, exec, "Exec"))
	wantWriteErr(t, "pending OpenSession", recv(t, open, "OpenSession"))
	waitFailed(t, c, s)
	checkFailFast(t, c, fc, ch)
}

// TestBackgroundWriteFailureFailsClient (#208): a write the client's
// reader makes on its own (here the reply to a want-reply channel
// request), whose error nobody returns, still fails the client.
func TestBackgroundWriteFailureFailsClient(t *testing.T) {
	c, s, fc := newFailClient(t)
	ch := openChannel(t, c, s, 1<<20)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	read := make(chan error, 1)
	go func() {
		_, err := ch.ReadContext(ctx, make([]byte, 1))
		read <- err
	}()

	fc.fail.Store(true)
	s.send(t, buf{msgChannelRequest}.u32(ch.local).str("keepalive@openssh.com").bool(true))

	wantWriteErr(t, "pending Read", recv(t, read, "Read"))
	waitFailed(t, c, s)
	checkFailFast(t, c, fc, ch)
}

// TestOpenSessionWriteFailureFailsClient (#208): a failed CHANNEL_OPEN
// write fails the client, so the next open does not write again.
func TestOpenSessionWriteFailureFailsClient(t *testing.T) {
	c, s, fc := newFailClient(t)
	ch := openChannel(t, c, s, 1<<20)
	fc.fail.Store(true)
	_, err := c.OpenSession()
	wantWriteErr(t, "OpenSession", err)
	waitFailed(t, c, s)
	checkFailFast(t, c, fc, ch)
}

// TestWriteFailureKeepsDisconnectError (#208 review): when the server's
// DISCONNECT is read after a write already failed, the Client reports
// the *DisconnectError, not the write error.
func TestWriteFailureKeepsDisconnectError(t *testing.T) {
	c, s, _ := newFailClient(t)
	// A write failed (for example EPIPE on a background write racing the
	// server's close) but the DISCONNECT is still buffered for the reader.
	c.t.werrMu.Lock()
	c.t.werr = errTestWrite
	c.t.werrMu.Unlock()
	s.send(t, buf{msgDisconnect}.u32(11).str("going away").str(""))
	s.conn.Close()
	recv(t, c.done, "client loop")
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	var de *DisconnectError
	if !errors.As(err, &de) || de.Reason != 11 || de.Message != "going away" {
		t.Fatalf("Client.err = %v, want *DisconnectError reason 11", err)
	}
	if _, err := c.OpenSession(); !errors.As(err, &de) {
		t.Fatalf("OpenSession after DISCONNECT: err = %v, want *DisconnectError", err)
	}
}

// newTCPFailClient is newFailClient over a TCP loopback conn, whose
// second Close reports net.ErrClosed (net.Pipe's returns nil).
func newTCPFailClient(t *testing.T) (*Client, *failConn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		sv, _ := ln.Accept()
		accepted <- sv
	}()
	cl, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	sv := recv(t, accepted, "accept")
	if sv == nil {
		t.Fatal("accept failed")
	}
	t.Cleanup(func() { sv.Close() })
	fc := &failConn{Conn: cl}
	c := &Client{t: &transport{conn: fc, br: bufio.NewReader(fc), rc: plainCipher{}, wc: plainCipher{}},
		chans: map[uint32]*Channel{}, done: make(chan struct{}), globalCh: make(chan []byte, 1)}
	go c.loop()
	return c, fc
}

// TestCloseAfterWriteFailureTCP (#208 review): after a failed write closed
// a real TCP conn, Close returns nil, not "use of closed network
// connection".
func TestCloseAfterWriteFailureTCP(t *testing.T) {
	c, fc := newTCPFailClient(t)
	fc.fail.Store(true)
	wantWriteErr(t, "write", c.t.write([]byte{msgIgnore}))
	recv(t, c.done, "client loop")
	if err := c.Close(); err != nil {
		t.Fatalf("Close after write failure: %v", err)
	}
}

// TestCloseTwiceTCP (#208 review): a second Close on a real TCP conn
// returns nil.
func TestCloseTwiceTCP(t *testing.T) {
	c, _ := newTCPFailClient(t)
	if err := c.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	recv(t, c.done, "client loop")
}
