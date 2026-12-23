package socks

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"
)

// serverTestDialer returns a socks5h Dialer whose proxy connection is
// served by srv on an in-memory pipe.
func serverTestDialer(t *testing.T, srv *Server, served chan<- error) *Dialer {
	t.Helper()
	return newDialer(t, "socks5h://proxy.test", &Options{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() { served <- srv.ServeConn(server) }()
		return client, nil
	}})
}

func TestServerConnect(t *testing.T) {
	var dialed []string
	srv := &Server{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, network+" "+addr)
		switch addr {
		case "refused.test:80":
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		case "broken.test:80":
			return nil, errors.New("boom")
		}
		a, b := net.Pipe()
		go func() { // echo, then end
			defer b.Close()
			buf := make([]byte, 5)
			io.ReadFull(b, buf)
			b.Write(buf)
		}()
		return a, nil
	}}
	served := make(chan error, 4)
	d := serverTestDialer(t, srv, served)
	ctx := context.Background()
	for _, target := range []string{"db.internal:5432", "192.0.2.1:80", "[2001:db8::1]:443"} {
		c, err := d.DialContext(ctx, "tcp", target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		c.Write([]byte("hello"))
		got, err := io.ReadAll(c)
		if err != nil || string(got) != "hello" {
			t.Fatalf("%s: %q %v", target, got, err)
		}
		c.Close()
		if err := <-served; err != nil {
			t.Fatalf("ServeConn: %v", err)
		}
	}
	want := []string{"tcp db.internal:5432", "tcp 192.0.2.1:80", "tcp [2001:db8::1]:443"}
	for i := range want {
		if dialed[i] != want[i] {
			t.Errorf("dialed %q, want %q", dialed[i], want[i])
		}
	}

	_, err := d.DialContext(ctx, "tcp", "refused.test:80")
	var re *ReplyError
	if !errors.As(err, &re) || re.Code != repConnectionRefused {
		t.Errorf("refused: %v", err)
	}
	<-served
	_, err = d.DialContext(ctx, "tcp", "broken.test:80")
	if !errors.As(err, &re) || re.Code != repGeneralFailure {
		t.Errorf("broken: %v", err)
	}
	<-served
}

func TestServerBadClients(t *testing.T) {
	srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) {
		t.Error("dialed for a bad request")
		return nil, errors.New("no")
	}, HandshakeTimeout: 200 * time.Millisecond}
	for _, tc := range []struct {
		name  string
		in    []byte
		reply []byte
	}{
		{"socks4", []byte{4, 1, 0, 80, 1, 2, 3, 4, 0}, nil},
		{"auth only", []byte{5, 1, 2}, []byte{5, 0xff}},
		{"bind", []byte{5, 1, 0, 5, 2, 0, 1, 1, 2, 3, 4, 0, 80}, []byte{5, 0, 5, 7}},
		{"bad atyp", []byte{5, 1, 0, 5, 1, 0, 9}, []byte{5, 0, 5, 8}},
		{"empty name", []byte{5, 1, 0, 5, 1, 0, 3, 0, 0, 80}, []byte{5, 0, 5, 1}},
		{"silent", nil, nil},
	} {
		a, b := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- srv.ServeConn(b) }()
		go a.Write(tc.in)
		got, _ := io.ReadAll(a)
		if len(got) > len(tc.reply) {
			got = got[:len(tc.reply)]
		}
		if string(got) != string(tc.reply) {
			t.Errorf("%s: reply % x, want % x", tc.name, got, tc.reply)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: no error", tc.name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: ServeConn did not return", tc.name)
		}
		a.Close()
	}
}

func TestServerServe(t *testing.T) {
	if err := (&Server{}).Serve(nil); err == nil {
		t.Error("nil Dial accepted")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { b.Write([]byte("hi")); b.Close() }()
		return a, nil
	}}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	d := newDialer(t, "socks5h://"+ln.Addr().String(), nil)
	c, err := d.DialContext(context.Background(), "tcp", "x.test:1")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(c)
	c.Close()
	if string(got) != "hi" {
		t.Errorf("%q", got)
	}
	ln.Close()
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Errorf("Serve: %v", err)
	}
}

// errTarget is a target whose reads fail; Close is reported on closed.
type errTarget struct {
	net.Conn
	closed chan struct{}
	once   sync.Once
}

func (e *errTarget) Read([]byte) (int, error)    { return 0, errors.New("target broke") }
func (e *errTarget) Write(p []byte) (int, error) { return len(p), nil }
func (e *errTarget) Close() error                { e.once.Do(func() { close(e.closed) }); return nil }
func (e *errTarget) LocalAddr() net.Addr         { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// TestServerRelayError checks that a failed copy closes both ends
// rather than half-closing, so the other direction does not hang.
func TestServerRelayError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	defer ln.Close()
	target := &errTarget{closed: make(chan struct{})}
	srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) { return target, nil }}
	go srv.Serve(ln)
	d := newDialer(t, "socks5h://"+ln.Addr().String(), nil)
	c, err := d.DialContext(context.Background(), "tcp", "x.test:1")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// The client keeps its side open; the target must still be closed.
	select {
	case <-target.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("target not closed after its read failed")
	}
}

// tempListener fails Accept with a temporary error n times, then
// returns net.ErrClosed.
type tempListener struct {
	net.Listener
	n     int
	times []time.Time
}

type tempErr struct{}

func (tempErr) Error() string   { return "temporary" }
func (tempErr) Timeout() bool   { return false }
func (tempErr) Temporary() bool { return true }

func (l *tempListener) Accept() (net.Conn, error) {
	l.times = append(l.times, time.Now())
	if len(l.times) <= l.n {
		return nil, tempErr{}
	}
	return nil, net.ErrClosed
}

func TestServerServeBackoff(t *testing.T) {
	l := &tempListener{n: 3}
	srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no") }}
	if err := srv.Serve(l); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Serve: %v", err)
	}
	if len(l.times) != 4 {
		t.Fatalf("%d accepts", len(l.times))
	}
	// 5 + 10 + 20 ms of waiting at least.
	if d := l.times[3].Sub(l.times[0]); d < 35*time.Millisecond {
		t.Errorf("no backoff: %v", d)
	}
}

func FuzzServerRequest(f *testing.F) {
	f.Add([]byte{5, 1, 0, 5, 1, 0, 3, 4, 'h', 'o', 's', 't', 0, 80})
	f.Add([]byte{5, 1, 0, 5, 1, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 187})
	f.Fuzz(func(t *testing.T, in []byte) {
		srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("no dial in fuzzing")
		}, HandshakeTimeout: time.Second}
		a, b := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- srv.ServeConn(b) }()
		go func() { a.Write(in); a.Close() }()
		io.Copy(io.Discard, a)
		<-done
	})
}
