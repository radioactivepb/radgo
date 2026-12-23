package mdns

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// unicastResponder starts a responder at 192.168.1.10 on n with six
// services whose PTR answer is about 8 KB, and waits for the
// announcements to pass. prefixes are the link's prefixes it sees.
func unicastResponder(t *testing.T, n *dnssdNet, prefixes ...netip.Prefix) *Responder {
	t.Helper()
	pc := n.join("192.168.1.10")
	pc.prefixes = prefixes
	r, err := NewResponderWith(&Options{PacketConn: pc})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	txt := []string{strings.Repeat("a", 255), strings.Repeat("b", 255), strings.Repeat("c", 255), strings.Repeat("d", 255), strings.Repeat("e", 255)}
	for _, name := range []string{"one", "two", "three", "four", "five", "six"} {
		if _, err := r.RegisterService(dnssdCtx(t, 10*time.Second), Service{Instance: name, Service: "_x._tcp", Host: "h.local", Port: 1, Text: txt, Addrs: []netip.Addr{netip.MustParseAddr("192.168.1.10")}}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(1500 * time.Millisecond) // let the announcements pass
	return r
}

// unicastAsk sends a PTR query for _x._tcp.local from c to the
// responder and returns the packets c gets within wait.
func unicastAsk(t *testing.T, c *dnssdConn, qu bool, wait time.Duration) []dnssdPkt {
	t.Helper()
	for len(c.in) > 0 {
		<-c.in
	}
	q := buildMessage(0x1234, false, []question{{name: "_x._tcp.local", qtype: typePTR, qu: qu}})
	c.WriteTo(q, &net.UDPAddr{IP: net.ParseIP("192.168.1.10"), Port: Port})
	var got []dnssdPkt
	deadline := time.After(wait)
	for {
		select {
		case p := <-c.in:
			if p.from.Port == Port && p.from.IP.Equal(net.ParseIP("192.168.1.10")) {
				got = append(got, p)
			}
		case <-deadline:
			return got
		}
	}
}

// TestResponderOffLinkUnicast is #555: a QU or legacy query from a
// source that is not on the local link gets no unicast reply (RFC 6762
// 11). A QU query is answered by multicast; a legacy one is dropped.
func TestResponderOffLinkUnicast(t *testing.T) {
	n := &dnssdNet{}
	unicastResponder(t, n, netip.MustParsePrefix("192.168.1.0/24"))
	off := n.join("203.0.113.7")
	defer off.Close()
	for _, p := range unicastAsk(t, off, true, time.Second) {
		if !p.mcast {
			t.Fatalf("off-link QU query got a %d-byte unicast reply", len(p.b))
		}
	}
	offLegacy := n.joinPort("203.0.113.7", 40000)
	defer offLegacy.Close()
	for _, p := range unicastAsk(t, offLegacy, false, time.Second) {
		if !p.mcast {
			t.Fatalf("off-link legacy query got a %d-byte unicast reply", len(p.b))
		}
	}
}

// TestResponderOnLinkUnicast checks that sources on the link still get
// unicast replies: in a prefix of the link, link-local or loopback. A
// legacy reply fits 512 bytes (TC set when cut), repeats the question
// and the ID, and has TTLs of at most 10 s (RFC 6762 6.7); a QU reply is
// split into packets that fit a 1500-byte MTU.
func TestResponderOnLinkUnicast(t *testing.T) {
	n := &dnssdNet{}
	unicastResponder(t, n, netip.MustParsePrefix("192.168.1.0/24"))
	for _, ip := range []string{"192.168.1.20", "169.254.3.4", "fe80::1", "127.0.0.1"} {
		c := n.join(ip)
		got := unicastAsk(t, c, true, 500*time.Millisecond)
		uni := 0
		for _, p := range got {
			if !p.mcast {
				uni++
				if len(p.b) > maxPacket {
					t.Errorf("%s: QU reply packet of %d bytes", ip, len(p.b))
				}
			}
		}
		if uni == 0 {
			t.Errorf("%s: no unicast reply to a QU query", ip)
		}
		c.Close()

		c = n.joinPort(ip, 40000)
		got = unicastAsk(t, c, false, 500*time.Millisecond)
		if len(got) != 1 || got[0].mcast {
			t.Fatalf("%s: legacy query: %d packets", ip, len(got))
		}
		b := got[0].b
		m, err := parse(b)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > 512 || b[2]&0x02 == 0 || m.id != 0x1234 || binary.BigEndian.Uint16(b[4:]) != 1 || len(m.answers) == 0 {
			t.Errorf("%s: legacy reply: %d bytes, flags %#x, id %#x, %d questions, %d records", ip, len(b), b[2], m.id, binary.BigEndian.Uint16(b[4:]), len(m.answers))
		}
		for _, a := range m.answers {
			if a.ttl > 10 {
				t.Errorf("%s: legacy reply TTL %d", ip, a.ttl)
			}
		}
		c.Close()
	}
}

// TestResponderUnknownLink checks Options.PacketConn with no known
// prefix (the local address is not one of the host's): only link-local
// and loopback sources get unicast.
func TestResponderUnknownLink(t *testing.T) {
	n := &dnssdNet{}
	unicastResponder(t, n)
	same := n.join("192.168.1.20")
	defer same.Close()
	for _, p := range unicastAsk(t, same, true, 500*time.Millisecond) {
		if !p.mcast {
			t.Fatal("unicast reply with no known prefix")
		}
	}
	ll := n.join("fe80::2")
	defer ll.Close()
	uni := false
	for _, p := range unicastAsk(t, ll, true, 500*time.Millisecond) {
		uni = uni || !p.mcast
	}
	if !uni {
		t.Error("no unicast reply to a link-local source")
	}
}
