package ice

import (
	"net"
	"net/netip"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/stun"
)

// An on-path attacker takes a peer's authenticated Binding request and
// appends attributes after MESSAGE-INTEGRITY (recomputing the keyless
// FINGERPRINT). RFC 8489 14.5 says such attributes must be ignored (#309).
func b4Request(t *testing.T, a *Agent, extra func(*stun.Builder)) *stun.Message {
	t.Helper()
	b := stun.NewRequest(stun.MethodBinding).
		AddString(stun.AttrUsername, a.localUfrag+":peer").
		AddUint32(stun.AttrPriority, 100).
		AddUint64(stun.AttrICEControlled, 1). // legit peer is controlled
		AddIntegrity([]byte(a.localPwd))
	extra(b) // unprotected, after MESSAGE-INTEGRITY
	m := b.AddFingerprint().Message()
	if err := m.CheckIntegrity([]byte(a.localPwd)); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestB4ICEUnprotectedAttrsAfterIntegrity(t *testing.T) {
	a, err := NewAgent(Config{})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	b := &base{pc: pc, addr: netip.MustParseAddrPort(pc.LocalAddr().String())}
	a.mu.Lock()
	a.started, a.controlling, a.tiebreaker = true, true, 1<<62
	a.mu.Unlock()
	m := b4Request(t, a, func(b *stun.Builder) {
		b.AddUint64(stun.AttrICEControlling, ^uint64(0))
	})
	a.handleRequest(b, netip.MustParseAddrPort("127.0.0.1:9"), m)
	a.mu.Lock()
	controlling := a.controlling
	a.mu.Unlock()
	if !controlling {
		t.Errorf("agent switched to controlled because of an ICE-CONTROLLING attribute placed after MESSAGE-INTEGRITY (not authenticated)")
	}
}
