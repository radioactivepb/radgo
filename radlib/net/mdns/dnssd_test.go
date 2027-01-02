package mdns

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// dnssdNet is an in-memory link: a datagram written to a multicast
// address reaches every member (the sender too, as with multicast
// loopback); one written to a unicast address reaches that member. Nothing
// touches a real socket.
type dnssdNet struct {
	mu    sync.Mutex
	conns []*dnssdConn
	// drop, when set, is called for each datagram and drops it on true.
	drop func(b []byte) bool
}

type dnssdPkt struct {
	b     []byte
	from  *net.UDPAddr
	mcast bool // sent to the group, not to this member
}

type dnssdConn struct {
	n    *dnssdNet
	addr *net.UDPAddr
	// prefixes, when set, are the local link's prefixes the Responder
	// sees for this conn (linkPrefixer).
	prefixes []netip.Prefix
	in       chan dnssdPkt
	closed   chan struct{}
	once     sync.Once
}

func (n *dnssdNet) join(ip string) *dnssdConn { return n.joinPort(ip, Port) }

func (n *dnssdNet) joinPort(ip string, port int) *dnssdConn {
	c := &dnssdConn{n: n, addr: &net.UDPAddr{IP: net.ParseIP(ip), Port: port}, in: make(chan dnssdPkt, 256), closed: make(chan struct{})}
	n.mu.Lock()
	n.conns = append(n.conns, c)
	n.mu.Unlock()
	return c
}

func (c *dnssdConn) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case p := <-c.in:
		return copy(b, p.b), p.from, nil
	case <-c.closed:
		return 0, nil, net.ErrClosed
	}
}

func (c *dnssdConn) WriteTo(b []byte, to net.Addr) (int, error) {
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	ua := to.(*net.UDPAddr)
	c.n.mu.Lock()
	drop := c.n.drop
	conns := slices.Clone(c.n.conns)
	c.n.mu.Unlock()
	if drop != nil && drop(b) {
		return len(b), nil
	}
	for _, d := range conns {
		if ua.IP.IsMulticast() || (ua.IP.Equal(d.addr.IP) && ua.Port == d.addr.Port) {
			select {
			case d.in <- dnssdPkt{append([]byte(nil), b...), c.addr, ua.IP.IsMulticast()}:
			default: // full: lost, as UDP would
			}
		}
	}
	return len(b), nil
}

func (c *dnssdConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (c *dnssdConn) LocalAddr() net.Addr              { return c.addr }
func (c *dnssdConn) linkPrefixes() []netip.Prefix     { return c.prefixes }
func (c *dnssdConn) SetDeadline(time.Time) error      { return nil }
func (c *dnssdConn) SetReadDeadline(time.Time) error  { return nil }
func (c *dnssdConn) SetWriteDeadline(time.Time) error { return nil }
func (n *dnssdNet) opts(ip string) *Options           { return &Options{PacketConn: n.join(ip)} }
func dnssdCtx(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(d, 4*d))
	t.Cleanup(cancel)
	return ctx
}

func dnssdResponder(t *testing.T, n *dnssdNet, ip string) *Responder {
	t.Helper()
	r, err := NewResponder(n.opts(ip))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func dnssdNext(t *testing.T, ch <-chan BrowseEvent, d time.Duration) BrowseEvent {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("browse channel closed")
		}
		return ev
	case <-time.After(testutil.ScaleMax(d, 4*d)):
		t.Fatal("no browse event")
	}
	return BrowseEvent{}
}

