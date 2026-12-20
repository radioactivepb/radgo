package quic

import (
	"context"
	"testing"
	"time"
)

// Regression test for #359; the text below describes the bug it caught.
// A server that opens unidirectional streams and resets each one at
// once gets its stream credit back (maybeRemove) while the *Stream stays in
// c.acceptQ. A client that never calls AcceptUniStream (it cannot turn
// incoming uni streams off: MaxIncomingUniStreams 0 means 100) queues them
// without bound.
func TestAcceptQueueBoundedByStreamLimit(t *testing.T) {
	c := testConn()
	app := c.spaces[spaceApp]
	now := time.Now()
	const streams = 50000
	next := uint64(0) // next server uni stream number
	for next < streams {
		// One 1200-byte packet of RESET_STREAM frames, never beyond the
		// limit the client has advertised (c.maxIncomingUni is what its
		// MAX_STREAMS frames carry).
		var p []byte
		for len(p) < 1100 && next < streams && next < c.maxIncomingUni {
			p = AppendVarint(p, 0x04)     // RESET_STREAM
			p = AppendVarint(p, next*4+3) // server-initiated unidirectional
			p = AppendVarint(p, 0)        // error code
			p = AppendVarint(p, 0)        // final size
			next++
		}
		if len(p) == 0 {
			break // out of stream credit: bounded
		}
		if _, err := c.handleFrames(app, p, now); err != nil {
			t.Fatalf("after %d streams: %v", next, err)
		}
	}
	if n := len(c.acceptQ); n > 2*int(c.cfg.MaxIncomingUniStreams) {
		t.Errorf("%d reset streams are queued for AcceptUniStream with MaxIncomingUniStreams %d; len(c.streams) = %d",
			n, c.cfg.MaxIncomingUniStreams, len(c.streams))
	}
	// Accepting the reset streams gives their credit back.
	before := c.maxIncomingUni
	for len(c.acceptQ) > 0 {
		if _, err := c.AcceptUniStream(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if c.maxIncomingUni <= before {
		t.Errorf("maxIncomingUni = %d after accepting every stream, was %d", c.maxIncomingUni, before)
	}
}
