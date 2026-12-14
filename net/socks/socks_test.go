package socks

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"testing"
)

// pipeProxy returns Options whose Dial hands the client one end of a
// net.Pipe and runs serve on the other end. got receives what serve
// returns (what the proxy saw), and dialed the address the client dialed.
func pipeProxy(t *testing.T, serve func(c net.Conn) []byte) (opt *Options, got chan []byte) {
	t.Helper()
	got = make(chan []byte, 1)
	opt = &Options{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			got <- serve(server)
		}()
		return client, nil
	}}
	return opt, got
}

func readN(c net.Conn, n int) []byte {
	b := make([]byte, n)
	io.ReadFull(c, b)
	return b
}

func newDialer(t *testing.T, proxy string, opt *Options) *Dialer {
	t.Helper()
	u, err := url.Parse(proxy)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDialer(u, opt)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSOCKS5hUserPass(t *testing.T) {
	opt, got := pipeProxy(t, func(c net.Conn) []byte {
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
		c.Write([]byte{5, 0, 0, 3, 4, 'a', 'b', 'c', 'd', 0, 0})
		c.Write([]byte("hi"))
		return rec
	})
	d := newDialer(t, "SOCKS5H://alice:secret@proxy.test", opt)
	c, err := d.DialContext(context.Background(), "tcp", "example.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if b := readN(c, 2); string(b) != "hi" {
		t.Fatalf("payload %q", b)
	}
	want := append([]byte{5, 2, 0, 2}, "alice:secret example.test\x01\xbb"...)
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %q, want %q", r, want)
	}
}

func TestProxyAddress(t *testing.T) {
	var dialed string
	opt := &Options{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = addr
		return nil, errors.New("no")
	}}
	for proxy, want := range map[string]string{
		"socks5://p.test":         "p.test:1080",
		"socks4a://p.test:9050":   "p.test:9050",
		"socks5h://[::1]":         "[::1]:1080",
		"socks5://u:p@[::1]:1081": "[::1]:1081",
	} {
		d := newDialer(t, proxy, opt)
		if _, err := d.DialContext(context.Background(), "tcp", "1.2.3.4:80"); err == nil {
			t.Fatal("dial error lost")
		}
		if dialed != want {
			t.Errorf("%s dialed %s, want %s", proxy, dialed, want)
		}
	}
}

func TestNewDialerErrors(t *testing.T) {
	for _, s := range []string{"http://p.test", "socks://p.test", "socks5://", "socks5://p.test:0", "socks5://p.test:70000"} {
		u, err := url.Parse(s)
		if err != nil {
			continue // a port the URL parser itself refuses
		}
		if _, err := NewDialer(u, nil); err == nil {
			t.Errorf("NewDialer(%s) accepted", s)
		}
	}
	u, _ := url.Parse("https://p.test")
	if _, err := NewDialer(u, nil); !errors.Is(err, ErrUnsupportedScheme) {
		t.Errorf("https: err = %v, want ErrUnsupportedScheme", err)
	}
	if _, err := NewDialer(nil, nil); err == nil {
		t.Error("nil URL accepted")
	}
}

func TestSOCKS4LocalResolve(t *testing.T) {
	opt, got := pipeProxy(t, func(c net.Conn) []byte {
		req := readN(c, 8+4) // header + "bob\x00"
		c.Write([]byte{0, 0x5a, 0, 0, 0, 0, 0, 0})
		return req
	})
	var asked string
	opt.LookupIP = func(_ context.Context, network, host string) ([]net.IP, error) {
		asked = network
		return []net.IP{net.ParseIP("::1"), net.ParseIP("10.1.2.3")}, nil
	}
	d := newDialer(t, "socks4://bob@p.test", opt)
	c, err := d.DialContext(context.Background(), "tcp", "host.test:80")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	want := []byte{4, 1, 0, 80, 10, 1, 2, 3, 'b', 'o', 'b', 0}
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %v, want %v", r, want)
	}
	if asked != "ip4" {
		t.Errorf("LookupIP network %q, want ip4", asked)
	}
}

func TestSOCKS5LocalResolveTCP6(t *testing.T) {
	opt, got := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		c.Write([]byte{5, 0})
		req := readN(c, 4+16+2)
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		return req
	})
	opt.LookupIP = func(_ context.Context, network, host string) ([]net.IP, error) {
		if network != "ip6" {
			t.Errorf("LookupIP network %q, want ip6", network)
		}
		return []net.IP{net.ParseIP("10.0.0.1"), net.ParseIP("2001:db8::1")}, nil
	}
	c, err := newDialer(t, "socks5://p.test", opt).DialContext(context.Background(), "tcp6", "h.test:80")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	want := append(append([]byte{5, 1, 0, 4}, net.ParseIP("2001:db8::1")...), 0, 80)
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %v, want %v", r, want)
	}
}

func TestLookupFailureNoProxyConn(t *testing.T) {
	opt := &Options{
		Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("proxy dialed after a failed lookup")
			return nil, errors.New("no")
		},
		LookupIP: func(context.Context, string, string) ([]net.IP, error) { return nil, errors.New("nxdomain") },
	}
	if _, err := newDialer(t, "socks5://p.test", opt).DialContext(context.Background(), "tcp", "h.test:1"); err == nil {
		t.Fatal("lookup error lost")
	}
}

func TestSOCKS5Rejected(t *testing.T) {
	opt, _ := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		c.Write([]byte{5, 0})
		readN(c, 10)
		c.Write([]byte{5, 5, 0, 1})
		return nil
	})
	_, err := newDialer(t, "socks5://p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9")
	var re *ReplyError
	if !errors.Is(err, ErrHandshake) || !errors.As(err, &re) || re.Code != 5 || re.Version != 5 {
		t.Fatalf("err = %v, want ReplyError 5 matching ErrHandshake", err)
	}
}

