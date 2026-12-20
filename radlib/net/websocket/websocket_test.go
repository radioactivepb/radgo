package websocket

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// server upgrades a request and runs fn on a server-side Conn. If raw is
// set, fn gets the raw connection instead.
func server(t *testing.T, ext string, fn func(c *Conn), raw func(nc net.Conn)) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-WebSocket-Version") != "13" || !tokenListContains(r.Header.Values("Connection"), "upgrade") {
			http.Error(w, "not websocket", 400)
			return
		}
		nc, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer nc.Close()
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + AcceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\n"
		if p := r.Header.Get("Sec-WebSocket-Protocol"); p != "" {
			resp += "Sec-WebSocket-Protocol: " + strings.Split(p, ",")[0] + "\r\n"
		}
		if ext != "" {
			resp += "Sec-WebSocket-Extensions: " + ext + "\r\n"
		}
		brw.WriteString(resp + "\r\n")
		brw.Flush()
		if raw != nil {
			raw(nc)
			return
		}
		var params *deflateParams
		if ext != "" {
			params = &deflateParams{serverNoContext: true}
		}
		c := newConn(struct {
			io.Reader
			io.Writer
			io.Closer
		}{brw.Reader, nc, nc}, false, "", params, 0, 0)
		fn(c)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func echo(c *Conn) {
	for {
		typ, r, err := c.NextReader()
		if err != nil {
			return
		}
		w, _ := c.NextWriter(typ)
		io.Copy(w, r)
		w.Close()
	}
}

