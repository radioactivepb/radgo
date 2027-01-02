// Package mdns implements Multicast DNS (RFC 6762) and DNS-based service
// discovery (DNS-SD, RFC 6763) on top of it.
//
// Addresses: a Responder answers A and AAAA queries for the names
// registered with Register, and Resolve looks a ".local" name up on the
// local link. WebRTC uses this to hide host addresses behind random names
// (draft-ietf-mmusic-mdns-ice-candidates): an ICE agent registers
// "<uuid>.local" for its address and signals the name instead of the IP.
//
// Services: Responder.RegisterService probes for a service instance name,
// renames it on a conflict ("Name (2)"), announces it and says goodbye on
// UnregisterService or Close. Browse streams the instances of a service
// type as they appear and leave, and ResolveService returns one
// instance's host, port, TXT strings and addresses:
//
//	r, _ := mdns.NewResponder()
//	defer r.Close()
//	svc, _ := r.RegisterService(ctx, mdns.Service{Instance: "My Notes", Service: "_notes._tcp", Port: 8080})
//
//	events, _ := mdns.Browse(ctx, "_notes._tcp", nil)
//	for ev := range events {
//		if !ev.Removed {
//			s, err := mdns.ResolveService(ctx, ev.Instance, ev.Service, nil)
//			...
//		}
//	}
//
// Options picks the interfaces and address families, or a custom
// net.PacketConn (for tests). The Responder, Browse and ResolveService
// share UDP port 5353 with other mDNS software on the host
// (SO_REUSEADDR/SO_REUSEPORT) and send on every interface. Network input is treated as hostile:
// messages, records, TXT strings, addresses and browsed instances are
// counted and bounded.
//
// Windows: Browse and ResolveService ask through the system's own mDNS
// service (Windows 10 1809 and later), which the firewall lets through
// without a rule or a question to the user. They use sockets when that
// service doesn't work, when Options.Network or Options.PacketConn is set,
// and for an instance with a dot in its name that the service finds no
// address for. The Responder and Resolve always use sockets. Until there is
// a firewall rule for the program, other computers can't ask a Responder;
// Windows offers to make one when a program first listens.
//
// Unicast replies (RFC 6762 11): a query that asks for one (the QU bit)
// or comes from a port other than 5353 (a legacy one-shot querier) gets
// a unicast reply only when its source is on a local link: loopback,
// link-local, or inside an address prefix of the responder's interfaces
// (any of them: the receiving interface of a datagram is not known).
// Otherwise a QU query is answered by multicast and a legacy query is
// dropped. With Options.PacketConn the only prefix is that of the conn's
// local address, when it is one of the host's addresses. Replies to
// legacy queries repeat the ID and question, have TTLs of at most 10
// seconds and fit 512 bytes (TC set when records were left out).
// Messages are split to fit a 1500-byte MTU, a Browse query's known
// answers over several messages with the TC bit (RFC 6762 7.2), and the
// sockets send with TTL (hop limit) 255. Answers received are not
// checked for an on-link source.
//
// Not supported yet: service subtypes, and conflict detection after a
// service or host name is announced.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Multicast sockets work on Linux, the BSDs,
// macOS (on a real Mac; GitHub's Macs block multicast) and Windows. On
// Windows, Browse and ResolveService have been tested with a service on
// another (virtual) computer, with the firewall on.
package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// Port is the mDNS port.
const Port = 5353

// Multicast group addresses.
var (
	GroupIPv4 = netip.MustParseAddrPort("224.0.0.251:5353")
	GroupIPv6 = netip.MustParseAddrPort("[ff02::fb]:5353")
)

// ErrNotFound is returned by Resolve when nobody answered before the
// context's deadline passed.
var ErrNotFound = errors.New("mdns: name not found")