func TestDNSSDRegisterBrowseResolve(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	want := Service{
		Instance: "Josh's Notes.v2", Service: "_notes._tcp", Host: "laptop.local", Port: 8080,
		Text:  []string{"v=1", "id=abc"},
		Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("fe80::1")},
	}
	got, err := r.RegisterService(dnssdCtx(t, 5*time.Second), want)
	if err != nil {
		t.Fatal(err)
	}
	if got.Instance != want.Instance || got.Domain != "local" {
		t.Fatalf("registered %+v", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Browse(ctx, "_NOTES._tcp.local.", n.opts("192.0.2.2"))
	if err != nil {
		t.Fatal(err)
	}
	ev := dnssdNext(t, ch, 3*time.Second)
	if ev != (BrowseEvent{Instance: want.Instance, Service: "_NOTES._tcp", Domain: "local"}) {
		t.Fatalf("event %+v", ev)
	}

	res, err := ResolveService(dnssdCtx(t, 3*time.Second), ev.Instance, "_notes._tcp", n.opts("192.0.2.3"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Host != "laptop.local" || res.Port != 8080 || !slices.Equal(res.Text, want.Text) || len(res.Addrs) != 2 {
		t.Fatalf("resolved %+v", res)
	}

	if err := r.UnregisterService(got); err != nil {
		t.Fatal(err)
	}
	ev = dnssdNext(t, ch, 3*time.Second)
	if !ev.Removed || ev.Instance != want.Instance {
		t.Fatalf("event %+v", ev)
	}
	if err := r.UnregisterService(got); err == nil {
		t.Fatal("second unregister worked")
	}
	cancel()
	for range ch {
	}
}

func TestDNSSDConflictRenames(t *testing.T) {
	n := &dnssdNet{}
	a := dnssdResponder(t, n, "192.0.2.1")
	b := dnssdResponder(t, n, "192.0.2.2")
	svc := Service{Instance: "Printer", Service: "_ipp._tcp", Host: "a.local", Port: 631, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}}
	ga, err := a.RegisterService(dnssdCtx(t, 5*time.Second), svc)
	if err != nil {
		t.Fatal(err)
	}
	svc.Host, svc.Addrs = "b.local", []netip.Addr{netip.MustParseAddr("192.0.2.2")}
	gb, err := b.RegisterService(dnssdCtx(t, 5*time.Second), svc)
	if err != nil {
		t.Fatal(err)
	}
	if ga.Instance != "Printer" || gb.Instance != "Printer (2)" {
		t.Fatalf("names %q %q", ga.Instance, gb.Instance)
	}
	// The same responder never registers one name twice.
	svc.Host = "a.local"
	gc, err := a.RegisterService(dnssdCtx(t, 5*time.Second), svc)
	if err != nil || gc.Instance != "Printer (3)" {
		t.Fatalf("%q %v", gc.Instance, err)
	}
}

func TestDNSSDSimultaneousProbe(t *testing.T) {
	n := &dnssdNet{}
	rs := []*Responder{dnssdResponder(t, n, "192.0.2.1"), dnssdResponder(t, n, "192.0.2.2")}
	names := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, r := range rs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := r.RegisterService(dnssdCtx(t, 8*time.Second), Service{
				Instance: "Same", Service: "_x._udp", Host: "h" + string(rune('a'+i)) + ".local", Port: uint16(1000 + i),
				Addrs: []netip.Addr{netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)})},
			})
			names[i], errs[i] = s.Instance, err
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	slices.Sort(names)
	if names[0] != "Same" || names[1] != "Same (2)" {
		t.Fatalf("names %q", names)
	}
}