func dialT(t *testing.T, d *Dialer, url string) *Conn {
	t.Helper()
	c, _, err := d.Dial(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func TestEcho(t *testing.T) {
	for _, comp := range []bool{false, true} {
		ext := ""
		if comp {
			ext = "permessage-deflate; server_no_context_takeover; client_no_context_takeover"
		}
		url := server(t, ext, echo, nil)
		c := dialT(t, &Dialer{Compression: comp, Subprotocols: []string{"chat", "x"}}, url)
		if c.Subprotocol() != "chat" || c.Compressed() != comp {
			t.Fatalf("subprotocol %q compressed %v", c.Subprotocol(), c.Compressed())
		}
		msgs := []struct {
			typ  MessageType
			data []byte
		}{
			{Text, []byte("hello")},
			{Binary, []byte{0, 1, 2, 255}},
			{Text, []byte("")},
			{Text, bytes.Repeat([]byte("héllo wörld "), 20000)},
			{Binary, bytes.Repeat([]byte{7}, 70000)},
		}
		for _, m := range msgs {
			if err := c.WriteMessage(m.typ, m.data); err != nil {
				t.Fatal(err)
			}
			typ, got, err := c.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if typ != m.typ || !bytes.Equal(got, m.data) {
				t.Fatalf("comp=%v: echo mismatch for %d bytes", comp, len(m.data))
			}
		}
		// Fragmented binary message.
		w, _ := c.NextWriter(Binary)
		for i := 0; i < 10; i++ {
			w.Write(bytes.Repeat([]byte{byte(i)}, 1000))
		}
		w.Close()
		_, got, err := c.ReadMessage()
		if err != nil || len(got) != 10000 || got[9999] != 9 {
			t.Fatalf("fragmented: %d %v", len(got), err)
		}
		if err := c.Close(StatusNormal, "done"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPingPongAndClose(t *testing.T) {
	got := make(chan []byte, 1)
	url := server(t, "", func(c *Conn) {
		c.SetPongHandler(func(p []byte) { got <- p })
		c.Ping([]byte("are you there"))
		go func() {
			time.Sleep(50 * time.Millisecond)
			c.CloseTimeout(4000, "custom bye", time.Second)
		}()
		c.ReadMessage()
	}, nil)
	c := dialT(t, &Dialer{}, url)
	_, _, err := c.ReadMessage() // handles the ping, then gets the close
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 4000 || ce.Reason != "custom bye" {
		t.Fatalf("got %v", err)
	}
	select {
	case p := <-got:
		if string(p) != "are you there" {
			t.Fatalf("pong %q", p)
		}
	case <-time.After(testutil.Scale(2 * time.Second)):
		t.Fatal("no pong")
	}
	if err := c.WriteMessage(Text, []byte("x")); err == nil {
		t.Fatal("write after close succeeded")
	}
}

func frame(op byte, fin bool, payload []byte, b0extra byte) []byte {
	h := op | b0extra
	if fin {
		h |= 0x80
	}
	out := []byte{h}
	n := len(payload)
	switch {
	case n <= 125:
		out = append(out, byte(n))
	case n <= 0xffff:
		out = append(out, 126, byte(n>>8), byte(n))
	default:
		out = append(out, 127)
		out = binary.BigEndian.AppendUint64(out, uint64(n))
	}
	return append(out, payload...)
}

// readClose reads frames from the raw connection and returns the close
// code the client sent.
func readCloseCode(nc net.Conn) int {
	nc.SetReadDeadline(time.Now().Add(2 * time.Second))
	all, _ := io.ReadAll(nc)
	// Client frames are masked: find the close frame.
	for len(all) >= 2 {
		op := all[0] & 0x0f
		n := int(all[1] & 0x7f)
		hdr := 2
		if n == 126 {
			n = int(binary.BigEndian.Uint16(all[2:]))
			hdr = 4
		}
		key := all[hdr : hdr+4]
		p := append([]byte(nil), all[hdr+4:hdr+4+n]...)
		for i := range p {
			p[i] ^= key[i&3]
		}
		if op == opClose && len(p) >= 2 {
			return int(binary.BigEndian.Uint16(p))
		}
		all = all[hdr+4+n:]
	}
	return 0
}

func TestProtocolViolations(t *testing.T) {
	cases := []struct {
		name string
		send []byte
		code int
	}{
		{"bad utf8", frame(opText, true, []byte{0xff, 0xfe}, 0), StatusInvalidPayload},
		{"split utf8 bad", append(frame(opText, false, []byte{0xe2, 0x82}, 0), frame(opContinuation, true, []byte{0x41}, 0)...), StatusInvalidPayload},
		{"masked", append([]byte{0x81, 0x81, 1, 2, 3, 4}, 'a'^1), StatusProtocolError},
		{"rsv", frame(opText, true, []byte("a"), 0x20), StatusProtocolError},
		{"rsv1 no ext", frame(opText, true, []byte("a"), 0x40), StatusProtocolError},
		{"bad op", frame(0x3, true, nil, 0), StatusProtocolError},
		{"long ping", frame(opPing, true, make([]byte, 126), 0), StatusProtocolError},
		{"frag ping", frame(opPing, false, nil, 0), StatusProtocolError},
		{"lone continuation", frame(opContinuation, true, []byte("a"), 0), StatusProtocolError},
		{"interleaved", append(frame(opText, false, []byte("a"), 0), frame(opText, true, []byte("b"), 0)...), StatusProtocolError},
		{"bad close code", frame(opClose, true, []byte{0x03, 0xed}, 0), StatusProtocolError},
		{"close 1 byte", frame(opClose, true, []byte{0x03}, 0), StatusProtocolError},
		{"too big", frame(opBinary, true, make([]byte, 2000), 0), StatusTooBig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			codes := make(chan int, 1)
			url := server(t, "", nil, func(nc net.Conn) {
				nc.Write(tc.send)
				codes <- readCloseCode(nc)
			})
			c := dialT(t, &Dialer{MaxMessageSize: 1000}, url)
			_, _, err := c.ReadMessage()
			if err == nil {
				t.Fatal("expected error")
			}
			if got := <-codes; got != tc.code {
				t.Fatalf("client sent close %d, want %d (err %v)", got, tc.code, err)
			}
		})
	}
}

func TestValidFragmentsAndControlInterleave(t *testing.T) {
	data := append(frame(opText, false, []byte{0xe2, 0x82}, 0), frame(opPing, true, []byte("p"), 0)...)
	data = append(data, frame(opContinuation, true, []byte{0xac}, 0)...)
	url := server(t, "", nil, func(nc net.Conn) {
		nc.Write(data)
		time.Sleep(200 * time.Millisecond)
	})
	c := dialT(t, &Dialer{}, url)
	typ, got, err := c.ReadMessage()
	if err != nil || typ != Text || string(got) != "€" {
		t.Fatalf("%v %q %v", typ, got, err)
	}
}

// TestContextTakeover sends compressed messages that refer back to earlier
// messages, as servers without server_no_context_takeover do.
func TestContextTakeover(t *testing.T) {
	msgs := []string{"the quick brown fox", "the quick brown fox jumps", "the quick brown fox jumps over"}
	url := server(t, "permessage-deflate; client_no_context_takeover", nil, func(nc net.Conn) {
		var buf bytes.Buffer
		fw, _ := flate.NewWriter(&buf, flate.BestCompression)
		for _, m := range msgs {
			buf.Reset()
			fw.Write([]byte(m))
			fw.Flush()
			p := buf.Bytes()
			p = p[:len(p)-4]
			nc.Write(frame(opText, true, p, 0x40))
		}
		time.Sleep(200 * time.Millisecond)
	})
	c := dialT(t, &Dialer{Compression: true}, url)
	for _, m := range msgs {
		_, got, err := c.ReadMessage()
		if err != nil || string(got) != m {
			t.Fatalf("got %q %v want %q", got, err, m)
		}
	}
}

func TestBadHandshake(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Upgrade", "websocket")
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Sec-WebSocket-Accept", "wrong")
		w.WriteHeader(101)
	}))
	defer srv.Close()
	_, _, err := Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"))
	if !errors.Is(err, ErrBadHandshake) {
		t.Fatalf("got %v", err)
	}
	srv2 := httptest.NewServer(http.NotFoundHandler())
	defer srv2.Close()
	_, resp, err := Dial(context.Background(), "ws"+strings.TrimPrefix(srv2.URL, "http"))
	if !errors.Is(err, ErrBadHandshake) || resp == nil || resp.StatusCode != 404 {
		t.Fatalf("got %v", err)
	}
}

func TestExtensionParsing(t *testing.T) {
	good := []string{"permessage-deflate", "permessage-deflate; server_no_context_takeover", "permessage-deflate; server_max_window_bits=10; client_no_context_takeover"}
	for _, g := range good {
		if _, err := parseExtensions([]string{g}, true); err != nil {
			t.Errorf("%q: %v", g, err)
		}
	}
	bad := []string{"x-foo", "permessage-deflate; client_max_window_bits=10", "permessage-deflate; server_max_window_bits=7",
		"permessage-deflate, permessage-deflate", "permessage-deflate; bogus", "permessage-deflate; server_no_context_takeover; server_no_context_takeover"}
	for _, b := range bad {
		if _, err := parseExtensions([]string{b}, true); err == nil {
			t.Errorf("%q: expected error", b)
		}
	}
	if _, err := parseExtensions([]string{"permessage-deflate"}, false); err == nil {
		t.Error("accepted extension that was not offered")
	}
}

func TestMask(t *testing.T) {
	key := [4]byte{1, 2, 3, 4}
	for n := 0; n < 40; n++ {
		for pos := 0; pos < 4; pos++ {
			b := bytes.Repeat([]byte{0xaa}, n)
			maskBytes(key, pos, b)
			for i := range b {
				if b[i] != 0xaa^key[(pos+i)&3] {
					t.Fatalf("n=%d pos=%d i=%d", n, pos, i)
				}
			}
		}
	}
}

// TestInterop runs against an external echo server named by WS_TEST_URL
// (for example the Bun server in testdata/bunecho.ts).
func TestInterop(t *testing.T) {
	url := os.Getenv("WS_TEST_URL")
	if url == "" {
		t.Skip("WS_TEST_URL not set")
	}
	for _, comp := range []bool{false, true} {
		c := dialT(t, &Dialer{Compression: comp}, url)
		t.Logf("compression offered=%v negotiated=%v", comp, c.Compressed())
		for i, size := range []int{0, 1, 125, 126, 65535, 65536, 1 << 20} {
			msg := bytes.Repeat([]byte{byte('a' + i)}, size)
			typ := Text
			if i%2 == 1 {
				typ = Binary
			}
			if err := c.WriteMessage(typ, msg); err != nil {
				t.Fatal(err)
			}
			gt, got, err := c.ReadMessage()
			if err != nil || gt != typ || !bytes.Equal(got, msg) {
				t.Fatalf("size %d: %v %d bytes", size, err, len(got))
			}
		}
		if err := c.Close(StatusNormal, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add(frame(opText, true, []byte("hi"), 0), false)
	f.Add(append(frame(opText, false, []byte{0xe2}, 0), frame(opContinuation, true, []byte{0x82, 0xac}, 0)...), false)
	f.Add(frame(opBinary, true, []byte{0x4a, 0x4c, 0x04, 0x00}, 0x40), true)
	f.Fuzz(func(t *testing.T, data []byte, comp bool) {
		var ext *deflateParams
		if comp {
			ext = &deflateParams{}
		}
		rw := struct {
			io.Reader
			io.Writer
			io.Closer
		}{bytes.NewReader(data), io.Discard, io.NopCloser(nil)}
		c := newConn(rw, true, "", ext, 0, 1<<16)
		for i := 0; i < 50; i++ {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
}

// A data message that arrives while Close waits for the peer's close
// frame must be skipped as a message, not read as frame headers.
func TestCloseWithDataMessageInFlight(t *testing.T) {
	// The payload looks like a close frame header followed by junk: read
	// as a header it would end the wait early or fail with a protocol error.
	payload := []byte{0x88, 0x02, 0x03, 0xe8, 0x81, 0x7f, 0x00, 0x00}
	url := server(t, "", nil, func(nc net.Conn) {
		nc.Write(frame(opText, true, []byte("late data"), 0))
		nc.Write(frame(opBinary, true, payload, 0))
		// Wait for the client's close frame, then answer it.
		nc.SetReadDeadline(time.Now().Add(testutil.Scale(2 * time.Second)))
		buf := make([]byte, 64)
		nc.Read(buf)
		nc.Write(frame(opClose, true, []byte{0x03, 0xe8}, 0))
		io.Copy(io.Discard, nc)
	})
	c := dialT(t, &Dialer{}, url)
	start := time.Now()
	if err := c.CloseTimeout(StatusNormal, "", testutil.Scale(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Fatalf("Close took %v: the close frame was not found after the data", d)
	}
	c.readMu.Lock() // the reading goroutine has left
	err := c.rerr
	c.readMu.Unlock()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 1000 {
		t.Fatalf("read error %v, want the peer's normal close", err)
	}
}

// countConn counts Reads still in flight. A Read that fails lingers for a
// moment before it counts as finished, so a CloseTimeout that does not
// wait for the reader is caught deterministically.
type countConn struct {
	net.Conn
	inflight atomic.Int32
}

func (c *countConn) Read(p []byte) (int, error) {
	c.inflight.Add(1)
	n, err := c.Conn.Read(p)
	if err != nil {
		time.Sleep(50 * time.Millisecond)
	}
	c.inflight.Add(-1)
	return n, err
}

// With a silent peer the timeout must shut the connection down and wait
// for the reading goroutine before CloseTimeout returns.
func TestCloseTimeoutSilentPeer(t *testing.T) {
	a, b := net.Pipe()
	go io.Copy(io.Discard, b) // swallow the close frame, never answer
	defer b.Close()
	cc := &countConn{Conn: a}
	c := newConn(cc, true, "", nil, 0, 0)
	c.CloseTimeout(StatusNormal, "", 100*time.Millisecond)
	if n := cc.inflight.Load(); n != 0 {
		t.Fatalf("%d reads still in flight after CloseTimeout returned", n)
	}
	locked := make(chan struct{})
	go func() { c.readMu.Lock(); c.readMu.Unlock(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(testutil.Scale(time.Second)):
		t.Fatal("readMu still held after CloseTimeout")
	}
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("read after close succeeded")
	}
}

// stuckConn's Close does not interrupt Read until release is closed.
type stuckConn struct {
	net.Conn
	release chan struct{}
}

func (c *stuckConn) Read(p []byte) (int, error) { <-c.release; return 0, io.EOF }
func (c *stuckConn) Close() error               { return nil }

// A connection whose Close does not unblock Read must not hang CloseTimeout.
func TestCloseTimeoutUninterruptibleRead(t *testing.T) {
	a, b := net.Pipe()
	go io.Copy(io.Discard, b)
	defer b.Close()
	sc := &stuckConn{Conn: a, release: make(chan struct{})}
	c := newConn(sc, true, "", nil, 0, 0)
	start := time.Now()
	c.CloseTimeout(StatusNormal, "", 50*time.Millisecond)
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Fatalf("CloseTimeout took %v", d)
	}
	close(sc.release)
	locked := make(chan struct{})
	go func() { c.readMu.Lock(); c.readMu.Unlock(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(testutil.Scale(time.Second)):
		t.Fatal("the draining goroutine never released readMu")
	}
}

// Close after the caller read only part of a message must skip the rest of
// that message before looking for the close frame.
func TestCloseWithPartiallyReadMessage(t *testing.T) {
	body := make([]byte, 100)
	body[0], body[1] = 0x88, 0x00
	url := server(t, "", nil, func(nc net.Conn) {
		nc.Write(frame(opBinary, true, body, 0))
		nc.SetReadDeadline(time.Now().Add(2 * time.Second))
		nc.Read(make([]byte, 64))
		nc.Write(frame(opClose, true, []byte{0x03, 0xe8}, 0))
		io.Copy(io.Discard, nc)
	})
	c := dialT(t, &Dialer{}, url)
	_, r, err := c.NextReader()
	if err != nil {
		t.Fatal(err)
	}
	r.Read(make([]byte, 1))
	c.CloseTimeout(StatusNormal, "", 3*time.Second)
	c.readMu.Lock()
	err = c.rerr
	c.readMu.Unlock()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 1000 {
		t.Fatalf("rerr %v", err)
	}
	// Close discarded the rest of the message: the reader must not report
	// a clean end of message.
	if _, err := r.Read(make([]byte, 1)); err != ErrClosed {
		t.Fatalf("Read after Close cut the message: %v, want ErrClosed", err)
	}
}

// Close from another goroutine while ReadMessage is in the middle of a
// message used to start the drain goroutine on the same bufio.Reader as
// the user's read (bug hunt 2 C2). Run under -race.
func TestCloseDuringMessageRead(t *testing.T) {
	cc, sc := net.Pipe()
	defer sc.Close()
	c := newConn(cc, true, "", nil, 0, 0)
	sent := make(chan struct{})
	go func() {
		// A binary frame claiming 100 bytes; send only 10.
		sc.Write([]byte{0x82, 100})
		sc.Write(make([]byte, 10))
		close(sent)
		io.Copy(io.Discard, sc) // the client's close frame
	}()
	done := make(chan error, 1)
	go func() {
		_, _, err := c.ReadMessage()
		done <- err
	}()
	<-sent
	if err := c.Close(StatusNormal, ""); err != nil {
		t.Logf("Close: %v", err)
	}
	if err := <-done; err == nil {
		t.Fatal("ReadMessage of a cut-off message returned no error")
	}
}
