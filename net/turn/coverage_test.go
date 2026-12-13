package turn

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// cvTCPProxy accepts TURN-over-TCP clients and forwards their messages
// to the UDP test server and the replies back, so the stream framing of
// the client (readStream, the TCP send path) runs against the same server.
func cvTCPProxy(t *testing.T, s *testServer) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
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
				u, err := net.Dial("udp4", s.pc.LocalAddr().String())
				if err != nil {
					return
				}
				defer u.Close()
				go func() { // server to client
					buf := make([]byte, 65536)
					for {
						n, err := u.Read(buf)
						if err != nil {
							return
						}
						out := buf[:n]
						if out[0]&0xc0 == 0x40 { // ChannelData is padded to 4 bytes on streams
							out = append(out, make([]byte, (4-n%4)%4)...)
						}
						if _, err := c.Write(out); err != nil {
							return
						}
					}
				}()
				for { // client to server
					var h [4]byte
					if _, err := io.ReadFull(c, h[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(h[2:]))
					msg := make([]byte, 4+n)
					copy(msg, h[:])
					if h[0]&0xc0 == 0x40 { // ChannelData: padding follows the data
						pad := (4 - n%4) % 4
						body := make([]byte, n+pad)
						if _, err := io.ReadFull(c, body); err != nil {
							return
						}
						copy(msg[4:], body[:n])
					} else { // STUN: 20 byte header, then the length
						rest := make([]byte, 16+n)
						if _, err := io.ReadFull(c, rest); err != nil {
							return
						}
						msg = append(msg[:4], rest...)
					}
					if _, err := u.Write(msg); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

func TestOverTCP(t *testing.T) {
	s := newTestServer(t)
	exercise(t, Config{Network: "tcp", Server: cvTCPProxy(t, s), Username: "user", Password: "pass"})
}

func TestAccessorsAndClose(t *testing.T) {
	s := newTestServer(t)
	r, err := Allocate(context.Background(), Config{Server: s.pc.LocalAddr().String(), Username: "user", Password: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.RelayedAddr().IsValid() {
		t.Error("no relayed address")
	}
	if !r.MappedAddr().IsValid() || !r.MappedAddr().Addr().IsLoopback() {
		t.Errorf("mapped address %v", r.MappedAddr())
	}
	if got := r.LocalAddr().String(); got != r.RelayedAddr().String() {
		t.Errorf("LocalAddr %q, RelayedAddr %v", got, r.RelayedAddr())
	}
	if got := r.ServerAddr().String(); got != s.pc.LocalAddr().String() {
		t.Errorf("ServerAddr %q, want %q", got, s.pc.LocalAddr())
	}

	// SetDeadline sets both deadlines; a past read deadline times out at once.
	if err := r.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ReadFrom(make([]byte, 10)); err == nil {
		t.Error("read with a past deadline succeeded")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Errorf("read error %v, want a timeout", err)
	}
	if err := r.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}

	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, _, err := r.ReadFrom(make([]byte, 10)); !errors.Is(err, ErrClosed) {
		t.Errorf("ReadFrom after Close: %v, want ErrClosed", err)
	}
	if _, err := r.WriteTo([]byte("x"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}); err == nil {
		t.Error("WriteTo after Close succeeded")
	}
}

func TestAllocateErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()

	if _, err := Allocate(ctx, Config{Network: "sctp", Server: "127.0.0.1:3478"}); err == nil || !strings.Contains(err.Error(), "turn: unknown network") {
		t.Errorf("unknown network: %v", err)
	}
	// A TCP port nobody listens on.
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	dead := l.Addr().String()
	l.Close()
	if _, err := Allocate(ctx, Config{Network: "tcp", Server: dead}); err == nil {
		t.Error("tcp to a closed port succeeded")
	}
	if _, err := Allocate(ctx, Config{Network: "tls", Server: dead}); err == nil {
		t.Error("tls to a closed port succeeded")
	}
	// A UDP server that never answers: the context ends the attempt.
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	start := time.Now()
	if _, err := Allocate(ctx, Config{Server: silent.LocalAddr().String(), Username: "u", Password: "p"}); err == nil {
		t.Error("allocation against a silent server succeeded")
	}
	if d := time.Since(start); d > testutil.ScaleMax(5*time.Second, 20*time.Second) { // below the ~39.5 s STUN retry total
		t.Errorf("silent server held Allocate for %v", d)
	}
}
