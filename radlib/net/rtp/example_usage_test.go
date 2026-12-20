package rtp_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/rtp"
)

// RTXEncode wraps a lost packet in an RFC 4588 retransmission packet on
// its own SSRC and payload type; RTXDecode recovers the original.
func ExampleRTXEncode() {
	orig := &rtp.Packet{
		Header:  rtp.Header{PayloadType: 96, SequenceNumber: 1000, SSRC: 0x1234},
		Payload: []byte("frame"),
	}
	rtx := rtp.RTXEncode(orig, 0x5678, 97, 7)
	fmt.Println(rtx.PayloadType, rtx.SequenceNumber)

	back, err := rtp.RTXDecode(rtx, 0x1234, 96)
	fmt.Println(back.SequenceNumber, string(back.Payload), err)
	// Output:
	// 97 7
	// 1000 frame <nil>
}
