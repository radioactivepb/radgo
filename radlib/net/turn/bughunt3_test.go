package turn

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/stun"
)

func testStreamRelay(peer netip.AddrPort, bound bool, sent *[]byte) *Relay {
	ready := make(chan struct{})
	close(ready)
	r := &Relay{
		stream:   true,
		send:     func(b []byte) error { *sent = append(*sent, b...); return nil },
		perms:    map[netip.Addr]*perm{peer.Addr(): {ready: ready}},
		channels: map[netip.AddrPort]*channel{},
		byNum:    map[uint16]*channel{},
		done:     make(chan struct{}),
		nextChan: 0x5000, // no channels left: unbound writes use Send indications
	}
	if bound {
		r.channels[peer] = &channel{num: 0x4000, peer: peer, bound: true}
	}
	return r
}

// streamFrames splits a TURN-over-TCP stream into frames as a server does.
func streamFrames(t *testing.T, b []byte) []string {
	var frames []string
	for len(b) >= 4 {
		var n int
		if b[0]&0xc0 == 0x40 {
			n = 4 + (int(binary.BigEndian.Uint16(b[2:]))+3)&^3
		} else {
			n, _ = stun.MessageLength(b)
		}
		if n <= 0 || n > len(b) {
			t.Fatalf("truncated frame: %d of %d bytes", n, len(b))
		}
		if m, err := stun.Parse(b[:n]); err == nil {
			frames = append(frames, "STUN "+m.Type.String())
		} else {
			frames = append(frames, "ChannelData")
		}
		b = b[n:]
	}
	return frames
}

// WriteTo of a payload too long for one ChannelData message or Send
// indication is rejected, so its bytes past 64 KiB cannot be parsed by the
// server as further frames (#236). Payloads that fit go out as one frame.
func TestWriteToLengthLimit(t *testing.T) {
	peer := netip.MustParseAddrPort("192.0.2.1:5000")
	to := net.UDPAddrFromAddrPort(peer)
	inj := stun.NewRequest(stun.MethodRefresh).AddUint32(stun.AttrLifetime, 0).Bytes()
	for _, tc := range []struct {
		bound bool
		n     int
		ok    bool
	}{
		{true, 65536 + 24, false},
		{true, 1 << 17, false},
		{true, 65535, true},
		{false, 65536 + 24, false},
		{false, 65535, false},
		{false, 65500, true},
	} {
		var sent []byte
		r := testStreamRelay(peer, tc.bound, &sent)
		p := make([]byte, tc.n)
		copy(p[24:], inj)
		if tc.n > 65536+24 {
			copy(p[65536+24:], inj)
		}
		n, err := r.WriteTo(p, to)
		if !tc.ok {
			if err == nil || n != 0 || len(sent) != 0 {
				t.Errorf("bound=%v len %d: WriteTo = %d, %v, sent %d bytes; want an error and nothing sent", tc.bound, tc.n, n, err, len(sent))
			}
			continue
		}
		if err != nil || n != tc.n {
			t.Errorf("bound=%v len %d: WriteTo = %d, %v", tc.bound, tc.n, n, err)
			continue
		}
		if f := streamFrames(t, sent); len(f) != 1 {
			t.Errorf("bound=%v len %d: one WriteTo produced frames %q", tc.bound, tc.n, f)
		}
	}
}
