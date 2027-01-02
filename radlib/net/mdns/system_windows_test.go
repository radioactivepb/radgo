package mdns

import (
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// An address record that is too short is left out, not read past its end.
func TestShortAddressRecord(t *testing.T) {
	name := win32.UTF16Ptr("h.local")
	for _, c := range []struct {
		rtype, size uint16
		ok          bool
	}{{typeA, 4, true}, {typeA, 3, false}, {typeA, 0, false}, {typeAAAA, 16, true}, {typeAAAA, 4, false}} {
		var b struct {
			r    dnsRecord
			data [16]byte
		}
		b.r = dnsRecord{name: name, rtype: c.rtype, dataLen: c.size, ttl: 120}
		rec, ok := (*dnsRecord)(unsafe.Pointer(&b)).record("_a._tcp.local")
		if ok != c.ok || ok && len(rec.data) != int(c.size) {
			t.Errorf("type %d of %d bytes: %v, %d bytes", c.rtype, c.size, ok, len(rec.data))
		}
	}
}
