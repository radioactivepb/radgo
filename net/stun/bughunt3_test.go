package stun

import (
	"net"
	"sync"
	"testing"

	"git.radon.win/radon/radlib-go/internal/testutil"
)

// Concurrent Close calls must not panic with "close of closed channel" (#230).
func TestClientConcurrentClose(t *testing.T) {
	n := 2000
	if testutil.RaceEnabled {
		n = 200
	}
	for i := 0; i < n; i++ {
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Skip(err)
		}
		c := NewClient(conn)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; c.Close() }()
		}
		close(start)
		wg.Wait()
		conn.Close()
	}
}
