package websocket

import (
	"math"
	"net"
	"testing"
)

// TestMaxMessageSizeNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): a zero Dialer or Upgrader MaxMessageSize means 32 MiB, and
// a negative value means no limit. Both pass the field to newConn.
func TestMaxMessageSizeNegativeUnlimited(t *testing.T) {
	for _, tc := range []struct{ in, want int64 }{{0, 32 << 20}, {-1, math.MaxInt64}, {7, 7}} {
		a, b := net.Pipe()
		c := newConn(a, true, "", nil, 0, tc.in)
		if c.maxMsg != tc.want {
			t.Errorf("MaxMessageSize %d: limit %d, want %d", tc.in, c.maxMsg, tc.want)
		}
		a.Close()
		b.Close()
	}
}
