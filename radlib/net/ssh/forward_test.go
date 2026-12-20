package ssh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/socks"
)

// fwdServer is an SSH server for the forwarding tests, on top of
// rekeyServer: it answers direct-tcpip opens by calling a target
// handler on an in-memory pipe, accepts tcpip-forward requests and can
// open forwarded-tcpip channels. Nothing touches the network.
type fwdServer struct {
	s       *rekeyServer
	wmu     sync.Mutex
	targets map[string]func(net.Conn)

	mu       sync.Mutex
	chans    map[uint32]*fwdChan
	next     uint32
	forwards map[string]bool // "host:port" of active remote forwards
	cancels  chan string
	opened   chan uint32 // ids confirmed by the client
	refused  chan uint32

	slowReq     chan struct{} // a tcpip-forward for slow.test came
	slowRelease chan struct{} // closed: answer it
}

type fwdChan struct {
	remote uint32
	conn   net.Conn // the server's end of the pipe to the target
	in     chan []byte
	closed bool
}

func (f *fwdServer) write(p []byte) error {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	return f.s.write(p)
}

// fwdStartServer runs a server on conn; it ends when conn does.
func fwdStartServer(t *testing.T, conn net.Conn, targets map[string]func(net.Conn)) *fwdServer {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fwdServer{s: &rekeyServer{conn: conn, br: bufio.NewReader(conn), key: key}, targets: targets,
		chans: map[uint32]*fwdChan{}, forwards: map[string]bool{}, cancels: make(chan string, 8),
		opened: make(chan uint32, 8), refused: make(chan uint32, 8),
		slowReq: make(chan struct{}, 1), slowRelease: make(chan struct{})}
	go func() {
		defer conn.Close()
		if err := f.s.start("chacha20-poly1305@openssh.com"); err != nil {
			return
		}
		f.serve()
	}()
	return f
}

func (f *fwdServer) addChan(remote uint32, conn net.Conn) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next
	f.next++
	ch := &fwdChan{remote: remote, conn: conn, in: make(chan []byte, 1024)}
	f.chans[id] = ch
	go func() { // client -> target
		for b := range ch.in {
			if _, err := conn.Write(b); err != nil {
				break
			}
		}
		conn.Close()
	}()
	return id
}

// pump copies target -> client until the target ends.
func (f *fwdServer) pump(id uint32) {
	f.mu.Lock()
	ch := f.chans[id]
	f.mu.Unlock()
	b := make([]byte, 8192)
	for {
		n, err := ch.conn.Read(b)
		if n > 0 {
			if f.write(buf{msgChannelData}.u32(ch.remote).bytes(b[:n])) != nil {
				return
			}
		}
		if err != nil {
			f.write(buf{msgChannelEOF}.u32(ch.remote))
			f.closeChan(id)
			return
		}
	}
}

func (f *fwdServer) closeChan(id uint32) {
	f.mu.Lock()
	ch := f.chans[id]
	if ch == nil || ch.closed {
		f.mu.Unlock()
		return
	}
	ch.closed = true
	close(ch.in)
	f.mu.Unlock()
	f.write(buf{msgChannelClose}.u32(ch.remote))
}

