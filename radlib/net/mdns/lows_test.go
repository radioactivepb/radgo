package mdns

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"

	"net/netip"
)

// TestBuildPackets checks that messages fit a 1500-byte MTU (frev-D LOW
// 5): records are spread over several messages, a query's known answers
// with TC set on all but the last (RFC 6762 7.2), and a record too long
// for one packet goes alone.
func TestBuildPackets(t *testing.T) {
	var recs []rr
	for i := 0; i < 40; i++ {
		recs = append(recs, rr{name: "_x._tcp.local", rtype: typePTR, ttl: 120, rdata: appendName(nil, strings.Repeat("i", 60)+string(rune('a'+i%26))+"._x._tcp.local")})
	}
	big := rr{name: "big._x._tcp.local", rtype: typeTXT, ttl: 120, rdata: txtData([]string{strings.Repeat("a", 255), strings.Repeat("b", 255), strings.Repeat("c", 255), strings.Repeat("d", 255), strings.Repeat("e", 255), strings.Repeat("f", 255), strings.Repeat("g", 255)})}
	for _, response := range []bool{false, true} {
		var qs []question
		if !response {
			qs = []question{{name: "_x._tcp.local", qtype: typePTR}}
		}
		ps := buildPackets(0, response, qs, append(slices.Clone(recs), big))
		if len(ps) < 3 {
			t.Fatalf("response %v: %d packets", response, len(ps))
		}
		total := 0
		for i, b := range ps {
			m, err := parse(b)
			if err != nil {
				t.Fatal(err)
			}
			total += len(m.answers)
			if len(b) > maxPacket && len(m.answers) != 1 {
				t.Errorf("packet %d: %d bytes with %d records", i, len(b), len(m.answers))
			}
			wantQ := 0
			if i == 0 {
				wantQ = len(qs)
			}
			if got := int(binary.BigEndian.Uint16(b[4:])); got != wantQ {
				t.Errorf("packet %d: %d questions", i, got)
			}
			tc := b[2]&flagTC != 0
			if tc != (!response && i < len(ps)-1) {
				t.Errorf("response %v packet %d of %d: TC %v", response, i, len(ps), tc)
			}
		}
		if total != len(recs)+1 {
			t.Errorf("response %v: %d records, want %d", response, total, len(recs)+1)
		}
	}
	if ps := buildPackets(0, false, []question{{name: "a.local", qtype: typeA}}); len(ps) != 1 || ps[0][2]&flagTC != 0 {
		t.Errorf("question only: %d packets", len(ps))
	}
}

// TestDNSSDRegisterTakesHost checks that Register on a host name a
// service published hands the name to the caller (hunt-lib LOW 1):
// unregistering the service leaves it.
func TestDNSSDRegisterTakesHost(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	svc, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "a", Service: "_x._tcp", Host: "h.local", Port: 1, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}})
	if err != nil {
		t.Fatal(err)
	}
	mine := netip.MustParseAddr("192.0.2.7")
	r.Register("h.local", mine)
	if err := r.UnregisterService(svc); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	got := r.names["h.local"]
	r.mu.Unlock()
	if !slices.Equal(got, []netip.Addr{mine}) {
		t.Fatalf("h.local after UnregisterService: %v", got)
	}
}

// TestDNSSDSharedHostFreshAddrs checks that a service sharing a host
// returns the addresses published when it is published, not the ones
// it saw when it started (hunt-lib LOW 2).
func TestDNSSDSharedHostFreshAddrs(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	a, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "a", Service: "_x._tcp", Host: "h.local", Port: 1, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}})
	if err != nil {
		t.Fatal(err)
	}
	newer := netip.MustParseAddr("192.0.2.9")
	go func() {
		time.Sleep(100 * time.Millisecond) // b is probing its name
		r.UnregisterService(a)
		r.Register("h.local", newer)
	}()
	b, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "b", Service: "_x._tcp", Host: "h.local", Port: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Addrs, []netip.Addr{newer}) {
		t.Fatalf("b.Addrs = %v, want %v", b.Addrs, newer)
	}
}

// TestDNSSDNameChecks checks that a host or service name that cannot be
// written as given is refused (frev-D LOW 3).
func TestDNSSDNameChecks(t *testing.T) {
	r := &Responder{names: map[string][]netip.Addr{}, services: map[string]*regService{}, probes: map[string]*probe{}}
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	for name, svc := range map[string]Service{
		"long host label": {Instance: "i", Service: "_x._tcp", Host: strings.Repeat("h", 64) + ".local", Addrs: addrs},
		"long host":       {Instance: "i", Service: "_x._tcp", Host: strings.Repeat(strings.Repeat("h", 60)+".", 5) + "local", Addrs: addrs},
		"long domain":     {Instance: "i", Service: "_x._tcp", Domain: strings.Repeat(strings.Repeat("d", 60)+".", 4) + "example", Host: "h.local", Addrs: addrs},
		"long label":      {Instance: "i", Service: "_x._tcp", Domain: strings.Repeat("d", 64) + ".example", Host: "h.local", Addrs: addrs},
	} {
		if _, err := r.prepare(svc); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := r.prepare(Service{Instance: strings.Repeat("i", 63), Service: "_x._tcp", Host: strings.Repeat("h", 63) + ".local", Addrs: addrs}); err != nil {
		t.Errorf("63-byte labels: %v", err)
	}
}

// TestLinkCheck checks the on-link test of unicast replies (#555) on the
// host's own interfaces.
func TestLinkCheck(t *testing.T) {
	l := newLinkCheck(nil, nil)
	for _, p := range interfacePrefixes(nil) {
		if !l.onLink(p.Addr()) {
			t.Errorf("own address %v not on link", p.Addr())
		}
	}
	for a, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "169.254.9.9": true, "fe80::9%eth0": true,
		"::ffff:169.254.1.1": true, "0.0.0.0": false, "224.0.0.251": false,
	} {
		if got := l.onLink(netip.MustParseAddr(a)); got != want {
			t.Errorf("onLink(%s) = %v", a, got)
		}
	}
	if l.onLink(netip.Addr{}) {
		t.Error("zero address on link")
	}
	fixed := &linkCheck{prefixes: func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.1.2.3/16")} }}
	if !fixed.onLink(netip.MustParseAddr("10.1.200.1")) || fixed.onLink(netip.MustParseAddr("10.2.0.1")) {
		t.Error("prefix check")
	}
}
