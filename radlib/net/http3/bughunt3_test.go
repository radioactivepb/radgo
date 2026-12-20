package http3

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"
)

// unusableConn is an h3Conn that is never usable; onUsable runs the first
// time Usable is asked, between conn() releasing and re-taking t.mu.
type unusableConn struct {
	onUsable func()
}

func (c *unusableConn) RoundTrip(context.Context, *Request) (*Response, error) {
	return nil, errors.New("unusable")
}

func (c *unusableConn) Usable() bool {
	if f := c.onUsable; f != nil {
		c.onUsable = nil
		f()
	}
	return false
}

func (c *unusableConn) Close() error                         { return nil }
func (c *unusableConn) ConnectionState() tls.ConnectionState { return tls.ConnectionState{} }

// CloseIdleConnections running while a request looks at a pooled entry
// must not leave conn() writing into a nil map (#232).
func TestCloseIdleWhileWaitingOnEntry(t *testing.T) {
	var tr *Transport
	stale := &unusableConn{}
	dials := 0
	tr = &Transport{dialConn: func(ctx context.Context, serverName, addr string) (h3Conn, error) {
		dials++
		if dials == 1 {
			return stale, nil
		}
		return &unusableConn{}, nil
	}}
	if _, err := tr.conn(context.Background(), "example.com", "example.com:443"); err != nil {
		t.Fatal(err)
	}
	stale.onUsable = tr.CloseIdleConnections
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("panic: %v", p)
		}
	}()
	if _, err := tr.conn(context.Background(), "example.com", "example.com:443"); err != nil {
		t.Fatal(err)
	}
	if dials != 2 {
		t.Errorf("dials = %d, want 2", dials)
	}
}
