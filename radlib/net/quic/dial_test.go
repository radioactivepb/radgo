package quic

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// silentPeer returns a UDP socket connected to a peer that never
// answers.
func silentPeer(t *testing.T) net.Conn {
	t.Helper()
	l, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	pc, err := net.Dial("udp", l.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	return pc
}

// TestDialDeadlineWrapsCtxErr: a handshake cut off by ctx's deadline
// matches both ErrHandshakeTimeout and context.DeadlineExceeded
// (API.md "Context"), and Dial closes pc.
func TestDialDeadlineWrapsCtxErr(t *testing.T) {
	pc := silentPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := Dial(ctx, pc, &tls.Config{ServerName: "x", NextProtos: []string{"h3"}}, nil)
	if err != ErrHandshakeTimeout || !errors.Is(err, ErrHandshakeTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want ErrHandshakeTimeout (==, errors.Is) and context.DeadlineExceeded", err)
	}
	if err.Error() != "quic: handshake timeout" {
		t.Fatalf("text %q changed", err)
	}
	// Wrapped, it still matches both; context.DeadlineExceeded does not
	// match ErrHandshakeTimeout the other way round.
	w := fmt.Errorf("dial h3: %w", err)
	if !errors.Is(w, ErrHandshakeTimeout) || !errors.Is(w, context.DeadlineExceeded) {
		t.Fatalf("wrapped: %v", w)
	}
	if errors.Is(context.DeadlineExceeded, ErrHandshakeTimeout) {
		t.Fatal("context.DeadlineExceeded matches ErrHandshakeTimeout")
	}
	if _, err := pc.Write([]byte{0}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("pc still open after a failed Dial: %v", err)
	}
}

// TestDialTLSErrorClosesPC: Dial closes pc on every error, including a
// TLS configuration error before any packet is sent.
func TestDialTLSErrorClosesPC(t *testing.T) {
	pc := silentPeer(t)
	_, err := Dial(context.Background(), pc, &tls.Config{NextProtos: []string{"h3"}}, nil)
	if err == nil {
		t.Fatal("Dial without ServerName succeeded")
	}
	if _, err := pc.Write([]byte{0}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("pc still open after a failed Dial: %v", err)
	}
}

func TestConnIsCloser(t *testing.T) {
	var c any = (*Conn)(nil)
	if _, ok := c.(io.Closer); !ok {
		t.Fatal("*Conn is not an io.Closer")
	}
}
