package rtcp_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/rtcp"
)

// A receiver tracks a stream, requests lost packets and reports reception
// quality; the sender parses the compound packet.
func Example() {
	stats := rtcp.NewReceiverStats(0xabcd, 90000)
	var nack rtcp.NACKGenerator
	now := time.Now()
	for _, seq := range []uint16{100, 101, 103, 104} { // 102 was lost
		stats.Received(seq, uint32(seq)*3000, now)
		nack.Received(seq)
	}
	report, _ := stats.Report(now)
	b, _ := rtcp.Marshal(
		&rtcp.ReceiverReport{SSRC: 1, Reports: []rtcp.ReceptionReport{report}},
		rtcp.NewNACK(1, 0xabcd, nack.Missing(now)),
	)

	pkts, _ := rtcp.Unmarshal(b)
	for _, p := range pkts {
		switch p := p.(type) {
		case *rtcp.ReceiverReport:
			fmt.Println("lost so far:", p.Reports[0].TotalLost)
		case *rtcp.TransportLayerNACK:
			fmt.Println("retransmit:", p.Sequences())
		}
	}
	// Output:
	// lost so far: 1
	// retransmit: [102]
}
