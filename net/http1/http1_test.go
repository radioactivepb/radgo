package http1

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func dial(t *testing.T, addr string) *ClientConn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	cc := NewClientConn(c, nil)
	t.Cleanup(func() { cc.Close() })
	return cc
}

func get(path, host string, extra ...HeaderField) *Request {
	f := []HeaderField{{Name: ":method", Value: "GET"}, {Name: ":scheme", Value: "http"}, {Name: ":authority", Value: host}, {Name: ":path", Value: path}}
	return &Request{Fields: append(f, extra...)}
}

func readAll(t *testing.T, r *Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAgainstStdlibServer(t *testing.T) {
	var conns atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Order", "1")
		w.Header().Set("X-Host", r.Host)
		fmt.Fprint(w, "hello")
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %d %v %s|%s", r.Method, r.ContentLength, r.TransferEncoding, b, r.Trailer.Get("X-Sum"))
	})
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Trailer", "X-Done")
		for i := 0; i < 5; i++ {
			fmt.Fprintf(w, "part%d;", i)
			w.(http.Flusher).Flush()
		}
		w.Header().Set("X-Done", "yes")
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 1<<20))
	})
	mux.HandleFunc("/nocontent", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/notmod", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(304) })
	mux.HandleFunc("/hints", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", "</a.css>; rel=preload")
		w.WriteHeader(103)
		w.Header().Del("Link")
		fmt.Fprint(w, "final")
	})
	mux.HandleFunc("/close", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		fmt.Fprint(w, "bye")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	host := srv.Listener.Addr().String()
	cc := dial(t, host)
	ctx := context.Background()

	resp, err := cc.RoundTrip(ctx, get("/hello", host))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.Get("x-host") != host || readAll(t, resp) != "hello" {
		t.Fatalf("bad response %+v", resp)
	}

	body := strings.NewReader("abc")
	resp, err = cc.RoundTrip(ctx, &Request{Fields: []HeaderField{{Name: ":method", Value: "POST"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/echo"}}, Body: body, ContentLength: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, resp); got != "POST 3 [] abc|" {
		t.Fatalf("echo: %q", got)
	}

	resp, err = cc.RoundTrip(ctx, &Request{
		Fields:        []HeaderField{{Name: ":method", Value: "PUT"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/echo"}, {Name: "trailer", Value: "X-Sum"}},
		Body:          io.MultiReader(strings.NewReader("de"), strings.NewReader("fg")),
		ContentLength: -1,
		Trailer:       func() []HeaderField { return []HeaderField{{Name: "X-Sum", Value: "42"}} },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, resp); got != "PUT -1 [chunked] defg|42" {
		t.Fatalf("chunked echo: %q", got)
	}

	resp, err = cc.RoundTrip(ctx, get("/chunked", host))
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, resp); got != "part0;part1;part2;part3;part4;" {
		t.Fatalf("chunked: %q", got)
	}
	if len(resp.Body.Trailer) != 1 || resp.Body.Trailer[0] != (HeaderField{Name: "x-done", Value: "yes"}) {
		t.Fatalf("trailer: %v", resp.Body.Trailer)
	}

	for _, p := range []string{"/nocontent", "/notmod"} {
		resp, err = cc.RoundTrip(ctx, get(p, host))
		if err != nil {
			t.Fatal(err)
		}
		if readAll(t, resp) != "" {
			t.Fatal("expected empty body")
		}
	}
	resp, err = cc.RoundTrip(ctx, &Request{Fields: []HeaderField{{Name: ":method", Value: "HEAD"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/big"}}})
	if err != nil {
		t.Fatal(err)
	}
	if readAll(t, resp) != "" || resp.Status != 200 {
		t.Fatal("HEAD")
	}

	resp, err = cc.RoundTrip(ctx, get("/hints", host))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Interim) != 1 || resp.Interim[0].Status != 103 || resp.Interim[0].Get("link") == "" || readAll(t, resp) != "final" {
		t.Fatalf("early hints: %+v", resp.Interim)
	}

	// Closing a large unread body closes the connection.
	resp, err = cc.RoundTrip(ctx, get("/big", host))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cc.RoundTrip(ctx, get("/hello", host)); err != ErrBusy {
		t.Fatalf("expected ErrBusy, got %v", err)
	}
	resp.Body.Close()
	if cc.Usable() {
		t.Fatal("connection should be closed after abandoning a 1 MiB body")
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("expected one connection so far, server saw %d", n)
	}

	cc = dial(t, host)
	resp, err = cc.RoundTrip(ctx, get("/close", host))
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, resp)
	if cc.Usable() {
		t.Fatal("connection: close not honoured")
	}

	cc = dial(t, host)
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err = cc.RoundTrip(cctx, get("/slow", host))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestExpectContinue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reject" {
			w.WriteHeader(417)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Write(b)
	}))
	defer srv.Close()
	host := srv.Listener.Addr().String()
	cc := dial(t, host)
	resp, err := cc.RoundTrip(context.Background(), &Request{
		Fields: []HeaderField{{Name: ":method", Value: "POST"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/ok"}, {Name: "expect", Value: "100-continue"}},
		Body:   strings.NewReader("data"), ContentLength: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, resp); got != "data" || len(resp.Interim) != 1 || resp.Interim[0].Status != 100 {
		t.Fatalf("got %q interim %v", got, resp.Interim)
	}
	resp, err = cc.RoundTrip(context.Background(), &Request{
		Fields: []HeaderField{{Name: ":method", Value: "POST"}, {Name: ":authority", Value: host}, {Name: ":path", Value: "/reject"}, {Name: "expect", Value: "100-continue"}},
		Body:   strings.NewReader("data"), ContentLength: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, resp)
	if resp.Status != 417 || cc.Usable() {
		t.Fatalf("status %d usable %v", resp.Status, cc.Usable())
	}
}

func TestUpgrade(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: echo\r\nConnection: Upgrade\r\n\r\n")
		brw.Flush()
		line, _ := brw.ReadString('\n')
		brw.WriteString("echo:" + line)
		brw.Flush()
	}))
	defer srv.Close()
	host := srv.Listener.Addr().String()
	cc := dial(t, host)
	resp, err := cc.RoundTrip(context.Background(), get("/", host, HeaderField{Name: "connection", Value: "upgrade"}, HeaderField{Name: "upgrade", Value: "echo"}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 101 || resp.Stream == nil {
		t.Fatalf("status %d", resp.Status)
	}
	io.WriteString(resp.Stream, "ping\n")
	line, err := bufio.NewReader(resp.Stream).ReadString('\n')
	if err != nil || line != "echo:ping\n" {
		t.Fatalf("%q %v", line, err)
	}
	resp.Stream.Close()
}

// rawServer answers each connection with a canned byte string.
func rawServer(t *testing.T, reply string) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					line, err := br.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				io.WriteString(c, reply)
			}()
		}
	}()
	return l.Addr().String()
}

func TestRawResponses(t *testing.T) {
	cases := []struct {
		name, reply, body string
		wantErr           bool
		reusable          bool
	}{
		{"http10 to eof", "HTTP/1.0 200 OK\r\n\r\nall of it", "all of it", false, false},
		{"bare lf", "HTTP/1.1 200 OK\nContent-Length: 2\n\nhi", "hi", false, true},
		{"folded", "HTTP/1.1 200 OK\r\nX-A: one\r\n two\r\nContent-Length: 0\r\n\r\n", "", false, true},
		{"cl list", "HTTP/1.1 200 OK\r\nContent-Length: 3, 3\r\n\r\nabc", "abc", false, true},
		{"cl conflict", "HTTP/1.1 200 OK\r\nContent-Length: 3\r\nContent-Length: 4\r\n\r\nabcd", "", true, false},
		{"cl plus", "HTTP/1.1 200 OK\r\nContent-Length: +3\r\n\r\nabc", "", true, false},
		{"te wins", "HTTP/1.1 200 OK\r\nContent-Length: 100\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n", "abc", false, true},
		{"te not chunked", "HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip\r\n\r\nraw", "raw", false, false},
		{"chunk ext", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3;x=y\r\nabc\r\n0\r\n\r\n", "abc", false, true},
		{"bad chunk", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\nabc\r\n0\r\n\r\n", "", true, false},
		{"short body", "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc", "", true, false},
		{"bad status", "HTTP/1.1 2000 OK\r\n\r\n", "", true, false},
		{"not http", "SSH-2.0-OpenSSH\r\n\r\n", "", true, false},
		{"no reason", "HTTP/1.1 200\r\nContent-Length: 1\r\n\r\nx", "x", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			host := rawServer(t, c.reply)
			cc := dial(t, host)
			resp, err := cc.RoundTrip(context.Background(), get("/", host))
			var body []byte
			if err == nil {
				body, err = io.ReadAll(resp.Body)
			}
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got body %q", body)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != c.body {
				t.Fatalf("body %q want %q", body, c.body)
			}
			if cc.Usable() != c.reusable {
				t.Fatalf("usable %v want %v", cc.Usable(), c.reusable)
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	cc := NewClientConn(nil, nil)
	bad := [][]HeaderField{
		{{Name: ":method", Value: "GET"}, {Name: ":path", Value: "/"}, {Name: "host", Value: "x"}},
		{{Name: ":method", Value: "G T"}, {Name: ":path", Value: "/"}},
		{{Name: ":method", Value: "GET"}, {Name: ":path", Value: "/a b"}},
		{{Name: ":method", Value: "GET"}, {Name: ":path", Value: "/"}, {Name: "x", Value: "a\r\nInjected: 1"}},
		{{Name: ":method", Value: "GET"}, {Name: ":path", Value: "/"}, {Name: "bad name", Value: "1"}},
		{{Name: ":method", Value: "GET"}, {Name: "x", Value: "1"}, {Name: ":path", Value: "/"}},
	}
	for i, f := range bad {
		if _, err := cc.RoundTrip(context.Background(), &Request{Fields: f}); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

// pipeConn feeds a fixed response to the client and discards writes.
type pipeConn struct {
	net.Conn
	r io.Reader
}

func (p *pipeConn) Read(b []byte) (int, error)       { return p.r.Read(b) }
func (p *pipeConn) Write(b []byte) (int, error)      { return len(b), nil }
func (p *pipeConn) Close() error                     { return nil }
func (p *pipeConn) SetDeadline(time.Time) error      { return nil }
func (p *pipeConn) SetReadDeadline(time.Time) error  { return nil }
func (p *pipeConn) SetWriteDeadline(time.Time) error { return nil }

func FuzzResponse(f *testing.F) {
	f.Add([]byte("HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\nabc"))
	f.Add([]byte("HTTP/1.1 103 Early\r\nLink: x\r\n\r\nHTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\nX: y\r\n\r\n"))
	f.Add([]byte("HTTP/1.0 200 OK\r\n\r\nbody"))
	f.Fuzz(func(t *testing.T, data []byte) {
		cc := NewClientConn(&pipeConn{r: bytes.NewReader(data)}, &Config{MaxHeaderBytes: 4096, Lenient: true})
		resp, err := cc.RoundTrip(context.Background(), &Request{Fields: []HeaderField{{Name: ":method", Value: "GET"}, {Name: ":authority", Value: "x"}, {Name: ":path", Value: "/"}}})
		if err != nil {
			return
		}
		if resp.Body != nil {
			io.Copy(io.Discard, resp.Body)
		}
	})
}
