package turn

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/stun"
)

// pipeServer is a minimal unauthenticated TURN server over a stream conn.
// It answers every request with success; before is called first and may
// write extra bytes or hold the answer (return false to skip it).
func pipeServer(t *testing.T, c net.Conn, before func(m *stun.Message) bool) {
	t.Helper()
	go func() {
		var hdr [4]byte
		for {
			if _, err := io.ReadFull(c, hdr[:]); err != nil {
				return
			}
			var n int
			if hdr[0]&0xc0 == 0x40 {
				n = 4 + (int(binary.BigEndian.Uint16(hdr[2:]))+3)&^3
			} else {
				n, _ = stun.MessageLength(hdr[:])
			}
			b := make([]byte, n)
			copy(b, hdr[:])
			if _, err := io.ReadFull(c, b[4:]); err != nil {
				return
			}
			m, err := stun.Parse(b)
			if err != nil || m.Type.Class != stun.ClassRequest {
				continue
			}
			if before != nil && !before(m) {
				continue
			}
			resp := stun.NewResponse(m, stun.ClassSuccess)
			if m.Type.Method == stun.MethodAllocate {
				resp.AddXORAddress(stun.AttrXORRelayedAddress, netip.MustParseAddrPort("192.0.2.1:50000"))
				resp.AddUint32(stun.AttrLifetime, 600)
			}
			if _, err := c.Write(resp.Bytes()); err != nil {
				return
			}
		}
	}()
}

// A STUN header with a length field over 65524 used to make readStream
// slice past its buffer and panic in the reader goroutine (bug hunt 2 C1).
// The oversized message must be read and dropped, keeping the stream in
// sync for the next message.
func TestStreamHugeSTUNLength(t *testing.T) {
	cc, sc := net.Pipe()
	defer sc.Close()
	pipeServer(t, sc, func(m *stun.Message) bool {
		if m.Type.Method == stun.MethodAllocate {
			// A non-STUN frame (zero magic cookie) with the largest length.
			big := make([]byte, stun.HeaderSize+0xffff)
			copy(big, []byte{0x01, 0x13, 0xff, 0xff})
			if _, err := sc.Write(big); err != nil {
				return false
			}
		}
		return true
	})
	r, err := Allocate(context.Background(), Config{Network: "tcp", Server: "x:3478", Conn: cc})
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if got := r.RelayedAddr().String(); got != "192.0.2.1:50000" {
		t.Errorf("RelayedAddr = %s", got)
	}
	r.Close()
}

// Close used to write the Transactor's Rc while a channel-bind goroutine
// started by WriteTo could be inside Transactor.Do reading it (bug hunt 2
// C6). Run under -race.
func TestCloseDuringChannelBind(t *testing.T) {
	cc, sc := net.Pipe()
	defer sc.Close()
	held := make(chan *stun.Message, 1)
	pipeServer(t, sc, func(m *stun.Message) bool {
		switch m.Type.Method {
		case stun.MethodChannelBind:
			// Keep the bind in flight until Close's Refresh arrives.
			held <- m
			return false
		case stun.MethodRefresh:
			select {
			case hm := <-held:
				if _, err := sc.Write(stun.NewResponse(hm, stun.ClassSuccess).Bytes()); err != nil {
					return false
				}
			default:
			}
		}
		return true
	})
	r, err := Allocate(context.Background(), Config{Network: "tcp", Server: "x:3478", Conn: cc})
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if _, err := r.WriteTo([]byte("hi"), &net.UDPAddr{IP: net.IPv4(192, 0, 2, 9), Port: 4000}); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Logf("Close: %v", err)
	}
}
