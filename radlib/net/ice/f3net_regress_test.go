package ice

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/stun"
)

type f3Sink struct{ net.PacketConn }

func (f3Sink) WriteTo(p []byte, _ net.Addr) (int, error) { return len(p), nil }

// Regression test for #364; the text below describes the bug it caught.
// One authenticated Binding request (a peer's own, or one an on-path
// observer captured: MESSAGE-INTEGRITY does not cover the source address)
// sent from many source addresses adds one peer-reflexive remote candidate
// per address. Pairs are capped (maxPairs); a.remotes is not, and every
// packet the agent receives scans it under a.mu.
func TestRemotesBounded(t *testing.T) {
	a, err := NewAgent(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b := &base{pc: f3Sink{}, addr: netip.MustParseAddrPort("192.0.2.1:5000")}
	a.mu.Lock()
	a.started = true
	a.locals = append(a.locals, &local{c: Candidate{Type: Host}, base: b, addr: b.addr})
	a.mu.Unlock()
	m := stun.NewRequest(stun.MethodBinding).
		AddString(stun.AttrUsername, a.localUfrag+":peer").
		AddUint32(stun.AttrPriority, 100).
		AddIntegrity([]byte(a.localPwd)).AddFingerprint().Message()
	const n = 20000
	start := time.Now()
	for i := 0; i < n; i++ {
		src := netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, byte(i >> 8), byte(i)}), 4000)
		a.handleRequest(b, src, m)
	}
	a.mu.Lock()
	remotes, pairs := len(a.remotes), len(a.pairs)
	a.mu.Unlock()
	if remotes > maxRemotes {
		t.Fatalf("%d replays of one request left %d remote candidates (%d pairs, cap %d) in %v",
			n, remotes, pairs, maxPairs, time.Since(start).Round(time.Millisecond))
	}
}
