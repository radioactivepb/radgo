package socks

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// listen is a loopback listener that runs serve for each connection.
func listen(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

// lateConn is a connection whose reads report a timeout once its deadline
// is within slack, as happens when the connection's timer fires just
// before the context's.
type lateConn struct {
	net.Conn
	mu chan time.Time
}

func (c lateConn) SetDeadline(t time.Time) error {
	select {
	case <-c.mu:
	default:
	}
	c.mu <- t
	return c.Conn.SetDeadline(t)
}

func (c lateConn) Read(b []byte) (int, error) {
	t := <-c.mu
	c.mu <- t
	if !t.IsZero() && time.Until(t) > 0 {
		return 0, os.ErrDeadlineExceeded // fired early
	}
	return c.Conn.Read(b)
}

// The error of a setup that ran out of time always matches
// context.DeadlineExceeded, whichever of the two timers fires first.
func TestDeadlineMatchesContext(t *testing.T) {
	opt := &Options{Dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go io.Copy(io.Discard, server) // a proxy that never answers
		c := lateConn{client, make(chan time.Time, 1)}
		c.mu <- time.Time{}
		return c, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := newDialer(t, "socks5h://p.test", opt).DialContext(ctx, "tcp", "a.test:80")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
}

// A refused command is answered and the connection then ends cleanly:
// closing with the rest of the request unread would reset it, which can
// lose the reply.
func TestServerRefusalEndsCleanly(t *testing.T) {
	srv := &Server{Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no")
	}}
	addr := listen(t, func(c net.Conn) { srv.ServeConn(c) })
	for name, req := range map[string][]byte{
		"bind": {5, 2, 0, 1, 127, 0, 0, 1, 0, 80},
		"udp":  {5, 3, 0, 3, 4, 'h', 'o', 's', 't', 0, 80},
	} {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(10 * time.Second))
		c.Write(append([]byte{5, 1, 0}, req...))
		got, err := io.ReadAll(c)
		c.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(got) != 12 || got[3] != repCommandUnsupported {
			t.Errorf("%s: reply % x", name, got)
		}
	}
}

// A Dial that uses up HandshakeTimeout still gets its failure to the
// client.
func TestServerDialTimeoutReplies(t *testing.T) {
	srv := &Server{HandshakeTimeout: 100 * time.Millisecond, Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // a Dial takes a moment to give up
		return nil, ctx.Err()
	}}
	served := make(chan error, 1)
	addr := listen(t, func(c net.Conn) { served <- srv.ServeConn(c) })
	_, err := newDialer(t, "socks5h://"+addr, nil).DialContext(context.Background(), "tcp", "a.test:80")
	var re *ReplyError
	if !errors.As(err, &re) || re.Code != repGeneralFailure {
		t.Errorf("client: %v, want ReplyError 1", err)
	}
	if err := <-served; !errors.Is(err, context.DeadlineExceeded) || !strings.HasPrefix(err.Error(), "socks: ") {
		t.Errorf("ServeConn: %v", err)
	}
}

// Every error of ServeConn starts "socks: ", once.
func TestServerErrorPrefix(t *testing.T) {
	srv := &Server{HandshakeTimeout: time.Second, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("boom")
	}}
	for name, in := range map[string][]byte{
		"version": {4, 1},
		"auth":    {5, 1, 2},
		"command": {5, 1, 0, 5, 2, 0, 1, 1, 2, 3, 4, 0, 80},
		"short":   {5, 1, 0, 5},
		"dial":    {5, 1, 0, 5, 1, 0, 1, 1, 2, 3, 4, 0, 80},
	} {
		a, b := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- srv.ServeConn(b) }()
		go func() {
			a.Write(in)
			if name == "short" {
				a.Close()
			}
		}()
		io.Copy(io.Discard, a)
		a.Close()
		err := <-done
		if err == nil || !strings.HasPrefix(err.Error(), "socks: ") || strings.Count(err.Error(), "socks: ") != 1 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// socks4a has no way to say "no name", so it is refused like socks5h.
func TestEmptyHostRefused(t *testing.T) {
	for _, s := range []string{"socks4a://p.test", "socks5h://p.test"} {
		opt, got := pipeProxy(t, func(c net.Conn) []byte {
			c.SetDeadline(time.Now().Add(time.Second))
			b := make([]byte, 64)
			n, _ := c.Read(b)
			if n > 0 && b[0] == 5 {
				c.Write([]byte{5, 0})
				return nil
			}
			if n > 0 {
				c.Write([]byte{0, 0x5b, 0, 0, 0, 0, 0, 0})
			}
			return b[:n]
		})
		_, err := newDialer(t, s, opt).DialContext(context.Background(), "tcp", ":80")
		var re *ReplyError
		if !errors.Is(err, ErrHandshake) || errors.As(err, &re) {
			t.Errorf("%s: %v", s, err)
		}
		if r := <-got; len(r) > 0 {
			t.Errorf("%s: sent % x", s, r)
		}
	}
}

