package rtcp_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/rtcp"
)

// A RetransmitBuffer keeps the most recent packets so that a NACK can be
// answered; older packets are dropped.
func ExampleNewRetransmitBuffer() {
	buf := rtcp.NewRetransmitBuffer(4)
	for seq := uint16(1); seq <= 5; seq++ {
		buf.Add(seq, []byte{byte(seq)})
	}
	if _, ok := buf.Get(1); !ok {
		fmt.Println("1 dropped")
	}
	pkt, ok := buf.Get(5)
	fmt.Println(pkt, ok)
	// Output:
	// 1 dropped
	// [5] true
}
