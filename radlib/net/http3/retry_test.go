package http3

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeConn is an h3Conn that answers GOAWAY or a 200 with an empty body.
type fakeConn struct {
	goaway bool
	got    []byte
	closed atomic.Bool
}

func (c *fakeConn) RoundTrip(ctx context.Context, req *Request) (*Response, error) {
	if c.goaway {
		return nil, ErrGoAway
	}
	if req.Body != nil {
		c.got, _ = io.ReadAll(req.Body)
	}
	return &Response{Status: 200, Body: &Body{br: bufio.NewReader(strings.NewReader("")), stop: func() bool { return true }}}, nil
}
func (c *fakeConn) Usable() bool { return !c.closed.Load() }
func (c *fakeConn) Close() error { c.closed.Store(true); return nil }
func (c *fakeConn) ConnectionState() tls.ConnectionState {
	return tls.ConnectionState{NegotiatedProtocol: "h3"}
}

type trackBody struct {
	io.Reader
	closed bool
}

func (b *trackBody) Close() error { b.closed = true; return nil }

// goawayTransport returns a Transport whose first connection answers
// GOAWAY and whose later connections succeed.
func goawayTransport() (*Transport, *int) {
	dials := 0
	tr := &Transport{dialConn: func(ctx context.Context, serverName, addr string) (h3Conn, error) {
		dials++
		return &fakeConn{goaway: dials == 1}, nil
	}}
	return tr, &dials
}

func TestGoAwayRetryBodies(t *testing.T) {
	tr, dials := goawayTransport()
	first := &trackBody{Reader: strings.NewReader("data")}
	var second *trackBody
	req, _ := http.NewRequest("POST", "https://example.com/", first)
	req.GetBody = func() (io.ReadCloser, error) {
		second = &trackBody{Reader: strings.NewReader("data")}
		return second, nil
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if *dials != 2 {
		t.Fatalf("%d dials, want 2", *dials)
	}
	if resp.Request != req {
		t.Fatal("resp.Request is not the caller's request")
	}
	if !first.closed {
		t.Fatal("original body not closed after retry")
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if second == nil || !second.closed {
		t.Fatal("replacement body not closed with the response")
	}
}

func TestGoAwayGetBodyError(t *testing.T) {
	tr, _ := goawayTransport()
	first := &trackBody{Reader: strings.NewReader("data")}
	req, _ := http.NewRequest("POST", "https://example.com/", first)
	boom := errors.New("boom")
	req.GetBody = func() (io.ReadCloser, error) { return nil, boom }
	if _, err := tr.RoundTrip(req); err != boom {
		t.Fatalf("err = %v", err)
	}
	if !first.closed {
		t.Fatal("original body not closed when GetBody fails")
	}
}

func TestGoAwayNoReplay(t *testing.T) {
	tr, dials := goawayTransport()
	first := &trackBody{Reader: strings.NewReader("data")}
	req, _ := http.NewRequest("POST", "https://example.com/", first)
	req.GetBody = nil
	if _, err := tr.RoundTrip(req); err != ErrGoAway {
		t.Fatalf("err = %v", err)
	}
	if *dials != 1 || !first.closed {
		t.Fatalf("dials %d, body closed %v", *dials, first.closed)
	}
}

func TestDropRemovesEntry(t *testing.T) {
	tr := &Transport{dialConn: func(ctx context.Context, serverName, addr string) (h3Conn, error) {
		return &fakeConn{}, nil
	}}
	cc, err := tr.conn(context.Background(), "example.com", "192.0.2.1:443")
	if err != nil {
		t.Fatal(err)
	}
	tr.drop("example.com", "192.0.2.1:443", cc)
	tr.mu.Lock()
	n := len(tr.conns)
	tr.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d entries left after drop", n)
	}
	if !cc.(*fakeConn).closed.Load() {
		t.Fatal("dropped connection not closed")
	}
}