func (f *fwdServer) serve() {
	for {
		p, err := f.s.read()
		if err != nil {
			return
		}
		r := &rd{b: p[1:]}
		switch p[0] {
		case msgChannelOpen:
			typ := r.str()
			sender, _, _ := r.u32(), r.u32(), r.u32()
			var target string
			switch typ {
			case "direct-tcpip":
				host, port := r.str(), r.u32()
				target = net.JoinHostPort(host, strconv.Itoa(int(port)))
			case "direct-streamlocal@openssh.com":
				target = "unix:" + r.str()
			}
			h := f.targets[target]
			if h == nil {
				f.write(buf{msgChannelOpenFailure}.u32(sender).u32(2).str("connect failed").str(""))
				continue
			}
			a, b := fwdPipe()
			go h(b)
			id := f.addChan(sender, a)
			f.write(buf{msgChannelOpenConfirm}.u32(sender).u32(id).u32(1 << 30).u32(32768))
			go f.pump(id)
		case msgChannelOpenConfirm:
			id, remote := r.u32(), r.u32()
			f.mu.Lock()
			f.chans[id].remote = remote
			f.mu.Unlock()
			f.opened <- id
			go f.pump(id)
		case msgChannelOpenFailure:
			f.refused <- r.u32()
		case msgChannelData:
			id, d := r.u32(), r.bytes()
			f.mu.Lock()
			if ch := f.chans[id]; ch != nil && !ch.closed {
				ch.in <- append([]byte(nil), d...)
			}
			f.mu.Unlock()
		case msgChannelEOF, msgChannelClose:
			f.closeChan(r.u32())
		case msgGlobalRequest:
			name, want := r.str(), r.bool()
			host, port := r.str(), r.u32()
			switch name {
			case "tcpip-forward":
				if host == "slow.test" {
					// Answer only when the test says so, from another
					// goroutine so the read loop goes on.
					f.slowReq <- struct{}{}
					go func() {
						<-f.slowRelease
						f.mu.Lock()
						f.forwards["slow.test:40000"] = true
						f.mu.Unlock()
						f.write(buf{msgRequestSuccess}.u32(40000))
					}()
					continue
				}
				reply := buf{msgRequestSuccess}
				if port == 0 {
					port = 40000
					reply = reply.u32(port)
				}
				if host == "refuse.test" {
					reply = buf{msgRequestFailure}
				} else {
					f.mu.Lock()
					f.forwards[net.JoinHostPort(host, strconv.Itoa(int(port)))] = true
					f.mu.Unlock()
				}
				if want {
					f.write(reply)
				}
			case "cancel-tcpip-forward":
				f.mu.Lock()
				delete(f.forwards, net.JoinHostPort(host, strconv.Itoa(int(port))))
				f.mu.Unlock()
				f.cancels <- net.JoinHostPort(host, strconv.Itoa(int(port)))
			}
		}
	}
}

// openForwarded opens a forwarded-tcpip channel for host:port and returns
// the server's end of it.
func (f *fwdServer) openForwarded(t *testing.T, host string, port uint32) (net.Conn, error) {
	a, b := net.Pipe()
	id := f.addChan(0, a)
	f.write(buf{msgChannelOpen}.str("forwarded-tcpip").u32(id).u32(1 << 30).u32(32768).str(host).u32(port).str("198.51.100.7").u32(5555))
	select {
	case got := <-f.opened:
		if got != id {
			t.Fatalf("confirmed %d, want %d", got, id)
		}
		return b, nil
	case got := <-f.refused:
		return nil, errors.New("refused " + strconv.Itoa(int(got)))
	case <-time.After(stuck):
		t.Fatal("no answer to forwarded-tcpip")
	}
	return nil, nil
}

// fwdPipe is net.Pipe with buffered writes, so that both ends can send
// their SSH version line at once.
func fwdPipe() (net.Conn, net.Conn) {
	a, b := net.Pipe()
	return fwdBuffered(a), fwdBuffered(b)
}

type fwdBufConn struct {
	net.Conn
	mu     sync.Mutex
	q      chan []byte // nil element: close after the queued writes
	closed bool
}

func fwdBuffered(c net.Conn) net.Conn {
	w := &fwdBufConn{Conn: c, q: make(chan []byte, 4096)}
	go func() {
		defer c.Close()
		for b := range w.q {
			if b == nil {
				return
			}
			if _, err := c.Write(b); err != nil {
				return
			}
		}
	}()
	return w
}

func (w *fwdBufConn) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, net.ErrClosed
	}
	w.q <- append([]byte{}, b...)
	return len(b), nil
}

func (w *fwdBufConn) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		w.q <- nil
	}
	return nil
}

func fwdEcho(c net.Conn) {
	defer c.Close()
	io.Copy(c, c)
}

func fwdTestConfig() *ClientConfig {
	return &ClientConfig{User: "u", HostKeyCallback: func(string, net.Addr, PublicKey) error { return nil }}
}

// fwdClient returns a Client connected over a pipe to a fwdServer.
func fwdClient(t *testing.T, targets map[string]func(net.Conn)) (*Client, *fwdServer) {
	t.Helper()
	cl, sv := fwdPipe()
	f := fwdStartServer(t, sv, targets)
	c, err := NewClient(cl, "fwd.test", fwdTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, f
}

func TestForwardDial(t *testing.T) {
	c, _ := fwdClient(t, map[string]func(net.Conn){"db.internal:5432": fwdEcho, "unix:/run/app.sock": fwdEcho})
	ctx := context.Background()
	for _, tc := range [][2]string{{"tcp", "db.internal:5432"}, {"unix", "/run/app.sock"}} {
		conn, err := c.Dial(ctx, tc[0], tc[1])
		if err != nil {
			t.Fatal(err)
		}
		if conn.RemoteAddr().String() != tc[1] || conn.RemoteAddr().Network() != tc[0] {
			t.Errorf("RemoteAddr %v", conn.RemoteAddr())
		}
		msg := bytes.Repeat([]byte("hello through ssh "), 20000) // > one window
		go conn.Write(msg)
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("echo: %v", err)
		}
		conn.Close()
		if _, err := conn.Read(got); !errors.Is(err, net.ErrClosed) {
			t.Errorf("read after close: %v", err)
		}
	}
	if _, err := c.Dial(ctx, "tcp", "nowhere:1"); err == nil || !strings.Contains(err.Error(), "connect failed") {
		t.Fatalf("dial to nowhere: %v", err)
	}
	if _, err := c.Dial(ctx, "udp", "x:1"); err == nil {
		t.Fatal("udp accepted")
	}
	if _, err := c.Dial(ctx, "tcp", "noport"); err == nil {
		t.Fatal("address without port accepted")
	}
}

