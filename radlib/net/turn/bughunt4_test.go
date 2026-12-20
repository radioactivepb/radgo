package turn

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/stun"
)

// TestB4TURNUnauthenticatedSuccessAccepted: once the client holds the
// long-term key, a success response with no MESSAGE-INTEGRITY, or with only
// MESSAGE-INTEGRITY-SHA256, is rejected (#316).
func TestB4TURNUnauthenticatedSuccessAccepted(t *testing.T) {
	for _, tc := range []struct {
		name string
		add  func(b *stun.Builder)
	}{
		{"no integrity", func(b *stun.Builder) {}},
		{"bad MI-SHA256 only", func(b *stun.Builder) { b.AddIntegritySHA256([]byte("wrong key")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Relay{
				cfg:   Config{Username: "u", Password: "p"},
				key:   stun.LongTermKey("u", "realm", "p"),
				realm: "realm", nonce: "n",
				done: make(chan struct{}),
			}
			r.tr.RTO = 50 * time.Millisecond
			forged := netip.MustParseAddrPort("203.0.113.66:4444")
			r.send = func(b []byte) error {
				req, err := stun.Parse(append([]byte(nil), b...))
				if err != nil {
					return err
				}
				go func() {
					rb := stun.NewResponse(req, stun.ClassSuccess).
						AddXORAddress(stun.AttrXORRelayedAddress, forged).
						AddUint32(stun.AttrLifetime, 600)
					tc.add(rb)
					r.handle(rb.AddFingerprint().Bytes())
				}()
				return nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := r.allocate(ctx); err == nil {
				t.Errorf("allocate accepted an unauthenticated success response; relayed address %v is attacker-chosen", r.relayed)
			}
		})
	}
}
