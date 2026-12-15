package quic

import (
	"testing"
	"time"
)

// A huge peer max_idle_timeout must not overflow time.Duration and wrap to a
// tiny timeout (#233).
func TestMaxIdleTimeoutOverflow(t *testing.T) {
	for _, ms := range []uint64{18446744073710, 1<<62 - 1, 9223372036855} {
		p, err := parseParams(appendParam(nil, tpMaxIdleTimeout, ms))
		if err != nil {
			t.Fatal(err)
		}
		if p.maxIdleTimeout < 290*365*24*time.Hour {
			t.Errorf("max_idle_timeout of %d ms parsed as %v", ms, p.maxIdleTimeout)
		}
	}
	p, err := parseParams(appendParam(nil, tpMaxIdleTimeout, 30000))
	if err != nil || p.maxIdleTimeout != 30*time.Second {
		t.Errorf("30000 ms parsed as %v, %v", p.maxIdleTimeout, err)
	}
}