func TestSOCKS4Rejected(t *testing.T) {
	opt, _ := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 9)
		c.Write([]byte{0, 0x5b, 0, 0, 0, 0, 0, 0})
		return nil
	})
	_, err := newDialer(t, "socks4://p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9")
	var re *ReplyError
	if !errors.As(err, &re) || re.Version != 4 || re.Code != 0x5b || !errors.Is(err, ErrHandshake) {
		t.Fatalf("err = %v", err)
	}
}

func TestSOCKS5AuthRefused(t *testing.T) {
	for name, serve := range map[string]func(c net.Conn) []byte{
		"no acceptable method": func(c net.Conn) []byte {
			readN(c, 4)
			c.Write([]byte{5, 0xff})
			return nil
		},
		"bad password": func(c net.Conn) []byte {
			readN(c, 4)
			c.Write([]byte{5, 2})
			readN(c, 1+1+1+1+1)
			c.Write([]byte{1, 1})
			return nil
		},
	} {
		opt, _ := pipeProxy(t, serve)
		_, err := newDialer(t, "socks5://u:p@p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9")
		if !errors.Is(err, ErrAuth) || !errors.Is(err, ErrHandshake) {
			t.Errorf("%s: err = %v, want ErrAuth and ErrHandshake", name, err)
		}
	}
	// a login reply with a version other than 1 (or the echoed 5)
	opt, _ := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 4)
		c.Write([]byte{5, 2})
		readN(c, 5)
		c.Write([]byte{9, 0})
		return nil
	})
	if _, err := newDialer(t, "socks5://u:p@p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9"); !errors.Is(err, ErrHandshake) || errors.Is(err, ErrAuth) {
		t.Errorf("bad login reply version: err = %v, want ErrHandshake only", err)
	}
	// a proxy that picks user/password when none was offered
	opt, _ = pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		c.Write([]byte{5, 2})
		return nil
	})
	if _, err := newDialer(t, "socks5://p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9"); !errors.Is(err, ErrAuth) {
		t.Errorf("unoffered method: err = %v", err)
	}
}

func TestProxyHangsUp(t *testing.T) {
	opt, _ := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		c.Write([]byte{5})
		return nil
	})
	_, err := newDialer(t, "socks5://p.test", opt).DialContext(context.Background(), "tcp", "127.0.0.1:9")
	if !errors.Is(err, ErrHandshake) {
		t.Fatalf("err = %v, want ErrHandshake", err)
	}
}

func TestBadNetworkAndAddr(t *testing.T) {
	d := newDialer(t, "socks5://127.0.0.1:1", nil)
	if _, err := d.DialContext(context.Background(), "udp", "a:1"); err == nil {
		t.Error("udp accepted")
	}
	for _, a := range []string{"a", "a:x", "a:70000", "a:-1", "[fe80::1%eth0]:80"} {
		if _, err := d.DialContext(context.Background(), "tcp", a); err == nil {
			t.Errorf("addr %q accepted", a)
		}
	}
}

// A proxy that never answers must not outlive a cancelled ctx.
func TestCancelDuringHandshake(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	opt, _ := pipeProxy(t, func(c net.Conn) []byte {
		readN(c, 3)
		cancel() // the client now waits for a reply that never comes
		io.Copy(io.Discard, c)
		return nil
	})
	_, err := newDialer(t, "socks5://p.test", opt).DialContext(ctx, "tcp", "127.0.0.1:9")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestSOCKS4a(t *testing.T) {
	opt, got := pipeProxy(t, func(c net.Conn) []byte {
		req := readN(c, 8+1+10) // header, empty user id, "host.test\x00"
		c.Write([]byte{0, 0x5a, 0, 0, 0, 0, 0, 0})
		return req
	})
	opt.LookupIP = func(context.Context, string, string) ([]net.IP, error) {
		t.Error("socks4a resolved locally")
		return nil, errors.New("no")
	}
	c, err := newDialer(t, "socks4a://p.test", opt).DialContext(context.Background(), "tcp", "host.test:80")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	want := append([]byte{4, 1, 0, 80, 0, 0, 0, 1, 0}, "host.test\x00"...)
	if r := <-got; !bytes.Equal(r, want) {
		t.Fatalf("proxy saw %v, want %v", r, want)
	}
}

// FuzzReply feeds arbitrary proxy replies to the client handshake: it
// must return (an error or a connection), never panic or hang.
func FuzzReply(f *testing.F) {
	f.Add(byte(5), []byte{5, 0, 5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	f.Add(byte(5), []byte{5, 2, 1, 0, 5, 0, 0, 3, 255})
	f.Add(byte(5), []byte{5, 0, 5, 0, 0, 4})
	f.Add(byte(4), []byte{0, 0x5a, 0, 0, 0, 0, 0, 0})
	f.Add(byte(4), []byte{0, 0x5b})
	f.Fuzz(func(t *testing.T, version byte, reply []byte) {
		scheme := "socks5h://u:p@p.test"
		if version == 4 {
			scheme = "socks4a://u@p.test"
		}
		opt := &Options{Dial: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				go io.Copy(io.Discard, server)
				server.Write(reply)
				server.Close() // EOF after the reply
			}()
			return client, nil
		}}
		c, err := newDialer(t, scheme, opt).DialContext(context.Background(), "tcp", "h.test:80")
		if err == nil {
			c.Close()
		}
	})
}
