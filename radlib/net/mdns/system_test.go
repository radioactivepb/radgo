package mdns

import (
	"context"
	"math/rand/v2"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestSystemName(t *testing.T) {
	const svc = "_airplay._tcp.local"
	for in, want := range map[string]string{
		"Kitchen._airplay._tcp.local":      `Kitchen._airplay._tcp.local`,
		"TV 2.0._airplay._tcp.local":       `TV 2\.0._airplay._tcp.local`,
		`A\B._AirPlay._TCP.local.`:         `A\\B._AirPlay._TCP.local`,
		"_airplay._tcp.local":              "_airplay._tcp.local",
		"x_airplay._tcp.local":             "x_airplay._tcp.local",
		"Kitchen.local":                    "Kitchen.local",
		"_airplay._tcp.local.example.test": "_airplay._tcp.local.example.test",
		"":                                 "",
	} {
		got := systemName(in, svc)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if back, ok := toSystemName(got); ok == strings.Contains(got, `\.`) || ok && back != strings.TrimSuffix(in, ".") {
			t.Errorf("%q back: %q %v", got, back, ok)
		}
	}
}

// fakeSystem counts what it is asked.
type fakeSystem struct {
	cannot         bool
	asked, renewed chan question
	dropped        chan question
	closed         chan struct{}
}

func newFakeSystem() *fakeSystem {
	return &fakeSystem{false, make(chan question, 4096), make(chan question, 4096), make(chan question, 4096), make(chan struct{})}
}
func (f *fakeSystem) ask(q question) error { f.asked <- q; return nil }
func (f *fakeSystem) can(q question) bool  { return !f.cannot }
func (f *fakeSystem) renew(q question)     { f.renewed <- q }
func (f *fakeSystem) drop(q question)      { f.dropped <- q }
func (f *fakeSystem) close()               { close(f.closed) }

// Through the system's service, Browse lists what the answers say, takes a
// goodbye, and asks again itself only for a record near its end, which
// stays when it is renewed.
func TestBrowseSystem(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sys, pkts, out := newFakeSystem(), make(chan *message, 8), make(chan BrowseEvent, 8)
	b := browser{svcType: "_a._tcp", domain: "local", typeName: "_a._tcp.local", entries: map[string]*browseEntry{}}
	l := &link{sys: sys, pkts: pkts, done: make(chan struct{})}
	ended := make(chan struct{})
	go func() { b.run(ctx, l, out); l.close(); close(ended) }()
	ptr := func(name string, ttl uint32) *message {
		return &message{response: true, answers: []record{{name: "_a._tcp.local", rtype: typePTR, class: classIN, ttl: ttl, target: escapeLabel(name) + "._a._tcp.local"}}}
	}
	pkts <- ptr("TV 2.0", 3)
	if ev := dnssdNext(t, out, 3*time.Second); ev.Instance != "TV 2.0" || ev.Removed {
		t.Fatalf("%+v", ev)
	}
	select {
	case q := <-sys.renewed:
		if q != b.question() {
			t.Fatalf("renewed %+v", q)
		}
	case ev := <-out:
		t.Fatalf("%+v before asking again", ev)
	case <-time.After(20 * time.Second):
		t.Fatal("not asked again")
	}
	pkts <- ptr("TV 2.0", 4500)
	select {
	case ev := <-out:
		t.Fatalf("%+v of a renewed record", ev)
	case <-time.After(1500 * time.Millisecond):
	}
	pkts <- ptr("TV 2.0", 0)
	if ev := dnssdNext(t, out, 3*time.Second); ev.Instance != "TV 2.0" || !ev.Removed {
		t.Fatalf("%+v", ev)
	}
	cancel()
	<-ended
	<-sys.closed
}

// When the system can't ask for a name and says nothing about it,
// ResolveService asks through sockets too.
func TestResolveSystemCannotAsk(t *testing.T) {
	for _, cannot := range []bool{true, false} {
		n := &dnssdNet{}
		r := dnssdResponder(t, n, "10.0.0.1")
		svc, err := r.RegisterService(dnssdCtx(t, 5*time.Second), Service{Instance: "TV 2.0", Service: "_a._tcp", Host: "tv.local", Port: 7000, Addrs: []netip.Addr{netip.MustParseAddr("10.0.0.1")}})
		if err != nil {
			t.Fatal(err)
		}
		sys := newFakeSystem()
		sys.cannot = cannot
		l := &link{sys: sys, pkts: make(chan *message, 8), done: make(chan struct{})}
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(4*time.Second, 16*time.Second))
		got, err := l.resolve(ctx, "TV 2.0", "_a._tcp", "local", n.opts("10.0.0.2"))
		cancel()
		l.close()
		<-sys.closed
		if cannot && (err != nil || got.Port != svc.Port) {
			t.Errorf("%+v %v", got, err)
		}
		if !cannot && err != ErrNotFound {
			t.Errorf("sockets were used without need: %+v %v", got, err)
		}
	}
}

