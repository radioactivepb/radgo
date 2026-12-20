package dnsmsg

import (
	"encoding/binary"
	"testing"
)

// A padBlock that would push the query past 65535 bytes is rejected instead
// of wrapping the OPT RDLEN (#234); the largest block that fits still works.
func TestQueryEDNSLargePadBlock(t *testing.T) {
	for _, pb := range []int{65536, 70000, 1 << 20} {
		if q, err := QueryEDNS(1, "example.com", TypeA, 4096, pb); err == nil {
			t.Errorf("padBlock %d: got a %d-byte query, want an error", pb, len(q))
		}
	}
	for _, pb := range []int{128, 468, 65532, 65535} {
		q, err := QueryEDNS(1, "example.com", TypeA, 4096, pb)
		if err != nil {
			t.Fatalf("padBlock %d: %v", pb, err)
		}
		if len(q)%pb != 0 {
			t.Errorf("padBlock %d: length %d", pb, len(q))
		}
		// The OPT RR follows the question: root(1) type(2) class(2) ttl(4)
		// rdlen(2), then RDATA running to the end of the message.
		plain, _ := Query(1, "example.com", TypeA)
		off := len(plain)
		if got, want := int(binary.BigEndian.Uint16(q[off+9:])), len(q)-(off+11); got != want {
			t.Errorf("padBlock %d: OPT RDLEN %d, RDATA is %d bytes", pb, got, want)
		}
	}
}