// Responder answers queries for the host names and DNS-SD services
// registered with it.
type Responder struct {
	mu         sync.Mutex
	names      map[string][]netip.Addr
	services   map[string]*regService // by lower-cased full instance name
	probes     map[string]*probe      // names being probed, lower-cased
	hostClaims map[string]*hostClaim  // host names being probed, lower-cased
	ifs        []net.Interface
	link       *linkCheck
	conns      []conn
	wg         sync.WaitGroup
	done       chan struct{}
	closed     sync.Once
}

// NewResponder starts a responder on the IPv4 and (when available) IPv6
// groups. It fails only when neither family works. It is
// NewResponderWith(nil).
func NewResponder() (*Responder, error) {
	return NewResponderWith(nil)
}

// NewResponderWith starts a responder with the interfaces, address
// families or transport that opt names; nil opt means every interface,
// IPv4 and IPv6. It fails only when no socket works.
func NewResponderWith(opt *Options) (*Responder, error) {
	conns, err := openConns(opt)
	if err != nil {
		return nil, err
	}
	r := &Responder{
		names:      make(map[string][]netip.Addr),
		services:   make(map[string]*regService),
		probes:     make(map[string]*probe),
		hostClaims: make(map[string]*hostClaim),
		conns:      conns,
		done:       make(chan struct{}),
	}
	var pc net.PacketConn
	if opt != nil {
		r.ifs, pc = opt.Interfaces, opt.PacketConn
	}
	r.link = newLinkCheck(r.ifs, pc)
	for _, c := range conns {
		r.wg.Add(1)
		go r.serve(c)
	}
	return r, nil
}

// Register makes the responder answer for name (for example
// "1f2e3d4c-....local") with addrs, and announces it once. A name that
// registered services use as their host then belongs to the caller:
// unregistering those services leaves it, and Unregister removes it.
func (r *Responder) Register(name string, addrs ...netip.Addr) {
	name = canonical(name)
	r.mu.Lock()
	r.names[name] = append([]netip.Addr(nil), addrs...)
	for _, s := range r.services {
		if s.hostKey == name {
			s.ownHost, s.sharedHost = false, false
		}
	}
	r.mu.Unlock()
	if b := r.answer(0, []question{{name: name, qtype: typeANY}}, nil); b != nil {
		r.sendGroup(b)
	}
}

// Unregister stops answering for name.
func (r *Responder) Unregister(name string) {
	r.mu.Lock()
	delete(r.names, canonical(name))
	r.mu.Unlock()
}

func (r *Responder) sendGroup(b []byte) {
	for _, c := range r.conns {
		c.sendGroup(b)
	}
}

// sendGroupAll multicasts the messages of buildPackets.
func (r *Responder) sendGroupAll(ps [][]byte) {
	for _, b := range ps {
		r.sendGroup(b)
	}
}

// addrRecords returns the A and AAAA records for name.
func addrRecords(name string, addrs []netip.Addr, ttlv uint32) []rr {
	var out []rr
	for _, a := range addrs {
		if a.Is6() && !a.Is4In6() {
			a16 := a.As16()
			out = append(out, rr{name: name, rtype: typeAAAA, flush: true, ttl: ttlv, rdata: a16[:]})
		} else {
			a4 := a.Unmap().As4()
			out = append(out, rr{name: name, rtype: typeA, flush: true, ttl: ttlv, rdata: a4[:]})
		}
	}
	return out
}

// answer builds a response to qs in one message, or nil if none of them
// are ours. known holds the known answers that came with the query (RFC
// 6762 7.1).
func (r *Responder) answer(id uint16, qs []question, known []record) []byte {
	ans, extra := r.answerRecords(qs, known)
	if len(ans) == 0 {
		return nil
	}
	return buildMessage(id, true, nil, ans, nil, extra)
}