// Answers that live for a second don't make Browse ask more than once a
// second, through the system or through sockets.
func TestBrowseShortTTL(t *testing.T) {
	for _, way := range []string{"system", "sockets"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			b := browser{svcType: "_a._tcp", domain: "local", typeName: "_a._tcp.local", entries: map[string]*browseEntry{}}
			l := &link{pkts: make(chan *message, 256), done: make(chan struct{})}
			sys, n := newFakeSystem(), &dnssdNet{}
			queries := make(chan question, 4096)
			if way == "system" {
				l.sys, queries = sys, sys.renewed
			} else {
				n.drop = func(p []byte) bool {
					if m, err := parse(p); err == nil && len(m.questions) > 0 { // one of a split query
						queries <- m.questions[0]
					}
					return true
				}
				l.conns = []conn{{pc: n.join("10.0.0.1")}}
			}
			const secs = 4
			ctx, cancel := context.WithTimeout(context.Background(), secs*time.Second)
			defer cancel()
			out := make(chan BrowseEvent, 16)
			go func() {
				for range out {
				}
			}()
			go func() {
				for i := 0; ctx.Err() == nil; i++ {
					l.pkts <- &message{response: true, answers: []record{{name: "_a._tcp.local", rtype: typePTR, class: classIN, ttl: 1, target: "a" + strconv.Itoa(i%200) + "._a._tcp.local"}}}
					time.Sleep(5 * time.Millisecond)
				}
			}()
			start := time.Now()
			b.run(ctx, l, out)
			// One at the start and one for each full second.
			if got, most := len(queries), int(time.Since(start)/time.Second)+1; got < 2 || got > most {
				t.Errorf("asked %d times in %v, want 2 to %d", got, time.Since(start), most)
			}
			l.close()
		})
	}
}

// When an answer names another host, the questions about the old one end
// and its addresses go.
func TestResolveHostChanges(t *testing.T) {
	sys := newFakeSystem()
	l := &link{sys: sys, pkts: make(chan *message, 8), done: make(chan struct{})}
	defer l.close()
	srv := func(host string) record {
		return record{name: "x._a._tcp.local", rtype: typeSRV, class: classIN, ttl: 120, target: host, port: 7000}
	}
	addr := func(host string, last byte) record {
		return record{name: host, rtype: typeA, class: classIN, ttl: 120, data: []byte{10, 0, 0, last}}
	}
	l.pkts <- &message{response: true, answers: []record{srv("old.local")}}
	l.pkts <- &message{response: true, answers: []record{srv("OLD.local"), addr("old.local", 1)}}
	l.pkts <- &message{response: true, answers: []record{srv("new.local")}}
	l.pkts <- &message{response: true, answers: []record{addr("old.local", 1), addr("new.local", 2), {name: "x._a._tcp.local", rtype: typeTXT, class: classIN, ttl: 120, txt: []string{"a=b"}}}}
	got, err := l.resolve(dnssdCtx(t, 5*time.Second), "x", "_a._tcp", "local", nil)
	if err != nil || got.Host != "new.local" || !slices.Equal(got.Addrs, []netip.Addr{netip.MustParseAddr("10.0.0.2")}) {
		t.Fatalf("%+v %v", got, err)
	}
	if len(sys.dropped) != 2 {
		t.Fatalf("%d questions stopped, want 2", len(sys.dropped))
	}
	for _, typ := range []uint16{typeA, typeAAAA} {
		if q := <-sys.dropped; q.name != "old.local" || q.qtype != typ {
			t.Errorf("stopped %+v", q)
		}
	}
}

// Options that the system's service can't follow use sockets.
func TestUsesSystem(t *testing.T) {
	n := &dnssdNet{}
	for _, c := range []struct {
		opt  *Options
		want bool
	}{{nil, true}, {&Options{}, true}, {&Options{Interfaces: []net.Interface{{Index: 1}}}, true},
		{&Options{Network: "udp4"}, false}, {n.opts("10.0.0.1"), false}} {
		if got := usesSystem(c.opt); got != c.want {
			t.Errorf("%+v: %v", c.opt, got)
		}
	}
}

