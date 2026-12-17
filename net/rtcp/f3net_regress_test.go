package rtcp

import (
	"testing"
	"time"
)

// Regression test for #362; the text below describes the bug it caught.
// A remote sender picks the transport-wide sequence numbers. With gaps just
// under 2^15 between packets, Feedback reports every number in every gap as
// "not received": 50 packets become thousands of feedback packets.
func TestTWCCFeedbackGapBounded(t *testing.T) {
	r := NewTWCCRecorder(1, 2)
	now := time.Unix(1700000000, 0)
	const n = 50
	for i := 0; i < n; i++ {
		r.Record(uint16(i*30000), now.Add(time.Duration(i)*time.Millisecond))
	}
	fbs := r.Feedback()
	entries := 0
	for _, fb := range fbs {
		entries += len(fb.Packets)
	}
	if len(fbs) > n {
		t.Fatalf("%d received packets produced %d feedback packets with %d status entries", n, len(fbs), entries)
	}
}
