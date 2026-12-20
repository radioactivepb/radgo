package rtp_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/net/rtp"
)

// Packetize a VP8 frame, deliver the packets out of order, and rebuild the
// frame on the receiving side.
func Example() {
	frame := make([]byte, 3000) // an encoded VP8 frame from the codec
	p := rtp.NewPacketizer(1200, 96, 0x1234abcd, &rtp.VP8Payloader{}, 90000)
	pkts := p.Packetize(frame, 3000) // 3000 ticks = 1/30 s at 90 kHz

	sb := rtp.NewSampleBuilder(&rtp.VP8Depacketizer{}, 90000, 200*time.Millisecond)
	for i := len(pkts) - 1; i >= 0; i-- {
		var in rtp.Packet
		in.Unmarshal(pkts[i].Marshal()) // as received from the network
		sb.Push(&in)
	}
	s := sb.Pop()
	fmt.Println(len(pkts), "packets ->", len(s.Data), "bytes")
	// Output: 3 packets -> 3000 bytes
}