// answerRecords returns the answers and additional records for qs; no
// answers if none of them are ours.
func (r *Responder) answerRecords(qs []question, known []record) (ans, extra []rr) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var add []rr
	seen := map[string]bool{}
	put := func(list *[]rr, x rr) {
		if k := x.key() + string(x.rdata); !seen[k] {
			seen[k] = true
			*list = append(*list, x)
		}
	}
	match := func(qt, rt uint16) bool { return qt == typeANY || qt == rt }
	for _, q := range qs {
		if addrs, ok := r.names[q.name]; ok {
			for _, x := range addrRecords(q.name, addrs, ttl) {
				if match(q.qtype, x.rtype) {
					put(&ans, x)
				}
			}
		}
		if match(q.qtype, typePTR) {
			for _, s := range r.services {
				if q.name == s.meta {
					put(&ans, s.metaRecord(serviceTTL))
				}
				if q.name == s.typeKey {
					ptr := s.ptrRecord(serviceTTL)
					if suppressed(known, ptr) {
						continue
					}
					put(&ans, ptr)
					put(&add, s.srvRecord(ttl))
					put(&add, s.txtRecord(serviceTTL))
					for _, x := range addrRecords(s.svc.Host, r.names[s.hostKey], ttl) {
						put(&add, x)
					}
				}
			}
		}
		if s, ok := r.services[q.name]; ok {
			if match(q.qtype, typeSRV) {
				put(&ans, s.srvRecord(ttl))
				for _, x := range addrRecords(s.svc.Host, r.names[s.hostKey], ttl) {
					put(&add, x)
				}
			}
			if match(q.qtype, typeTXT) {
				put(&ans, s.txtRecord(serviceTTL))
			}
		}
	}
	if len(ans) == 0 {
		return nil, nil
	}
	// Leave out additional records that are already answers.
	extra = add[:0]
	for _, x := range add {
		dup := false
		for _, a := range ans {
			if a.key() == x.key() && string(a.rdata) == string(x.rdata) {
				dup = true
				break
			}
		}
		if !dup {
			extra = append(extra, x)
		}
	}
	return ans, extra
}

// suppressed reports whether a known answer already holds x with at least
// half its TTL left (RFC 6762 7.1).
func suppressed(known []record, x rr) bool {
	for _, k := range known {
		if k.rtype == x.rtype && k.name == asciiLower(x.name) && k.ttl >= x.ttl/2 && sameRData(k, x) {
			return true
		}
	}
	return false
}

func (r *Responder) serve(c conn) {
	defer r.wg.Done()
	buf := make([]byte, 9000)
	for {
		n, from, err := c.read(buf)
		if err != nil {
			return
		}
		m, err := parse(buf[:n])
		if err != nil {
			continue
		}
		r.checkProbes(m)
		if m.response || len(m.questions) == 0 {
			continue
		}
		legacy := from.Port() != Port
		qu := false
		for _, q := range m.questions {
			qu = qu || q.qu
		}
		// RFC 6762 11: a unicast reply only to a source on the local
		// link. Off the link, a QU query gets its answer by multicast
		// and a legacy query none, so the responder neither tells a
		// remote host what it serves nor reflects large replies at a
		// spoofed address (#555).
		onLink := (legacy || qu) && r.link.onLink(from.Addr())
		if legacy && !onLink {
			continue
		}
		var known []record
		for _, k := range m.answers {
			if k.sect == sectAnswer {
				known = append(known, k)
			}
		}
		ans, extra := r.answerRecords(m.questions, known)
		if len(ans) == 0 {
			continue
		}
		if legacy {
			// RFC 6762 6.7: one-shot queriers get a conventional
			// unicast reply that repeats the ID and question, with
			// TTLs of at most 10 s, cut to 512 bytes with TC set.
			c.sendTo(legacyReply(m.id, m.questions, ans, extra), from)
			continue
		}
		for _, b := range buildPackets(0, true, nil, ans, nil, extra) {
			if onLink {
				c.sendTo(b, from)
			} else {
				c.sendGroup(b)
			}
		}
	}
}