// Real multicast: a service is found, resolved and leaves, through the
// default way and through sockets. Windows' own mDNS service can't ask for
// a name with a dot.
func TestBrowseNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("uses real multicast")
	}
	testutil.SkipIfNoLocalNetwork(t)
	t.Run("plain", func(t *testing.T) { testBrowseNetwork(t, `Küche \ TV`) })
	t.Run("dot", func(t *testing.T) { testBrowseNetwork(t, "Küche 7.1") })
}

func testBrowseNetwork(t *testing.T, instance string) {
	r, err := NewResponder(nil)
	if err != nil {
		if runtime.GOOS == "windows" {
			t.Fatal(err)
		}
		t.Skip("no multicast:", err)
	}
	defer r.Close()
	// Names of its own: another run of this test may be on the network.
	id := strconv.FormatUint(uint64(rand.Uint32()), 36)
	typ := "_radgo" + id + "._tcp"
	svc, err := r.RegisterService(dnssdCtx(t, 10*time.Second), Service{
		Instance: instance, Service: typ, Host: "radgo-" + id + ".local", Port: 7000,
		Text: []string{"deviceid=AA:BB", "model=Küche 2.0"}, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8::7")}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := map[string]*Options{"default": nil, "sockets": {Network: "udp4"}}
	events := map[string]<-chan BrowseEvent{}
	for name, opt := range opts {
		ch, err := Browse(ctx, typ, opt)
		if err != nil {
			t.Fatal(name, err)
		}
		events[name] = ch
		if ev := dnssdNext(t, ch, 5*time.Second); ev.Instance != svc.Instance || ev.Removed {
			t.Fatalf("%s: %+v", name, ev)
		}
		got, err := ResolveService(dnssdCtx(t, 5*time.Second), svc.Instance, typ, opt)
		if err != nil {
			t.Fatal(name, err)
		}
		slices.SortFunc(got.Addrs, netip.Addr.Compare)
		if !strings.EqualFold(got.Host, svc.Host) || got.Port != 7000 || !slices.Equal(got.Text, svc.Text) || len(got.Addrs) == 0 || got.Addrs[0] != svc.Addrs[0] {
			t.Errorf("%s: %+v, want %+v", name, got, svc)
		}
	}
	if err := r.UnregisterService(svc); err != nil {
		t.Fatal(err)
	}
	for name, ch := range events {
		if ev := dnssdNext(t, ch, 5*time.Second); ev.Instance != svc.Instance || !ev.Removed {
			t.Fatalf("%s: %+v", name, ev)
		}
	}
}

// Multicast leaves through every interface, not only the system's choice.
func TestFanout(t *testing.T) {
	testutil.SkipIfNoLocalNetwork(t)
	in, err := listenMulticast(false, nil)
	if err != nil {
		t.Skip("no multicast:", err)
	}
	defer in.c.Close()
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	want := map[netip.Addr]bool{} // one address of each interface
	local := map[netip.Addr]netip.Addr{}
	for _, ifi := range in.ifs {
		var first netip.Addr
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				if !first.IsValid() {
					first = p.Addr()
					want[first] = true
				}
				local[p.Addr()] = first
			}
		}
	}
	msg := buildMessage(0, false, []question{{name: "radgo-fanout-test.local", qtype: typeA}})
	(&fanout{c: c, ifs: in.ifs}).send(msg, false)
	in.c.SetReadDeadline(time.Now().Add(testutil.ScaleMax(3*time.Second, 12*time.Second)))
	buf := make([]byte, 9000)
	for len(want) > 0 {
		n, from, err := in.c.ReadFromUDPAddrPort(buf)
		if err != nil {
			t.Fatalf("nothing came from %v: %v", want, err)
		}
		if string(buf[:n]) == string(msg) {
			delete(want, local[from.Addr().Unmap()])
		}
	}
}

// A datagram that is too long doesn't end the reading.
func TestReadTooLong(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(testutil.ScaleMax(3*time.Second, 12*time.Second)))
	for _, n := range []int{300, 5} {
		if _, err := c.WriteTo(make([]byte, n), c.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
	buf := make([]byte, 100)
	for {
		n, _, err := conn{pc: c}.read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if n == 5 {
			return
		}
	}
}