func TestDNSSDCloseSaysGoodbye(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Browse(ctx, "_x._tcp", n.opts("192.0.2.2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "one", Service: "_x._tcp", Host: "h.local", Port: 1, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}}); err != nil {
		t.Fatal(err)
	}
	if ev := dnssdNext(t, ch, 3*time.Second); ev.Removed {
		t.Fatalf("%+v", ev)
	}
	r.Close()
	if ev := dnssdNext(t, ch, 3*time.Second); !ev.Removed || ev.Instance != "one" {
		t.Fatalf("%+v", ev)
	}
}

func TestDNSSDMetaQueryAndKnownAnswers(t *testing.T) {
	r := &Responder{names: map[string][]netip.Addr{}, services: map[string]*regService{}, probes: map[string]*probe{}}
	s, err := r.prepare(Service{Instance: "i", Service: "_a._tcp", Host: "h.local", Port: 9, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.9")}})
	if err != nil {
		t.Fatal(err)
	}
	r.names[s.hostKey] = s.svc.Addrs
	r.services[asciiLower(s.full)] = s

	m, err := parse(r.answer(0, []question{{name: "_services._dns-sd._udp.local", qtype: typePTR}}, nil))
	if err != nil || len(m.answers) != 1 || m.answers[0].target != "_a._tcp.local" {
		t.Fatalf("meta %+v %v", m, err)
	}
	m, err = parse(r.answer(0, []question{{name: "_a._tcp.local", qtype: typePTR}}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var types []uint16
	for _, a := range m.answers {
		types = append(types, a.rtype)
	}
	if !slices.Equal(types, []uint16{typePTR, typeSRV, typeTXT, typeA}) {
		t.Fatalf("types %v", types)
	}
	known := []record{{name: "_a._tcp.local", rtype: typePTR, ttl: serviceTTL, target: "i._a._tcp.local"}}
	if b := r.answer(0, []question{{name: "_a._tcp.local", qtype: typePTR}}, known); b != nil {
		t.Fatal("known answer not suppressed")
	}
	known[0].ttl = serviceTTL/2 - 1
	if b := r.answer(0, []question{{name: "_a._tcp.local", qtype: typePTR}}, known); b == nil {
		t.Fatal("stale known answer suppressed the answer")
	}
}

// dnssdPTR builds a response with one PTR record per instance.
func dnssdPTR(svcType string, ttlv uint32, instances ...string) []byte {
	var recs []rr
	for _, in := range instances {
		recs = append(recs, rr{name: svcType, rtype: typePTR, ttl: ttlv, rdata: appendName(nil, escapeLabel(in)+"."+svcType)})
	}
	return buildMessage(0, true, nil, recs)
}

func TestDNSSDBrowseExpiryAndHostile(t *testing.T) {
	n := &dnssdNet{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Browse(ctx, "_x._tcp", n.opts("192.0.2.2"))
	if err != nil {
		t.Fatal(err)
	}
	evil := n.join("192.0.2.66")
	send := func(b []byte) { evil.WriteTo(b, net.UDPAddrFromAddrPort(GroupIPv4)) }
	// Garbage, a wrong type, a nested name and an empty label are ignored.
	send([]byte("\x00\x00\x84\x00\x00\x00\x00\x01garbage"))
	send(dnssdPTR("_y._tcp.local", 120, "other"))
	send(buildMessage(0, true, nil, []rr{{name: "_x._tcp.local", rtype: typePTR, ttl: 120, rdata: appendName(nil, "a.b._x._tcp.local")}}))
	send(buildMessage(0, true, nil, []rr{{name: "_x._tcp.local", rtype: typePTR, ttl: 120, rdata: appendName(nil, "_x._tcp.example")}}))
	send(dnssdPTR("_x._tcp.local", 1, "short.lived"))
	ev := dnssdNext(t, ch, 2*time.Second)
	if ev.Instance != "short.lived" || ev.Removed {
		t.Fatalf("%+v", ev)
	}
	ev = dnssdNext(t, ch, 3*time.Second)
	if ev.Instance != "short.lived" || !ev.Removed {
		t.Fatalf("%+v", ev)
	}

	// A flood is capped at MaxBrowseInstances.
	for i := 0; i < MaxBrowseInstances+200; i += 100 {
		var names []string
		for j := i; j < i+100; j++ {
			names = append(names, "flood-"+strings.Repeat("x", j%7)+"-"+strconv.Itoa(j))
		}
		send(dnssdPTR("_x._tcp.local", 120, names...))
		time.Sleep(time.Millisecond)
	}
	count := 0
	deadline := time.After(testutil.ScaleMax(2*time.Second, 8*time.Second))
loop:
	for {
		select {
		case <-ch:
			count++
		case <-deadline:
			break loop
		}
	}
	if count != MaxBrowseInstances {
		t.Fatalf("%d instances, want %d", count, MaxBrowseInstances)
	}
}

func TestDNSSDValidation(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	ctx := context.Background()
	bad := []Service{
		{Instance: "", Service: "_a._tcp", Host: "h.local", Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}},
		{Instance: strings.Repeat("x", 64), Service: "_a._tcp", Host: "h.local", Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}},
		{Instance: "i", Service: "a._tcp", Host: "h.local", Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}},
		{Instance: "i", Service: "_a._sctp", Host: "h.local", Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}},
		{Instance: "i", Service: "_a._tcp", Host: "h.local", Text: []string{strings.Repeat("t", 256)}, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}},
	}
	for _, s := range bad {
		if _, err := r.RegisterService(ctx, s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	if _, err := Browse(ctx, "_toolongservicename._tcp", n.opts("192.0.2.5")); err == nil {
		t.Error("long service type accepted")
	}
	if _, err := ResolveService(ctx, "i", "_a._tcp", &Options{Network: "ip4", PacketConn: n.join("192.0.2.6")}); err == nil {
		t.Error("bad Network accepted")
	}
	if got := instanceName(strings.Repeat("é", 31)+"x", 12); len(got) > 63 || !strings.HasSuffix(got, " (12)") {
		t.Errorf("instanceName %q", got)
	}
}

func TestDNSSDResolveNotFound(t *testing.T) {
	n := &dnssdNet{}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := ResolveService(ctx, "nobody", "_a._tcp", n.opts("192.0.2.3")); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := ResolveService(ctx2, "nobody", "_a._tcp", n.opts("192.0.2.4")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Answers that live for a second don't make Browse ask more than once a second.
func TestBrowseShortTTL(t *testing.T) {
	n := &dnssdNet{}
	queries := make(chan question, 4096)
	n.drop = func(p []byte) bool {
		if m, err := parse(p); err == nil && len(m.questions) > 0 { // one of a split query
			queries <- m.questions[0]
		}
		return true
	}
	b := browser{svcType: "_a._tcp", domain: "local", typeName: "_a._tcp.local", entries: map[string]*browseEntry{}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out := make(chan BrowseEvent, 16)
	go func() {
		for range out {
		}
	}()
	pkts := make(chan *message, 256)
	go func() {
		for i := 0; ctx.Err() == nil; i++ {
			select {
			case pkts <- &message{response: true, answers: []record{{name: "_a._tcp.local", rtype: typePTR, class: classIN, ttl: 1, target: "a" + strconv.Itoa(i%200) + "._a._tcp.local"}}}:
			case <-ctx.Done():
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	start := time.Now()
	b.run(ctx, []conn{{pc: n.join("10.0.0.1")}}, pkts, out)
	// One at the start and one for each full second.
	if got, most := len(queries), int(time.Since(start)/time.Second)+1; got < 2 || got > most {
		t.Errorf("asked %d times in %v, want 2 to %d", got, time.Since(start), most)
	}
}

func TestDNSSDNameEscaping(t *testing.T) {
	for _, l := range []string{"plain", "a.b", `back\slash`, "ünï cödé"} {
		name := escapeLabel(l) + "._a._tcp.local"
		b := appendName(nil, name)
		got, _, err := readName(b, 0)
		if err != nil || got != name || splitName(got)[0] != l {
			t.Errorf("%q: %q %v", l, got, err)
		}
	}
}

func FuzzDNSSDParse(f *testing.F) {
	f.Add(dnssdPTR("_x._tcp.local", 120, "a.b"))
	f.Add(buildMessage(0, true, nil, []rr{{name: "i._x._tcp.local", rtype: typeSRV, ttl: 1, rdata: srvData("h.local", 80)}, {name: "i._x._tcp.local", rtype: typeTXT, ttl: 1, rdata: txtData([]string{"a=b", ""})}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := parse(b)
		if err != nil {
			return
		}
		for _, r := range m.answers {
			if len(r.txt) > maxTXT {
				t.Fatal("too many TXT strings")
			}
			canonicalRData(r)
		}
	})
}

func TestDNSSDHostOwnedElsewhere(t *testing.T) {
	n := &dnssdNet{}
	// Another responder (Avahi, say) already answers for laptop.local.
	other := dnssdResponder(t, n, "192.0.2.50")
	theirs := netip.MustParseAddr("192.0.2.50")
	other.Register("laptop.local", theirs)
	r := dnssdResponder(t, n, "192.0.2.1")
	got, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{
		Instance: "Notes", Service: "_notes._tcp", Host: "laptop.local", Port: 8080,
		Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Addrs, []netip.Addr{theirs}) {
		t.Errorf("Addrs %v, want the other responder's", got.Addrs)
	}
	r.mu.Lock()
	_, published := r.names["laptop.local"]
	s := r.services[asciiLower("Notes._notes._tcp.local")]
	r.mu.Unlock()
	if published || s == nil || s.ownHost {
		t.Fatalf("published %v, service %v", published, s)
	}
	// Answers for the service carry no address records of ours.
	m, err := parse(r.answer(0, []question{{name: "_notes._tcp.local", qtype: typePTR}}, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range m.answers {
		if a.rtype == typeA || a.rtype == typeAAAA {
			t.Errorf("address record %v", a)
		}
	}
	res, err := ResolveService(dnssdCtx(t, 3*time.Second), "Notes", "_notes._tcp", n.opts("192.0.2.3"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Host != "laptop.local" || !slices.Equal(res.Addrs, []netip.Addr{theirs}) {
		t.Fatalf("resolved %+v", res)
	}
}

func TestDNSSDHostProbedFree(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	mine := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	got, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "Notes", Service: "_notes._tcp", Host: "free.local", Port: 1, Addrs: mine})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	addrs := r.names["free.local"]
	r.mu.Unlock()
	if !slices.Equal(got.Addrs, mine) || !slices.Equal(addrs, mine) {
		t.Fatalf("returned %v, published %v", got.Addrs, addrs)
	}
}

func TestDNSSDCompareProbe(t *testing.T) {
	srv := func(port uint16) rr { return rr{name: "x", rtype: typeSRV, rdata: srvData("h.local", port)} }
	rec := func(x rr) record {
		m, err := parse(buildMessage(0, true, nil, []rr{x}))
		if err != nil || len(m.answers) != 1 {
			t.Fatal(err)
		}
		return m.answers[0]
	}
	a4 := func(b byte) rr { return rr{name: "x", rtype: typeA, rdata: []byte{192, 0, 2, b}} }
	for _, c := range []struct {
		name   string
		ours   []rr
		theirs []rr
		want   int // sign
	}{
		{"equal", []rr{srv(1)}, []rr{srv(1)}, 0},
		{"lesser rdata", []rr{srv(1)}, []rr{srv(2)}, -1},
		{"greater rdata", []rr{srv(2)}, []rr{srv(1)}, 1},
		{"lesser type", []rr{a4(9)}, []rr{srv(1)}, -1}, // A (1) < SRV (33)
		{"sorted before comparing", []rr{a4(2), a4(1)}, []rr{a4(1), a4(3)}, -1},
		{"runs out first", []rr{a4(1)}, []rr{a4(1), a4(2)}, -1},
		{"longer", []rr{a4(1), a4(2)}, []rr{a4(1)}, 1},
	} {
		var theirs []record
		for _, x := range c.theirs {
			theirs = append(theirs, rec(x))
		}
		got := compareProbe(c.ours, theirs)
		if (got < 0) != (c.want < 0) || (got > 0) != (c.want > 0) {
			t.Errorf("%s: %d, want sign %d", c.name, got, c.want)
		}
	}
}

func TestDNSSDBrowseRefreshPoints(t *testing.T) {
	t0 := time.Unix(1000, 0)
	e := &browseEntry{ttl: 100, got: t0}
	for _, c := range []struct {
		at   time.Duration
		want bool
	}{
		{79 * time.Second, false},
		{80 * time.Second, true},
		{84 * time.Second, false},
		{85 * time.Second, true},
		{90 * time.Second, true},
		{95 * time.Second, true},
		{99 * time.Second, false}, // four sent: no more
	} {
		if got := e.refreshDue(t0.Add(c.at)); got != c.want {
			t.Errorf("at %v: %v", c.at, got)
		}
	}
	// With 2% jitter the points are 82, 87, 92 and 97%. After a stall
	// past two of them, one query, then none until the next point.
	e = &browseEntry{ttl: 100, got: t0, jitter: 20}
	if !e.refreshDue(t0.Add(91*time.Second)) || e.sent != 2 || e.refreshDue(t0.Add(91500*time.Millisecond)) || !e.refreshDue(t0.Add(92*time.Second)) {
		t.Errorf("stall: sent %d", e.sent)
	}
	if (&browseEntry{ttl: 0, got: t0}).refreshDue(t0.Add(time.Hour)) {
		t.Error("goodbye entry refreshed")
	}
}

// TestDNSSDHostProbeConcurrent registers two services for the same new
// host at once (#545): the first owns the host probe and the second
// reuses its result, so the host is published once, by this responder,
// and stays published until the last of the two is unregistered.
func TestDNSSDHostProbeConcurrent(t *testing.T) {
	n := &dnssdNet{}
	var hostProbes atomic.Int32
	n.drop = func(b []byte) bool {
		if m, err := parse(b); err == nil && !m.response {
			for _, q := range m.questions {
				if asciiLower(q.name) == "shared.local" {
					hostProbes.Add(1)
				}
			}
		}
		return false
	}
	r := dnssdResponder(t, n, "192.0.2.1")
	mine := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	var wg sync.WaitGroup
	got := make([]Service, 2)
	errs := make([]error, 2)
	for i, inst := range []string{"One", "Two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = r.RegisterService(dnssdCtx(t, 5*time.Second), Service{
				Instance: inst, Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: mine,
			})
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if !slices.Equal(got[i].Addrs, mine) {
			t.Errorf("%s: Addrs %v, want %v", got[i].Instance, got[i].Addrs, mine)
		}
	}
	if p := hostProbes.Load(); p != 3 {
		t.Errorf("%d host probe queries, want 3 (one probe)", p)
	}
	published := func() []netip.Addr {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.names["shared.local"]
	}
	if a := published(); !slices.Equal(a, mine) {
		t.Fatalf("published %v, want %v", a, mine)
	}
	// Unregister the service that published the host first: the other
	// takes the addresses over.
	r.mu.Lock()
	if !r.services[asciiLower(got[0].Instance+"._notes._tcp.local")].ownHost {
		got[0], got[1] = got[1], got[0]
	}
	r.mu.Unlock()
	if err := r.UnregisterService(got[0]); err != nil {
		t.Fatal(err)
	}
	if a := published(); !slices.Equal(a, mine) {
		t.Fatalf("after unregistering %s: published %v, want %v", got[0].Instance, a, mine)
	}
	if err := r.UnregisterService(got[1]); err != nil {
		t.Fatal(err)
	}
	if a := published(); a != nil {
		t.Fatalf("after unregistering both: published %v", a)
	}
	r.mu.Lock()
	leftover := len(r.hostClaims)
	r.mu.Unlock()
	if leftover != 0 {
		t.Errorf("%d host claims left", leftover)
	}
}

// TestDNSSDHostProbeOwnerGivesUp cancels the registration that owns a
// host probe while another waits on it: the waiter probes the host
// itself and publishes it.
func TestDNSSDHostProbeOwnerGivesUp(t *testing.T) {
	n := &dnssdNet{}
	r := dnssdResponder(t, n, "192.0.2.1")
	mine := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	svc := func(inst string) Service {
		return Service{Instance: inst, Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: mine}
	}
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	errA := make(chan error, 1)
	go func() {
		_, err := r.RegisterService(ctxA, svc("One"))
		errA <- err
	}()
	claimed := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.hostClaims["shared.local"] != nil
	}
	for !claimed() {
		time.Sleep(time.Millisecond)
	}
	type result struct {
		svc Service
		err error
	}
	resB := make(chan result, 1)
	go func() {
		s, err := r.RegisterService(dnssdCtx(t, 5*time.Second), svc("Two"))
		resB <- result{s, err}
	}()
	time.Sleep(50 * time.Millisecond)
	cancelA()
	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Fatalf("first registration: %v, want context.Canceled", err)
	}
	b := <-resB
	if b.err != nil {
		t.Fatal(b.err)
	}
	r.mu.Lock()
	addrs := r.names["shared.local"]
	s := r.services[asciiLower("Two._notes._tcp.local")]
	leftover := len(r.hostClaims)
	r.mu.Unlock()
	if !slices.Equal(addrs, mine) || s == nil || !s.ownHost {
		t.Fatalf("published %v, service %+v", addrs, s)
	}
	if leftover != 0 {
		t.Errorf("%d host claims left", leftover)
	}
}

// holdProbe returns a drop hook that holds the first probe query for
// name (lower-cased) until release is closed, closing reached when it
// gets there.
func holdProbe(name string, reached, release chan struct{}) func([]byte) bool {
	var once sync.Once
	return func(b []byte) bool {
		m, err := parse(b)
		if err != nil || m.response {
			return false
		}
		for _, q := range m.questions {
			if asciiLower(q.name) == name {
				first := false
				once.Do(func() { first = true })
				if first {
					close(reached)
					<-release
				}
			}
		}
		return false
	}
}

// TestDNSSDGoodbyeSharedHost closes a responder with two services on
// one host: Close says goodbye to the host's addresses once, although
// neither service alone would (the publisher has an heir, the heir did
// not publish them).
func TestDNSSDGoodbyeSharedHost(t *testing.T) {
	n := &dnssdNet{}
	var closing atomic.Bool
	var byes atomic.Int32
	n.drop = func(b []byte) bool {
		if !closing.Load() {
			return false
		}
		if m, err := parse(b); err == nil && m.response {
			for _, a := range m.answers {
				if a.name == "shared.local" && a.rtype == typeA && a.ttl == 0 {
					byes.Add(1)
				}
			}
		}
		return false
	}
	r, err := NewResponder(n.opts("192.0.2.1"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	mine := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	for _, inst := range []string{"One", "Two"} {
		if _, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{
			Instance: inst, Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: mine,
		}); err != nil {
			t.Fatal(err)
		}
	}
	closing.Store(true)
	r.Close()
	if got := byes.Load(); got != 1 {
		t.Errorf("Close sent %d address goodbyes for the shared host, want 1", got)
	}
}

// TestDNSSDHostProbeWaiterPublishesFirst lets the registration that
// waited on another's host probe publish first: it publishes the
// addresses that were probed, not its own.
func TestDNSSDHostProbeWaiterPublishesFirst(t *testing.T) {
	n := &dnssdNet{}
	reached, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	n.drop = holdProbe("one._notes._tcp.local", reached, release)
	r := dnssdResponder(t, n, "192.0.2.1")
	probed := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	other := []netip.Addr{netip.MustParseAddr("192.0.2.9")}
	type result struct {
		svc Service
		err error
	}
	resA := make(chan result, 1)
	go func() {
		s, err := r.RegisterService(dnssdCtx(t, 10*time.Second), Service{
			Instance: "One", Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: probed,
		})
		resA <- result{s, err}
	}()
	<-reached // One holds the host claim and waits on its service probe
	r.mu.Lock()
	claimed := r.hostClaims["shared.local"] != nil
	r.mu.Unlock()
	if !claimed {
		t.Fatal("no host claim")
	}
	b, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{
		Instance: "Two", Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: other,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Addrs, probed) {
		t.Errorf("Two: Addrs %v, want the probed %v", b.Addrs, probed)
	}
	releaseOnce.Do(func() { close(release) })
	a := <-resA
	if a.err != nil {
		t.Fatal(a.err)
	}
	r.mu.Lock()
	published := r.names["shared.local"]
	r.mu.Unlock()
	if !slices.Equal(published, probed) || !slices.Equal(a.svc.Addrs, probed) {
		t.Errorf("published %v, One's Addrs %v, want %v", published, a.svc.Addrs, probed)
	}
}

// TestDNSSDHostPublisherGoneBeforePublish unregisters the service that
// published a host while another service for the host, prepared to share
// it, is still probing: that one publishes the addresses itself.
func TestDNSSDHostPublisherGoneBeforePublish(t *testing.T) {
	n := &dnssdNet{}
	reached, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	n.drop = holdProbe("two._notes._tcp.local", reached, release)
	r := dnssdResponder(t, n, "192.0.2.1")
	mine := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	a, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{
		Instance: "One", Service: "_notes._tcp", Host: "shared.local", Port: 1, Addrs: mine,
	})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		svc Service
		err error
	}
	resB := make(chan result, 1)
	go func() {
		s, err := r.RegisterService(dnssdCtx(t, 10*time.Second), Service{
			Instance: "Two", Service: "_notes._tcp", Host: "shared.local", Port: 1,
		})
		resB <- result{s, err}
	}()
	<-reached
	if err := r.UnregisterService(a); err != nil {
		t.Fatal(err)
	}
	releaseOnce.Do(func() { close(release) })
	b := <-resB
	if b.err != nil {
		t.Fatal(b.err)
	}
	r.mu.Lock()
	published := r.names["shared.local"]
	s := r.services[asciiLower("Two._notes._tcp.local")]
	own := s != nil && s.ownHost
	r.mu.Unlock()
	if !slices.Equal(published, mine) || !own || !slices.Equal(b.svc.Addrs, mine) {
		t.Fatalf("published %v, Two owns host %v, Addrs %v; want %v owned", published, own, b.svc.Addrs, mine)
	}
}

// Resolve asks over Options.PacketConn and closes it, as Browse does.
func TestResolvePacketConn(t *testing.T) {
	n := &dnssdNet{}
	want := netip.MustParseAddr("192.0.2.33")
	dnssdResponder(t, n, "192.0.2.1").Register("printer.local", want)
	pc := n.join("192.0.2.2")
	got, err := Resolve(dnssdCtx(t, 5*time.Second), "Printer.local.", &Options{PacketConn: pc})
	if err != nil || got != want {
		t.Fatalf("Resolve = %v, %v, want %v", got, err, want)
	}
	select {
	case <-pc.closed:
	default:
		t.Error("Resolve left its PacketConn open")
	}
	if _, err := Resolve(context.Background(), "printer.local", &Options{Network: "udp"}); err != errNetwork {
		t.Errorf("Resolve with Network udp: %v, want %v", err, errNetwork)
	}
}