func TestForwardDeadlines(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	c, _ := fwdClient(t, map[string]func(net.Conn){"slow:1": func(c net.Conn) { <-block; c.Close() }})
	conn, err := c.Dial(context.Background(), "tcp", "slow:1")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	start := time.Now()
	_, err = conn.Read(make([]byte, 1))
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read past deadline: %v", err)
	}
	if time.Since(start) > stuck {
		t.Fatal("deadline did not fire")
	}
	// A deadline moved into the past wakes a blocked Read.
	conn.SetReadDeadline(time.Time{})
	done := make(chan error, 1)
	go func() { _, err := conn.Read(make([]byte, 1)); done <- err }()
	time.Sleep(20 * time.Millisecond)
	conn.SetReadDeadline(time.Unix(1, 0))
	if err := recv(t, done, "woken read"); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("woken read: %v", err)
	}
}

func TestForwardEOF(t *testing.T) {
	c, _ := fwdClient(t, map[string]func(net.Conn){"hi:1": func(c net.Conn) { c.Write([]byte("hi")); c.Close() }})
	conn, err := c.Dial(context.Background(), "tcp", "hi:1")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	b, err := io.ReadAll(conn)
	if err != nil || string(b) != "hi" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestForwardDialClient(t *testing.T) {
	// The bastion forwards to an inner SSH server, which reaches a
	// database only it can see.
	inner := func(conn net.Conn) {
		fwdStartServer(t, conn, map[string]func(net.Conn){"db:5432": fwdEcho})
	}
	bastion, _ := fwdClient(t, map[string]func(net.Conn){"inner.lan:22": inner})
	ctx, cancel := context.WithTimeout(context.Background(), stuck)
	defer cancel()
	c, err := bastion.DialClient(ctx, "inner.lan:22", fwdTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := c.Dial(ctx, "tcp", "db:5432")
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("select 1"))
	got := make([]byte, 8)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "select 1" {
		t.Fatalf("%q %v", got, err)
	}
	c.Close()
	// The bastion stays usable.
	if _, err := bastion.Dial(ctx, "tcp", "inner.lan:22"); err != nil {
		t.Fatalf("bastion after inner close: %v", err)
	}
	if _, err := bastion.DialClient(ctx, "inner.lan:22", nil); err == nil {
		t.Fatal("nil config accepted")
	}
}

func TestForwardListen(t *testing.T) {
	c, f := fwdClient(t, nil)
	ctx := context.Background()
	ln, err := c.Listen(ctx, "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	if ln.Addr().String() != "localhost:40000" {
		t.Fatalf("Addr %v", ln.Addr())
	}
	srvSide, err := f.openForwarded(t, "localhost", 40000)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if conn.RemoteAddr().String() != "198.51.100.7:5555" {
		t.Errorf("RemoteAddr %v", conn.RemoteAddr())
	}
	go srvSide.Write([]byte("ping"))
	b := make([]byte, 4)
	if _, err := io.ReadFull(conn, b); err != nil || string(b) != "ping" {
		t.Fatalf("%q %v", b, err)
	}
	conn.Write([]byte("pong"))
	if _, err := io.ReadFull(srvSide, b); err != nil || string(b) != "pong" {
		t.Fatalf("%q %v", b, err)
	}
	conn.Close()

	// A forward nobody asked for is refused.
	if _, err := f.openForwarded(t, "localhost", 41000); err == nil {
		t.Fatal("unrequested forward accepted")
	}
	// A full backlog is refused rather than buffered without bound.
	for i := 0; i < maxPendingAccepts; i++ {
		if _, err := f.openForwarded(t, "localhost", 40000); err != nil {
			t.Fatalf("pending %d: %v", i, err)
		}
	}
	if _, err := f.openForwarded(t, "localhost", 40000); err == nil {
		t.Fatal("backlog not bounded")
	}
	ln.Close()
	if got := recv(t, f.cancels, "cancel-tcpip-forward"); got != "localhost:40000" {
		t.Fatalf("cancelled %q", got)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("accept after close: %v", err)
	}
	if _, err := f.openForwarded(t, "localhost", 40000); err == nil {
		t.Fatal("forward after close accepted")
	}

	if _, err := c.Listen(ctx, "tcp", "refuse.test:80"); err == nil {
		t.Fatal("refused forward reported success")
	}
	// Global requests still pair with their answers after a refusal.
	ln2, err := c.Listen(ctx, "tcp", "0.0.0.0:8080")
	if err != nil || ln2.Addr().String() != "0.0.0.0:8080" {
		t.Fatalf("%v %v", ln2, err)
	}
	ln2.Close()
}

// TestForwardListenLate checks a tcpip-forward whose caller gave up:
// Close of another Listener does not wait behind it, and the forward the
// server grants late is cancelled.
func TestForwardListenLate(t *testing.T) {
	c, f := fwdClient(t, nil)
	ln, err := c.Listen(context.Background(), "tcp", "localhost:7000")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := c.Listen(ctx, "tcp", "slow.test:0")
		errc <- err
	}()
	recv(t, f.slowReq, "slow tcpip-forward")
	cancel()
	if err := recv(t, errc, "Listen result"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Listen after cancel: %v", err)
	}
	// globalMu is still held for the late answer; Close must not wait.
	closed := make(chan struct{})
	go func() { ln.Close(); close(closed) }()
	recv(t, closed, "Close behind a pending tcpip-forward")
	if got := recv(t, f.cancels, "cancel of localhost:7000"); got != "localhost:7000" {
		t.Fatalf("cancelled %q", got)
	}
	close(f.slowRelease)
	if got := recv(t, f.cancels, "cancel of the late forward"); got != "slow.test:40000" {
		t.Fatalf("cancelled %q", got)
	}
	// Requests still pair with their answers.
	ln2, err := c.Listen(context.Background(), "tcp", "localhost:7001")
	if err != nil || ln2.Addr().String() != "localhost:7001" {
		t.Fatalf("%v %v", ln2, err)
	}
	// A second Listen on the same address fails without asking the
	// server, so the first forward stays.
	if _, err := c.Listen(context.Background(), "tcp", "localhost:7001"); err == nil {
		t.Fatal("duplicate Listen worked")
	}
	f.mu.Lock()
	still := f.forwards["localhost:7001"]
	f.mu.Unlock()
	if !still {
		t.Fatal("duplicate Listen removed the first forward")
	}
	ln2.Close()
}

