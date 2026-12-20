package quic

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
)

// TestWriteContextCancel: a WriteContext blocked on a full send buffer
// returns ctx.Err() and the bytes it queued once ctx is cancelled (#149).
func TestWriteContextCancel(t *testing.T) {
	c := testConn()
	s := newStream(c, 0)
	c.streams[0] = s
	// Leave room for 10 bytes only.
	s.sendBuf = make([]byte, maxSendBuffer-10)
	ctx, cancel := context.WithCancel(context.Background())
	type res struct {
		n   int
		err error
	}
	done := make(chan res, 1)
	go func() {
		n, err := s.WriteContext(ctx, make([]byte, 100))
		done <- res{n, err}
	}()
	cancel()
	r := <-done
	if r.n != 10 || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("got (%d, %v), want (10, context.Canceled)", r.n, r.err)
	}
	if len(s.sendBuf) != maxSendBuffer {
		t.Fatalf("send buffer %d bytes, want the 10 queued bytes kept", len(s.sendBuf))
	}

	// A done ctx does not stop a write that needs no wait.
	s.sendBuf = nil
	if n, err := s.WriteContext(ctx, []byte("abc")); n != 3 || err != nil {
		t.Fatalf("write with room: (%d, %v)", n, err)
	}
}

// TestDialNilTLSConfig: Dial with a nil tlsConf returns errNilTLSConfig
// and closes pc instead of panicking (#158).
func TestDialNilTLSConfig(t *testing.T) {
	pc := silentPeer(t)
	c, err := Dial(context.Background(), pc, nil, nil)
	if c != nil || err != errNilTLSConfig {
		t.Fatalf("got (%v, %v), want errNilTLSConfig", c, err)
	}
	if _, err := pc.Write([]byte{0}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("pc still open after a failed Dial: %v", err)
	}
	if _, err := Dial(context.Background(), nil, &tls.Config{ServerName: "x"}, nil); err == nil {
		t.Fatal("Dial with a nil pc succeeded")
	}
}
