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
// (SO_REUSEADDR/SO_REUSEPORT). Network input is treated as hostile:
// messages, records, TXT strings, addresses and browsed instances are
// counted and bounded.
//
// Not supported yet: service subtypes, conflict detection after a
// service or host name is announced, and sending multicast on each of
// several selected interfaces (with more than one, it leaves through the
// interface the operating system picks).
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. DNS-SD is new in 2.1 and tested only against
// itself on an in-memory link, not yet against another mDNS
// implementation (Avahi, Bonjour) or on a real network. Multicast sockets
// work on Linux and the BSDs (macOS untested); on Windows, joining the
// group is not implemented, so only Options.PacketConn works there.
package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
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
	if opt != nil {
		r.ifs = opt.Interfaces
	}
	for _, c := range conns {
		r.wg.Add(1)
		go r.serve(c)
	}
	return r, nil
}

// Register makes the responder answer for name (for example
// "1f2e3d4c-....local") with addrs, and announces it once.
func (r *Responder) Register(name string, addrs ...netip.Addr) {
	name = canonical(name)
	r.mu.Lock()
	r.names[name] = append([]netip.Addr(nil), addrs...)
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

// answer builds a response to qs, or nil if none of them are ours. known
// holds the known answers that came with the query (RFC 6762 7.1).
func (r *Responder) answer(id uint16, qs []question, known []record) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ans, add []rr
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
		return nil
	}
	// Leave out additional records that are already answers.
	extra := add[:0]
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
	return buildMessage(id, true, nil, ans, nil, extra)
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
		id := uint16(0)
		if legacy {
			id = m.id
		}
		var known []record
		for _, k := range m.answers {
			if k.sect == sectAnswer {
				known = append(known, k)
			}
		}
		resp := r.answer(id, m.questions, known)
		if resp == nil {
			continue
		}
		if legacy {
			// RFC 6762 6.7: one-shot queriers get a unicast reply that
			// repeats the question.
			resp = withQuestions(resp, m.questions)
			c.sendTo(resp, from)
			continue
		}
		qu := false
		for _, q := range m.questions {
			qu = qu || q.qu
		}
		if qu {
			c.sendTo(resp, from)
		} else {
			c.sendGroup(resp)
		}
	}
}

func withQuestions(resp []byte, qs []question) []byte {
	out := append([]byte(nil), resp[:12]...)
	binary.BigEndian.PutUint16(out[4:], uint16(len(qs)))
	for _, q := range qs {
		out = appendName(out, q.name)
		out = binary.BigEndian.AppendUint16(out, q.qtype)
		out = binary.BigEndian.AppendUint16(out, classIN)
	}
	return append(out, resp[12:]...)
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
			r.sendGroup(buildMessage(0, true, nil, bye))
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
	var conns []*net.UDPConn
	for _, v6 := range []bool{false, true} {
		network := "udp4"
		if v6 {
			network = "udp6"
		}
		c, err := net.ListenUDP(network, nil)
		if err != nil {
			continue
		}
		conns = append(conns, c)
		go func(c *net.UDPConn) {
			buf := make([]byte, 9000)
			for {
				n, _, err := c.ReadFromUDPAddrPort(buf)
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
		}(c)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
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
			v6 := c.LocalAddr().(*net.UDPAddr).IP.To4() == nil
			c.WriteToUDPAddrPort(q, group(v6))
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