// legacyReply builds the reply to a legacy unicast query.
func legacyReply(id uint16, qs []question, ans, extra []rr) []byte {
	qs = slices.Clone(qs)
	for i := range qs {
		qs[i].qu = false
	}
	capTTL := func(list []rr) []rr {
		out := make([]rr, len(list))
		for i, x := range list {
			x.ttl = min(x.ttl, legacyTTL)
			x.flush = false
			out[i] = x
		}
		return out
	}
	b, cut := buildLimited(maxLegacy, id, true, qs, capTTL(ans), nil, capTTL(extra))
	if cut {
		b[2] |= flagTC
	}
	return b
}

// Close sends goodbye packets for the registered services and stops the
// responder.
func (r *Responder) Close() error {
	r.closed.Do(func() {
		r.mu.Lock()
		// Each host's addresses once, whichever of the services using
		// them published them.
		var bye []rr
		hosts := make(map[string]bool)
		for _, s := range r.services {
			bye = append(bye, s.serviceGoodbye()...)
			if (s.ownHost || s.sharedHost) && !hosts[s.hostKey] {
				hosts[s.hostKey] = true
				bye = append(bye, s.hostGoodbye(r)...)
			}
		}
		// Under r.mu, so track sees it before wg.Wait below.
		close(r.done)
		r.mu.Unlock()
		if len(bye) > 0 {
			r.sendGroupAll(buildPackets(0, true, nil, bye))
		}
		closeConns(r.conns)
	})
	r.wg.Wait()
	return nil
}

// Resolve looks up a ".local" name with a multicast ANY query sent on IPv4
// and IPv6, and returns the first A or AAAA address that answers. It resends
// the query every second until an answer arrives or ctx is done, so give ctx
// a deadline: without one Resolve waits forever. If the deadline passes, it
// returns ErrNotFound; if ctx is cancelled, it returns ctx.Err(). The name
// is compared case-insensitively and a trailing dot is ignored. The package
// does not check that the name ends in ".local".
func Resolve(ctx context.Context, name string) (netip.Addr, error) {
	name = canonical(name)
	found := make(chan netip.Addr, 1)
	var conns []conn
	ifs := multicastInterfaces(nil)
	for _, v6 := range []bool{false, true} {
		network := "udp4"
		if v6 {
			network = "udp6"
		}
		c, err := net.ListenUDP(network, nil)
		if err != nil {
			continue
		}
		cn := conn{pc: c, v6: v6, out: &fanout{c: c, ifs: ifs}}
		conns = append(conns, cn)
		go func(c conn) {
			buf := make([]byte, 9000)
			for {
				n, _, err := c.read(buf)
				if err != nil {
					return
				}
				m, err := parse(buf[:n])
				if err != nil || !m.response {
					continue
				}
				for _, rr := range m.answers {
					if rr.name != name {
						continue
					}
					var a netip.Addr
					switch {
					case rr.rtype == typeA && len(rr.data) == 4:
						a = netip.AddrFrom4([4]byte(rr.data))
					case rr.rtype == typeAAAA && len(rr.data) == 16:
						a = netip.AddrFrom16([16]byte(rr.data))
					default:
						continue
					}
					select {
					case found <- a:
					default:
					}
					return
				}
			}
		}(cn)
	}
	defer closeConns(conns)
	if len(conns) == 0 {
		return netip.Addr{}, errors.New("mdns: no usable socket")
	}
	q := make([]byte, 12, 64)
	q = appendName(q, name)
	q = binary.BigEndian.AppendUint16(q, typeANY)
	q = binary.BigEndian.AppendUint16(q, classIN)
	binary.BigEndian.PutUint16(q[4:], 1)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		for _, c := range conns {
			c.sendGroup(q)
		}
		select {
		case a := <-found:
			return a, nil
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return netip.Addr{}, ErrNotFound
			}
			return netip.Addr{}, ctx.Err()
		case <-t.C:
		}
	}
}
