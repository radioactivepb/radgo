package websocket

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func upgradeServer(t *testing.T, u *Upgrader, fn func(c *Conn)) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := u.Upgrade(w, r, http.Header{"X-Test": {"yes"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		fn(c)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestUpgraderEcho(t *testing.T) {
	for _, comp := range []bool{false, true} {
		u := &Upgrader{Compression: true, Subprotocols: []string{"b", "a"}}
		url := upgradeServer(t, u, echo)
		d := &Dialer{Compression: comp, Subprotocols: []string{"a", "b"}}
		c, resp, err := d.Dial(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Header.Get("X-Test") != "yes" {
			t.Error("response header missing")
		}
		if c.Subprotocol() != "b" {
			t.Errorf("subprotocol %q, want server preference b", c.Subprotocol())
		}
		if c.Compressed() != comp {
			t.Errorf("compressed = %v", c.Compressed())
		}
		big := bytes.Repeat([]byte("radlib websocket "), 10000)
		for i, msg := range [][]byte{[]byte("hello"), big, big, {}, []byte("after")} {
			if err := c.WriteMessage(Binary, msg); err != nil {
				t.Fatal(err)
			}
			_, got, err := c.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, msg) {
				t.Fatalf("message %d: got %d bytes, want %d", i, len(got), len(msg))
			}
		}
		if err := c.Close(StatusNormal, "bye"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpgraderRejects(t *testing.T) {
	u := &Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.Upgrade(w, r, nil)
	}))
	defer srv.Close()
	base := func() http.Header {
		return http.Header{
			"Connection":            {"keep-alive, Upgrade"},
			"Upgrade":               {"websocket"},
			"Sec-Websocket-Version": {"13"},
			"Sec-Websocket-Key":     {"dGhlIHNhbXBsZSBub25jZQ=="},
		}
	}
	cases := []struct {
		name   string
		edit   func(h http.Header)
		method string
		status int
	}{
		{"no upgrade", func(h http.Header) { h.Del("Upgrade") }, "GET", 426},
		{"version", func(h http.Header) { h.Set("Sec-WebSocket-Version", "8") }, "GET", 426},
		{"key", func(h http.Header) { h.Set("Sec-WebSocket-Key", "short") }, "GET", 400},
		{"connection", func(h http.Header) { h.Set("Connection", "close") }, "GET", 400},
		{"cross origin", func(h http.Header) { h.Set("Origin", "https://evil.example") }, "GET", 403},
		{"post", func(h http.Header) {}, "POST", 405},
	}
	for _, c := range cases {
		req, _ := http.NewRequest(c.method, srv.URL, nil)
		req.Header = base()
		c.edit(req.Header)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.status {
			t.Errorf("%s: status %d, want %d", c.name, resp.StatusCode, c.status)
		}
		if c.status == 426 && resp.Header.Get("Sec-WebSocket-Version") != "13" {
			t.Errorf("%s: no Sec-WebSocket-Version in 426", c.name)
		}
	}
	// Same origin passes.
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header = base()
	req.Header.Set("Origin", srv.URL)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 101 {
		t.Errorf("same origin: status %d", resp.StatusCode)
	}
}

// A client may send its first frame in the same packet as the handshake;
// those bytes sit in the server's bufio.Reader.
func TestUpgraderBufferedFrame(t *testing.T) {
	url := upgradeServer(t, &Upgrader{}, echo)
	nc, err := net.Dial("tcp", strings.TrimPrefix(url, "ws://"))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	frame := []byte{0x81, 0x85, 1, 2, 3, 4}
	payload := []byte("hello")
	maskBytes([4]byte{1, 2, 3, 4}, 0, payload)
	frame = append(frame, payload...)
	io.WriteString(nc, "GET / HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"+string(frame))
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("handshake: %d %q", resp.StatusCode, resp.Header.Get("Sec-WebSocket-Accept"))
	}
	got := make([]byte, 7)
	if _, err := io.ReadFull(br, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "\x81\x05hello" {
		t.Fatalf("echo %q", got)
	}
}

func TestNegotiateDeflate(t *testing.T) {
	cases := []struct{ offer, resp string }{
		{"permessage-deflate", "permessage-deflate"},
		{"permessage-deflate; client_max_window_bits", "permessage-deflate"},
		{"permessage-deflate; client_no_context_takeover", "permessage-deflate; client_no_context_takeover"},
		{"permessage-deflate; server_no_context_takeover", "permessage-deflate; server_no_context_takeover"},
		{"permessage-deflate; server_max_window_bits=10", "permessage-deflate; server_max_window_bits=10"},
		{"permessage-deflate; server_max_window_bits=7, permessage-deflate", "permessage-deflate"},
		{"permessage-deflate; foo, permessage-deflate; server_no_context_takeover", "permessage-deflate; server_no_context_takeover"},
		{"x-webkit-deflate-frame", ""},
		{"permessage-deflate; server_max_window_bits", ""},
		{"permessage-deflate; client_no_context_takeover; client_no_context_takeover", ""},
	}
	for _, c := range cases {
		_, got := negotiateDeflate([]string{c.offer})
		if got != c.resp {
			t.Errorf("%q: got %q, want %q", c.offer, got, c.resp)
		}
	}
}

// With server_max_window_bits below 15 the server must not reference
// further back than the window; Huffman-only output has no references.
func TestSmallWindowEcho(t *testing.T) {
	p, _ := negotiateDeflate([]string{"permessage-deflate; server_max_window_bits=9"})
	sc := newConn(nopRWC{}, false, "", p, 0, 0)
	if sc.comp.level != flate.HuffmanOnly {
		t.Fatalf("level %d, want HuffmanOnly", sc.comp.level)
	}
}

type nopRWC struct{}

func (nopRWC) Read([]byte) (int, error)    { return 0, io.EOF }
func (nopRWC) Write(p []byte) (int, error) { return len(p), nil }
func (nopRWC) Close() error                { return nil }
