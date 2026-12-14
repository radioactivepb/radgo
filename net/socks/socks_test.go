package socks

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

// fakeProxy accepts one connection, runs serve on it and reports what
// the client sent.
func fakeProxy(t *testing.T, serve func(c net.Conn) []byte) (addr string, got chan []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan []byte, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- nil
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		got <- serve(c)
	}()
	return ln.Addr().String(), got
}

func readN(c net.Conn, n int) []byte {
	b := make([]byte, n)
	io.ReadFull(c, b)
	return b
}

func TestSOCKS5hUserPass(t *testing.T) {
	addr, got := fakeProxy(t, func(c net.Conn) []byte {
		var rec []byte
		rec = append(rec, readN(c, 4)...) // 5 2 0 2
		c.Write([]byte{5, 2})
		h := readN(c, 2)
		u := readN(c, int(h[1]))
		pl := readN(c, 1)
		p := readN(c, int(pl[0]))
		rec = append(rec, u...)
		rec = append(rec, ':')
		rec = append(rec, p...)
		c.Write([]byte{1, 0})
		r := readN(c, 5)
		host := readN(c, int(r[4]))
		port := readN(c, 2)
		rec = append(rec, ' ')
		rec = append(rec, host...)
		rec = append(rec, port...)
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		c.Write([]byte("hi"))
		return rec
	})
	u, _ := url.Parse("socks5h://alice:secret@" + addr)
	d := &Dialer{Proxy: u}
	c, err := d.DialContext(context.Background(), "tcp", "example.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := readN(c, 2)
	if string(b) != "hi" {
		t.Fatalf("payload %q", b)
	}
	want := append([]byte{5, 2, 0, 2}, "alice:secret example.test\x01\xbb"...)
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %q, want %q", r, want)
	}
}

func TestSOCKS4LocalResolve(t *testing.T) {
	addr, got := fakeProxy(t, func(c net.Conn) []byte {
		req := readN(c, 8+4) // header + "bob\x00"
		c.Write([]byte{0, 0x5a, 0, 0, 0, 0, 0, 0})
		return req
	})
	u, _ := url.Parse("socks4://bob@" + addr)
	d := &Dialer{Proxy: u, Resolve: func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("::1"), net.ParseIP("10.1.2.3")}, nil
	}}
	c, err := d.DialContext(context.Background(), "tcp", "host.test:80")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	want := []byte{4, 1, 0, 80, 10, 1, 2, 3, 'b', 'o', 'b', 0}
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %v, want %v", r, want)
	}
}

func TestSOCKS5Rejected(t *testing.T) {
	addr, _ := fakeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		c.Write([]byte{5, 0})
		readN(c, 10)
		c.Write([]byte{5, 5, 0, 1})
		return nil
	})
	u, _ := url.Parse("socks5://" + addr)
	d := &Dialer{Proxy: u}
	_, err := d.DialContext(context.Background(), "tcp", "127.0.0.1:9")
	if !errors.Is(err, ErrHandshake) {
		t.Fatalf("err = %v, want ErrHandshake", err)
	}
}

func TestBadNetwork(t *testing.T) {
	u, _ := url.Parse("socks5://127.0.0.1:1")
	if _, err := (&Dialer{Proxy: u}).DialContext(context.Background(), "udp", "a:1"); err == nil {
		t.Fatal("udp accepted")
	}
}

// A proxy that never answers must not outlive a cancelled ctx.
func TestCancelDuringHandshake(t *testing.T) {
	release := make(chan struct{})
	addr, _ := fakeProxy(t, func(c net.Conn) []byte {
		<-release
		return nil
	})
	defer close(release)
	u, _ := url.Parse("socks5://" + addr)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() {
		_, err := (&Dialer{Proxy: u}).DialContext(ctx, "tcp", "127.0.0.1:9")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handshake did not stop when ctx was cancelled")
	}
}

func TestSOCKS4a(t *testing.T) {
	addr, got := fakeProxy(t, func(c net.Conn) []byte {
		req := readN(c, 8+1+10) // header, empty user id, "host.test\x00"
		c.Write([]byte{0, 0x5a, 0, 0, 0, 0, 0, 0})
		return req
	})
	u, _ := url.Parse("socks4a://" + addr)
	c, err := (&Dialer{Proxy: u}).DialContext(context.Background(), "tcp", "host.test:80")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	want := append([]byte{4, 1, 0, 80, 0, 0, 0, 1, 0}, "host.test\x00"...)
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %v, want %v", r, want)
	}
}
