package ftp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// remoteConn makes a connection look like one to another machine.
type remoteConn struct{ net.Conn }

func (remoteConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 21} }

// A named user's password goes over plain FTP only to this machine, unless
// the caller allows it.
func TestInsecureAuth(t *testing.T) {
	ctx := context.Background()
	direct := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	remote := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := direct(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return remoteConn{c}, nil
	}
	fs := newFakeServer(t, nil, nil)
	for _, tc := range []struct {
		name    string
		opt     Options
		refused bool
	}{
		{"loopback", Options{User: "bob", Password: "secret"}, false},
		{"other host", Options{User: "bob", Password: "secret", Dial: remote}, true},
		// it may end at a proxy on this machine
		{"loopback with dialer", Options{User: "bob", Password: "secret", Dial: direct}, true},
		{"no password", Options{User: "bob", Dial: remote}, true},
		{"allowed", Options{User: "bob", Password: "secret", Dial: remote, AllowInsecureAuth: true}, false},
		{"anonymous", Options{Dial: remote}, false},
		{"anonymous by name", Options{User: "anonymous", Password: "anonymous@", Dial: remote}, false},
		{"anonymous with account", Options{User: "anonymous", Account: "dept", Dial: remote}, true},
		{"anonymous with account, allowed", Options{Account: "dept", Dial: remote, AllowInsecureAuth: true}, false},
	} {
		sent := len(fs.commands())
		c, err := Dial(ctx, fs.addr(), &tc.opt)
		if errors.Is(err, ErrInsecureAuth) != tc.refused || (err != nil) != tc.refused {
			t.Errorf("%s: %v, want refused: %v", tc.name, err, tc.refused)
		}
		if c != nil {
			c.Close()
		} else if n := len(fs.commands()); n != sent {
			t.Errorf("%s: %d commands sent", tc.name, n-sent)
		}
	}
	if !isLoopback(&net.TCPAddr{IP: net.IPv6loopback}) || isLoopback(&net.TCPAddr{IP: net.IPv4(192, 0, 2, 1)}) || isLoopback(&net.UnixAddr{}) || !isAnonymous("FTP") {
		t.Error("isLoopback or isAnonymous")
	}
}

// After a call whose ctx ended, a call with a good one says that the
// connection is gone, not that it was cancelled itself.
func TestCallAfterCancel(t *testing.T) {
	for _, how := range []error{context.Canceled, context.DeadlineExceeded} {
		// Answers the login, then nothing.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			io.WriteString(c, "220 hi\r\n")
			bufio.NewReader(c).ReadString('\n')
			io.WriteString(c, "230 in\r\n")
			io.Copy(io.Discard, c)
		}()
		c := dial(t, ln.Addr().String(), nil)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		if how == context.Canceled {
			ctx, cancel = context.WithCancel(context.Background())
			time.AfterFunc(50*time.Millisecond, cancel)
		}
		_, err = c.CurrentDir(ctx)
		cancel()
		if !errors.Is(err, how) {
			t.Fatalf("%v, want %v", err, how)
		}
		var ne net.Error
		for range 2 {
			err := c.MakeDir(context.Background(), "d")
			if !errors.Is(err, ErrClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
				errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &ne) {
				t.Errorf("after %v: %v (%T)", how, err, err)
			}
		}
	}
	// Any other cause can still be told.
	c := dial(t, scripted(t, "220 hi\r\n", "230 in\r\n", "nonsense\r\n"), nil)
	if _, err := c.CurrentDir(context.Background()); !errors.Is(err, ErrProtocol) || errors.Is(err, ErrClosed) {
		t.Errorf("the call that failed: %v", err)
	}
	if err := c.MakeDir(context.Background(), "d"); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrClosed) {
		t.Errorf("the call after it: %v", err)
	}
}