// TestForwardPendingWindow checks that a connection waiting for Accept
// has a small window, opened in full by Accept.
func TestForwardPendingWindow(t *testing.T) {
	c, f := fwdClient(t, nil)
	ln, err := c.Listen(context.Background(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := f.openForwarded(t, "localhost", 40000); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	for _, ch := range c.chans {
		ch.mu.Lock()
		if ch.lwin != pendingWindow {
			t.Errorf("pending window %d, want %d", ch.lwin, pendingWindow)
		}
		ch.mu.Unlock()
	}
	c.mu.Unlock()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	ch := conn.(*chanConn).ch
	ch.mu.Lock()
	if ch.lwin != chanWindow {
		t.Errorf("accepted window %d, want %d", ch.lwin, chanWindow)
	}
	ch.mu.Unlock()
}

func TestForwardClientFailure(t *testing.T) {
	c, f := fwdClient(t, map[string]func(net.Conn){"x:1": fwdEcho})
	conn, err := c.Dial(context.Background(), "tcp", "x:1")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := c.Listen(context.Background(), "tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	f.s.conn.Close()
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("read survived the connection")
	}
	if _, err := ln.Accept(); err == nil {
		t.Fatal("accept survived the connection")
	}
}

func TestForwardDynamicSOCKS(t *testing.T) {
	c, _ := fwdClient(t, map[string]func(net.Conn){"db.internal:5432": fwdEcho})
	srv := &socks.Server{Dial: c.Dial}
	u, _ := url.Parse("socks5h://proxy.test")
	d, err := socks.NewDialer(u, &socks.Options{Dial: func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		go srv.ServeConn(b)
		return a, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.DialContext(context.Background(), "tcp", "db.internal:5432")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("через ssh"))
	got := make([]byte, len("через ssh"))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "через ssh" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "nowhere:1"); err == nil {
		t.Fatal("dial to nowhere worked")
	}
}