// noDeadlineConn is a connection without deadline support, as an SSH
// channel is. closed is closed by Close.
type noDeadlineConn struct {
	net.Conn
	once   *sync.Once
	closed chan struct{}
}

func newNoDeadlineConn(c net.Conn) noDeadlineConn {
	return noDeadlineConn{c, new(sync.Once), make(chan struct{})}
}

var errNoDeadline = errors.New("deadline not supported")

func (c noDeadlineConn) SetDeadline(time.Time) error      { return errNoDeadline }
func (c noDeadlineConn) SetReadDeadline(time.Time) error  { return errNoDeadline }
func (c noDeadlineConn) SetWriteDeadline(time.Time) error { return errNoDeadline }

func (c noDeadlineConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// ctx ends the handshake also on a connection that refuses deadlines,
// whether the proxy stops reading or stops answering.
func TestContextEndsWithoutDeadlines(t *testing.T) {
	for name, serve := range map[string]func(net.Conn){
		"never reads":   func(net.Conn) {},
		"never answers": func(c net.Conn) { io.Copy(io.Discard, c) },
	} {
		for _, scheme := range []string{"socks4a", "socks5h"} {
			client, server := net.Pipe()
			go serve(server)
			c := newNoDeadlineConn(client)
			d := newDialer(t, scheme+"://p.test", &Options{Dial: func(context.Context, string, string) (net.Conn, error) {
				return c, nil
			}})
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			done := make(chan error, 1)
			go func() {
				_, err := d.DialContext(ctx, "tcp", "a.test:80")
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("%s, %s: err = %v, want context.DeadlineExceeded", scheme, name, err)
				}
				select {
				case <-c.closed:
				default:
					t.Errorf("%s, %s: connection left open", scheme, name)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("%s, %s: DialContext hangs past its context", scheme, name)
			}
			cancel()
			server.Close()
		}
	}
}

// Once DialContext has returned a connection, the end of ctx leaves it
// open, also when it refuses deadlines.
func TestContextEndLeavesReturnedConn(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	go func() {
		readN(server, 3)
		server.Write([]byte{5, 0})
		readN(server, 13)
		server.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		io.Copy(server, server)
	}()
	c := newNoDeadlineConn(client)
	d := newDialer(t, "socks5h://p.test", &Options{Dial: func(context.Context, string, string) (net.Conn, error) {
		return c, nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	got, err := d.DialContext(ctx, "tcp", "a.test:80")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	cancel()
	select {
	case <-c.closed:
		t.Fatal("returned connection closed when ctx ended")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := got.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if b := readN(got, 4); string(b) != "ping" {
		t.Fatalf("echo %q", b)
	}
}

// An address literal of the family network excludes is refused before
// any proxy connection, as net.Dialer refuses it; an IPv4-mapped IPv6
// address counts as IPv4.
func TestLiteralFamily(t *testing.T) {
	errDialed := errors.New("dialed")
	opt := &Options{Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errDialed }}
	for _, scheme := range []string{"socks4", "socks4a", "socks5", "socks5h"} {
		d := newDialer(t, scheme+"://p.test", opt)
		for _, tc := range []struct {
			network, host string
			ok            bool
		}{
			{"tcp", "192.0.2.1", true},
			{"tcp", "2001:db8::1", true},
			{"tcp4", "192.0.2.1", true},
			{"tcp4", "::ffff:192.0.2.1", true},
			{"tcp4", "2001:db8::1", false},
			{"tcp6", "2001:db8::1", true},
			{"tcp6", "192.0.2.1", false},
			{"tcp6", "::ffff:192.0.2.1", false},
		} {
			_, err := d.DialContext(context.Background(), tc.network, net.JoinHostPort(tc.host, "80"))
			if tc.ok {
				if !errors.Is(err, errDialed) {
					t.Errorf("%s %s %s: %v, want the proxy dialed", scheme, tc.network, tc.host, err)
				}
				continue
			}
			var ae *net.AddrError
			if !errors.As(err, &ae) || ae.Addr != tc.host || !strings.HasPrefix(err.Error(), "socks: ") {
				t.Errorf("%s %s %s: %v, want a *net.AddrError", scheme, tc.network, tc.host, err)
			}
		}
	}
}
