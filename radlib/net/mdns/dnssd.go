package mdns

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Service is one DNS-SD service instance (RFC 6763), such as a printer
// called "Office" of type "_ipp._tcp" in domain "local".
type Service struct {
	// Instance is the user-visible instance name: any UTF-8 text of at
	// most 63 bytes, dots included.
	Instance string

	// Service is the service type: an underscore name of at most 15
	// characters after the underscore, then "_tcp" or "_udp", for
	// example "_myapp._tcp".
	Service string

	// Domain is the domain; "" means "local".
	Domain string

	// Host is the host name the service runs on, for example
	// "laptop.local". RegisterService uses the first label of
	// os.Hostname plus ".local" when it is "".
	Host string

	// Port is the TCP or UDP port.
	Port uint16

	// Text holds the TXT record strings, usually "key=value" pairs
	// (RFC 6763 6). Each is at most 255 bytes.
	Text []string

	// Addrs are the addresses of Host. When Host is already registered
	// with Register (or by another service), RegisterService uses those
	// addresses instead; when Addrs is empty and Host is not, it uses the
	// addresses of the responder's interfaces. When another responder on
	// the link answers for Host, RegisterService publishes no addresses
	// and returns the ones that responder gave.
	Addrs []netip.Addr
}

// BrowseEvent reports a service instance that appeared on or left the
// link.
type BrowseEvent struct {
	Instance string // the instance name, for ResolveService
	Service  string // the service type, for example "_myapp._tcp"
	Domain   string // the domain, normally "local"
	Removed  bool   // true when the instance said goodbye or expired
}

// ErrConflict is returned by RegisterService when every instance name it
// tried ("Name", "Name (2)", "Name (3)", ...) was taken on the link.
var ErrConflict = errors.New("mdns: no free service instance name")

// MaxBrowseInstances bounds the instances one Browse call tracks; more
// are ignored, since the network may be hostile.
const MaxBrowseInstances = 1024

// maxProbeAttempts bounds the names RegisterService tries.
const maxProbeAttempts = 32

const metaQuery = "_services._dns-sd._udp"

// parseServiceType splits "_name._tcp[.domain]" into the service type and
// domain ("local" by default).
func parseServiceType(s string) (svcType, domain string, err error) {
	labels := splitName(s)
	if len(labels) < 2 {
		return "", "", fmt.Errorf("mdns: service type %q is not _name._tcp or _name._udp", s)
	}
	name, proto := labels[0], asciiLower(labels[1])
	if len(name) < 2 || len(name) > 16 || name[0] != '_' || (proto != "_tcp" && proto != "_udp") {
		return "", "", fmt.Errorf("mdns: service type %q is not _name._tcp or _name._udp", s)
	}
	domain = "local"
	if len(labels) > 2 {
		esc := make([]string, len(labels)-2)
		for i, l := range labels[2:] {
			esc[i] = escapeLabel(l)
		}
		domain = strings.Join(esc, ".")
	}
	return name + "." + proto, domain, nil
}

// checkName reports an error when name (escaped presentation form) is
// empty, has a label over 63 bytes or is over 255 bytes on the wire (RFC
// 1035 2.3.4): appendName would leave such a label out and publish
// another name.
func checkName(what, name string) error {
	labels := splitName(name)
	n := 1
	for _, l := range labels {
		if len(l) > 63 {
			return fmt.Errorf("mdns: %s %q has a label over 63 bytes", what, name)
		}
		n += 1 + len(l)
	}
	if len(labels) == 0 || n > 255 {
		return fmt.Errorf("mdns: %s %q is empty or over 255 bytes", what, name)
	}
	return nil
}

func checkInstance(instance string) error {
	if instance == "" || len(instance) > 63 || !utf8.ValidString(instance) {
		return fmt.Errorf("mdns: instance name %q must be 1 to 63 bytes of UTF-8", instance)
	}
	return nil
}

// regService is a registered (or probing) service.
type regService struct {
	svc     Service
	full    string // escaped instance.service.domain, case kept
	typeKey string // lower-cased service.domain
	meta    string // lower-cased _services._dns-sd._udp.domain
	hostKey string // lower-cased host
	ownHost bool   // the host's addresses were added for this service
	// sharedHost marks a service whose host's addresses another service
	// of this responder published; it takes them over (ownHost) when
	// that service is unregistered first.
	sharedHost bool
}

func (s *regService) setInstance(inst string) {
	s.svc.Instance = inst
	s.full = escapeLabel(inst) + "." + s.svc.Service + "." + s.svc.Domain
}

func (s *regService) metaRecord(t uint32) rr {
	return rr{name: metaQuery + "." + s.svc.Domain, rtype: typePTR, ttl: t, rdata: appendName(nil, s.svc.Service+"."+s.svc.Domain)}
}

func (s *regService) ptrRecord(t uint32) rr {
	return rr{name: s.svc.Service + "." + s.svc.Domain, rtype: typePTR, ttl: t, rdata: appendName(nil, s.full)}
}

func (s *regService) srvRecord(t uint32) rr {
	return rr{name: s.full, rtype: typeSRV, flush: true, ttl: t, rdata: srvData(s.svc.Host, s.svc.Port)}
}

func (s *regService) txtRecord(t uint32) rr {
	return rr{name: s.full, rtype: typeTXT, flush: true, ttl: t, rdata: txtData(s.svc.Text)}
}

// goodbye returns s's records with TTL 0 (RFC 6762 10.1), with its
// host's addresses when no other service takes them over. r.mu is held.
func (s *regService) goodbye(r *Responder) []rr {
	out := s.serviceGoodbye()
	if s.ownHost && r.hostHeir(s) == nil {
		out = append(out, s.hostGoodbye(r)...)
	}
	return out
}

// serviceGoodbye returns s's own records with TTL 0.
func (s *regService) serviceGoodbye() []rr {
	return []rr{s.ptrRecord(0), s.srvRecord(0), s.txtRecord(0)}
}

// hostGoodbye returns the address records of s's host with TTL 0.
// r.mu is held.
func (s *regService) hostGoodbye(r *Responder) []rr {
	return addrRecords(s.svc.Host, r.names[s.hostKey], 0)
}

// hostHeir returns a service other than s that shares the host
// addresses s published, to take them over when s goes, or nil when
// none does. r.mu is held.
func (r *Responder) hostHeir(s *regService) *regService {
	for _, o := range r.services {
		if o != s && o.hostKey == s.hostKey && o.sharedHost {
			return o
		}
	}
	return nil
}

// hostPublisher reports whether a registered service published the
// addresses of host key. r.mu is held.
func (r *Responder) hostPublisher(key string) bool {
	for _, o := range r.services {
		if o.hostKey == key && o.ownHost {
			return true
		}
	}
	return false
}

// probe is a name being probed (RFC 6762 8.1).
type probe struct {
	ours   []rr
	result chan int
	// host marks a probe of a host name: any answer for it means another
	// responder (Avahi, Bonjour) owns it. Its addresses go in addrs.
	host  bool
	addrs []netip.Addr
}

const (
	probeOK = iota
	probeConflict
	probeLost
)

func (p *probe) signal(v int) {
	select {
	case p.result <- v:
	default:
	}
}

// checkProbes looks for answers that conflict with a name being probed
// and for simultaneous probes of the same name (RFC 6762 8.2).
func (r *Responder) checkProbes(m *message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.probes) == 0 {
		return
	}
	theirs := map[string][]record{}
	for _, rec := range m.answers {
		p := r.probes[rec.name]
		if p == nil {
			continue
		}
		if m.response && p.host {
			if rec.ttl == 0 {
				continue
			}
			if a, ok := netip.AddrFromSlice(rec.data); ok && (rec.rtype == typeA || rec.rtype == typeAAAA) && len(p.addrs) < maxAddrs {
				if !slices.Contains(p.addrs, a.Unmap()) {
					p.addrs = append(p.addrs, a.Unmap())
				}
			}
			p.signal(probeConflict)
		} else if m.response {
			for _, o := range p.ours {
				if o.rtype == rec.rtype && rec.ttl > 0 && !sameRData(rec, o) {
					p.signal(probeConflict)
				}
			}
		} else if rec.sect == sectAuthority {
			theirs[rec.name] = append(theirs[rec.name], rec)
		}
	}
	for name, recs := range theirs {
		p := r.probes[name]
		if compareProbe(p.ours, recs) < 0 {
			p.signal(probeLost)
		}
	}
}

// compareProbe compares two probes' authority records as RFC 6762 8.2
// says: sorted by class, type and rdata, compared in turn; the side that
// runs out first is the lesser.
func compareProbe(ours []rr, theirs []record) int {
	type key struct {
		class, rtype uint16
		data         []byte
	}
	cmp := func(a, b key) int {
		if a.class != b.class {
			return int(a.class) - int(b.class)
		}
		if a.rtype != b.rtype {
			return int(a.rtype) - int(b.rtype)
		}
		return bytes.Compare(a.data, b.data)
	}
	var a, b []key
	for _, o := range ours {
		a = append(a, key{classIN, o.rtype, o.rdata})
	}
	for _, t := range theirs {
		b = append(b, key{t.class, t.rtype, canonicalRData(t)})
	}
	slices.SortFunc(a, cmp)
	slices.SortFunc(b, cmp)
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := cmp(a[i], b[i]); c != 0 {
			return c
		}
	}
	return len(a) - len(b)
}

// RegisterService probes the link for svc's instance name, picks
// "Name (2)", "Name (3)" and so on while another host owns it (RFC 6762
// 8, RFC 6763 appendix D), then answers for the service and announces it
// twice. It returns the service as registered, with the final instance
// name and the defaults filled in; pass that to UnregisterService.
// Probing takes about a second. It fails with ErrConflict after 32
// taken names and with ctx.Err() when ctx ends first.
//
// Unless the responder already answers for the host name (Register, or
// an earlier service), RegisterService also probes the host name, at the
// same time as the instance name. When another responder answers for it,
// as Avahi or Bonjour do for the machine's own "<hostname>.local", the
// service's SRV record points at that name and no address records are
// published: the other responder answers for the addresses, and the
// returned Service's Addrs are the ones it gave. Otherwise the host's
// addresses are published with the service. Registrations for the same
// host at the same time share one host probe; the host's addresses stay
// published until the last service using them is unregistered.
func (r *Responder) RegisterService(ctx context.Context, svc Service) (Service, error) {
	s, err := r.prepare(svc)
	if err != nil {
		return Service{}, err
	}
	// A claim the host probe takes is dropped when the host is published
	// (under the same lock) or, at the latest, once this call returns.
	finished := make(chan struct{})
	defer close(finished)
	startHostProbe := func() (chan hostProbeResult, bool) {
		ch := make(chan hostProbeResult, 1)
		if !r.track() {
			return nil, false
		}
		go func() {
			defer r.wg.Done()
			ch <- r.probeHost(ctx, s)
			select {
			case <-finished:
			case <-r.done:
			}
			r.releaseHostClaim(s)
		}()
		return ch, true
	}
	var hostRes chan hostProbeResult
	if s.ownHost {
		var ok bool
		if hostRes, ok = startHostProbe(); !ok {
			return Service{}, net.ErrClosed
		}
	}
	base := s.svc.Instance
	n := 1
	for attempt := 0; attempt < maxProbeAttempts; attempt++ {
		s.setInstance(instanceName(base, n))
		r.mu.Lock()
		_, taken := r.services[asciiLower(s.full)]
		r.mu.Unlock()
		if taken {
			n++
			continue
		}
		res, err := r.probeService(ctx, s)
		if err != nil {
			return Service{}, err
		}
		switch res {
		case probeConflict:
			n++
			continue
		case probeLost:
			if err := r.sleep(ctx, time.Second); err != nil {
				return Service{}, err
			}
			continue
		}
	publish:
		if hostRes != nil {
			var h hostProbeResult
			select {
			case h = <-hostRes:
			case <-ctx.Done():
				return Service{}, ctx.Err()
			case <-r.done:
				return Service{}, net.ErrClosed
			}
			if h.err != nil {
				return Service{}, h.err
			}
			hostRes = nil
			if h.foreign {
				s.ownHost, s.svc.Addrs = false, h.addrs
			} else if h.addrs != nil {
				// The addresses the host was probed with, which may be
				// another registration's.
				s.svc.Addrs = h.addrs
			}
		}
		r.mu.Lock()
		if _, taken := r.services[asciiLower(s.full)]; taken {
			r.mu.Unlock()
			n++
			continue
		}
		existing, known := r.names[s.hostKey]
		switch {
		case !known && s.sharedHost:
			// The service that published the host was unregistered
			// before this one was published, so none handed the
			// addresses over: publish them again, probing first.
			s.ownHost, s.sharedHost = true, false
			r.mu.Unlock()
			var ok bool
			if hostRes, ok = startHostProbe(); !ok {
				return Service{}, net.ErrClosed
			}
			goto publish
		case known && s.ownHost:
			// Another registration published the host meanwhile.
			s.ownHost, s.svc.Addrs = false, slices.Clone(existing)
			s.sharedHost = r.hostPublisher(s.hostKey)
		case known:
			// The host's addresses as published now: the registration
			// or Register call prepare took them from may have been
			// replaced meanwhile.
			s.svc.Addrs = slices.Clone(existing)
			s.sharedHost = r.hostPublisher(s.hostKey)
		case s.ownHost:
			r.names[s.hostKey] = s.svc.Addrs
		}
		r.releaseHostClaimLocked(s)
		r.services[asciiLower(s.full)] = s
		r.mu.Unlock()
		r.announce(s)
		out := s.svc
		out.Text = slices.Clone(out.Text)
		out.Addrs = slices.Clone(out.Addrs)
		return out, nil
	}
	return Service{}, ErrConflict
}

// instanceName returns base for n == 1 and "base (n)" otherwise, cutting
// base (on a rune boundary) so the result fits in 63 bytes.
func instanceName(base string, n int) string {
	if n == 1 {
		return base
	}
	suffix := fmt.Sprintf(" (%d)", n)
	for len(base)+len(suffix) > 63 {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	return base + suffix
}

// prepare checks svc and fills in its defaults.
func (r *Responder) prepare(svc Service) (*regService, error) {
	if err := checkInstance(svc.Instance); err != nil {
		return nil, err
	}
	st, dom, err := parseServiceType(svc.Service)
	if err != nil {
		return nil, err
	}
	if svc.Domain != "" {
		dom = strings.TrimSuffix(svc.Domain, ".")
	}
	svc.Service, svc.Domain = st, dom
	if len(svc.Text) > maxTXT {
		return nil, fmt.Errorf("mdns: more than %d TXT strings", maxTXT)
	}
	total := 0
	for _, t := range svc.Text {
		if len(t) > 255 {
			return nil, fmt.Errorf("mdns: TXT string longer than 255 bytes")
		}
		total += 1 + len(t)
	}
	if total > 1300 {
		// RFC 6763 6.2: keep the TXT record to a size that fits in
		// one packet with the other records.
		return nil, fmt.Errorf("mdns: TXT record of %d bytes is over 1300", total)
	}
	svc.Text = slices.Clone(svc.Text)
	if svc.Host == "" {
		h, err := os.Hostname()
		if err != nil {
			return nil, fmt.Errorf("mdns: no Service.Host and no host name: %w", err)
		}
		h, _, _ = strings.Cut(h, ".")
		if h == "" {
			return nil, errors.New("mdns: no Service.Host and the host name is empty")
		}
		svc.Host = h + ".local"
	}
	svc.Host = strings.TrimSuffix(svc.Host, ".")
	if err := checkName("host name", svc.Host); err != nil {
		return nil, err
	}
	if err := checkName("service name", escapeLabel(svc.Instance)+"."+st+"."+dom); err != nil {
		return nil, err
	}
	if len(svc.Addrs) > maxAddrs {
		return nil, fmt.Errorf("mdns: more than %d addresses", maxAddrs)
	}
	s := &regService{
		typeKey: asciiLower(st + "." + dom),
		meta:    asciiLower(metaQuery + "." + dom),
		hostKey: canonical(svc.Host),
	}
	r.mu.Lock()
	existing, known := r.names[s.hostKey]
	s.sharedHost = known && r.hostPublisher(s.hostKey)
	r.mu.Unlock()
	switch {
	case known:
		svc.Addrs = slices.Clone(existing)
	case len(svc.Addrs) > 0:
		svc.Addrs = slices.Clone(svc.Addrs)
		s.ownHost = true
	default:
		svc.Addrs = interfaceAddrs(r.ifs)
		if len(svc.Addrs) == 0 {
			return nil, errors.New("mdns: no Service.Addrs and no interface address")
		}
		s.ownHost = true
	}
	s.svc = svc
	s.setInstance(svc.Instance)
	return s, nil
}

// probeService sends three probes 250 ms apart and reports whether
// another host claimed the instance name.
func (r *Responder) probeService(ctx context.Context, s *regService) (int, error) {
	p := &probe{ours: []rr{s.srvRecord(ttl), s.txtRecord(serviceTTL)}, result: make(chan int, 1)}
	return r.probeName(ctx, s.full, asciiLower(s.full), p)
}

// hostProbeResult is what probing a service's host name found.
type hostProbeResult struct {
	foreign bool // another responder answers for the name
	// addrs are the addresses the other responder gave when foreign,
	// else the ones the name was probed with (nil when not probed).
	addrs []netip.Addr
	err   error
}

// hostClaim reserves a host name for the registration that probes it,
// from the start of the probe until that registration publishes the host
// or gives up. Registrations for the same host meanwhile wait for done
// and reuse res instead of probing again: a second probe could find the
// first registration's own answers and take the host for foreign.
type hostClaim struct {
	owner *regService
	done  chan struct{} // closed once res is set
	res   hostProbeResult
}

// probeHost probes s's host name with its addresses (RFC 6762 8.1),
// unless the responder already publishes it. Only one probe per host
// name runs at a time: while another registration's probe of the name
// runs, or its result waits to be published, probeHost waits for that
// result and returns it. When that probe failed (its registration's
// context ended), probeHost probes again itself. s releases a claim it
// took with releaseHostClaim.
func (r *Responder) probeHost(ctx context.Context, s *regService) hostProbeResult {
	for {
		r.mu.Lock()
		if _, known := r.names[s.hostKey]; known {
			r.mu.Unlock()
			return hostProbeResult{}
		}
		c := r.hostClaims[s.hostKey]
		if c == nil {
			c = &hostClaim{owner: s, done: make(chan struct{})}
			r.hostClaims[s.hostKey] = c
			r.mu.Unlock()
			res := r.probeHostNow(ctx, s)
			r.mu.Lock()
			c.res = res
			close(c.done)
			if res.err != nil {
				r.releaseHostClaimLocked(s)
			}
			r.mu.Unlock()
			return res
		}
		r.mu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return hostProbeResult{err: ctx.Err()}
		case <-r.done:
			return hostProbeResult{err: net.ErrClosed}
		}
		if c.res.err == nil {
			res := c.res
			res.addrs = slices.Clone(res.addrs)
			return res
		}
		// The owner's probe failed and it dropped the claim: try again.
	}
}

// releaseHostClaim drops the host claim s holds, if any.
func (r *Responder) releaseHostClaim(s *regService) {
	r.mu.Lock()
	r.releaseHostClaimLocked(s)
	r.mu.Unlock()
}

// releaseHostClaimLocked is releaseHostClaim with r.mu held.
func (r *Responder) releaseHostClaimLocked(s *regService) {
	if c := r.hostClaims[s.hostKey]; c != nil && c.owner == s {
		delete(r.hostClaims, s.hostKey)
	}
}

// probeHostNow sends the probes for s's host name.
func (r *Responder) probeHostNow(ctx context.Context, s *regService) hostProbeResult {
	p := &probe{ours: addrRecords(s.svc.Host, s.svc.Addrs, ttl), result: make(chan int, 1), host: true}
	res, err := r.probeName(ctx, s.svc.Host, s.hostKey, p)
	if err != nil {
		return hostProbeResult{err: err}
	}
	if res == probeOK {
		return hostProbeResult{addrs: slices.Clone(s.svc.Addrs)}
	}
	r.mu.Lock()
	addrs := slices.Clone(p.addrs)
	r.mu.Unlock()
	return hostProbeResult{foreign: true, addrs: addrs}
}

// probeName sends three probes for name 250 ms apart, with p.ours in the
// authority section, and reports whether another host claimed it. key is
// the name as checkProbes looks it up.
func (r *Responder) probeName(ctx context.Context, name, key string, p *probe) (int, error) {
	r.mu.Lock()
	r.probes[key] = p
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.probes, key)
		r.mu.Unlock()
	}()
	q := buildMessage(0, false, []question{{name: name, qtype: typeANY, qu: true}}, nil, p.ours)
	wait := time.Duration(rand.Int64N(int64(250 * time.Millisecond)))
	for i := 0; i <= 3; i++ {
		t := time.NewTimer(wait)
		select {
		case v := <-p.result:
			t.Stop()
			return v, nil
		case <-ctx.Done():
			t.Stop()
			return 0, ctx.Err()
		case <-r.done:
			t.Stop()
			return 0, net.ErrClosed
		case <-t.C:
		}
		if i < 3 {
			r.sendGroup(q)
		}
		wait = 250 * time.Millisecond
	}
	return probeOK, nil
}

func (r *Responder) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.done:
		return net.ErrClosed
	case <-t.C:
		return nil
	}
}

// track adds a goroutine to r.wg, or reports false once Close has begun.
// Close closes r.done under r.mu before it waits, so checking r.done
// under r.mu keeps wg.Add from racing with wg.Wait.
func (r *Responder) track() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return false
	default:
	}
	r.wg.Add(1)
	return true
}

// announce sends s's records now and again a second later (RFC 6762 8.3).
func (r *Responder) announce(s *regService) {
	r.mu.Lock()
	recs := []rr{s.ptrRecord(serviceTTL), s.srvRecord(ttl), s.txtRecord(serviceTTL), s.metaRecord(serviceTTL)}
	recs = append(recs, addrRecords(s.svc.Host, r.names[s.hostKey], ttl)...)
	r.mu.Unlock()
	b := buildPackets(0, true, nil, recs)
	r.sendGroupAll(b)
	if !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		t := time.NewTimer(time.Second)
		defer t.Stop()
		select {
		case <-r.done:
			return
		case <-t.C:
		}
		r.mu.Lock()
		still := r.services[asciiLower(s.full)] == s
		r.mu.Unlock()
		if still {
			r.sendGroupAll(b)
		}
	}()
}

// UnregisterService stops answering for svc, the value RegisterService
// returned, and sends goodbye packets so browsers remove it at once.
func (r *Responder) UnregisterService(svc Service) error {
	st, dom, err := parseServiceType(svc.Service)
	if err != nil {
		return err
	}
	if svc.Domain != "" {
		dom = strings.TrimSuffix(svc.Domain, ".")
	}
	key := asciiLower(escapeLabel(svc.Instance) + "." + st + "." + dom)
	r.mu.Lock()
	s, ok := r.services[key]
	if !ok {
		r.mu.Unlock()
		return fmt.Errorf("mdns: service %q is not registered", svc.Instance)
	}
	bye := s.goodbye(r)
	delete(r.services, key)
	if s.ownHost {
		if heir := r.hostHeir(s); heir != nil {
			heir.ownHost, heir.sharedHost = true, false
		} else {
			delete(r.names, s.hostKey)
		}
	}
	r.mu.Unlock()
	r.sendGroupAll(buildPackets(0, true, nil, bye))
	return nil
}

// startReaders reads every conn until done is closed, parsing each
// datagram into its own buffer, and sends the answers to out.
func startReaders(conns []conn, out chan<- *message, done <-chan struct{}, wg *sync.WaitGroup) {
	for _, c := range conns {
		wg.Add(1)
		go func(c conn) {
			defer wg.Done()
			buf := make([]byte, 9000)
			for {
				n, _, err := c.read(buf)
				if err != nil {
					return
				}
				m, err := parse(bytes.Clone(buf[:n]))
				if err != nil || !m.response {
					continue
				}
				select {
				case out <- m:
				case <-done:
					return
				}
			}
		}(c)
	}
}

// browseEntry is one instance Browse has seen.
type browseEntry struct {
	ev      BrowseEvent
	target  string // escaped full name, case kept
	ttl     uint32
	expires time.Time
	got     time.Time // when the record last came
	jitter  int       // 0-20: tenths of a percent added to each refresh point
	sent    int       // refresh queries sent since (at most 4)
}

// refreshDue reports whether a refresh query for e is due at now: RFC
// 6762 5.2 asks at 80%, 85%, 90% and 95% of the TTL, plus a random 0-2%.
// It counts the points passed, so after a stall only one query goes out.
func (e *browseEntry) refreshDue(now time.Time) bool {
	if e.ttl == 0 {
		return false
	}
	ttl := time.Duration(e.ttl) * time.Second
	due := false
	for e.sent < 4 && !now.Before(e.got.Add(ttl*time.Duration(800+50*e.sent+e.jitter)/1000)) {
		e.sent++
		due = true
	}
	return due
}

// Browse looks for instances of service (for example "_myapp._tcp", or
// "_myapp._tcp.local") on the link and sends an event on the returned
// channel when one appears and when it leaves (a goodbye, or its record
// expires). It queries at once, then at doubling intervals up to an hour
// (RFC 6762 5.2), sending the instances it knows as known answers, and
// again at 80, 85, 90 and 95% of an instance's TTL, but at most once a
// second. The
// channel is closed after ctx ends; read it until then. Browse tracks at
// most MaxBrowseInstances instances.
func Browse(ctx context.Context, service string, opt *Options) (<-chan BrowseEvent, error) {
	st, dom, err := parseServiceType(service)
	if err != nil {
		return nil, err
	}
	b := browser{svcType: st, domain: dom, typeName: st + "." + dom, entries: map[string]*browseEntry{}}
	l, err := openLink(opt, b.typeName, b.question())
	if err != nil {
		return nil, err
	}
	out := make(chan BrowseEvent, 16)
	go func() {
		defer close(out)
		defer l.close()
		b.run(ctx, l, out)
	}()
	return out, nil
}

type browser struct {
	svcType, domain, typeName string
	entries                   map[string]*browseEntry
}

func (b *browser) question() question { return question{name: b.typeName, qtype: typePTR} }

func (b *browser) run(ctx context.Context, l *link, out chan<- BrowseEvent) {
	emit := func(ev BrowseEvent) bool {
		select {
		case out <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	typeKey := asciiLower(b.typeName)
	typeLabels := len(splitName(b.typeName))
	interval := time.Second
	next := time.Now()
	var last time.Time // when it asked
	due := false
	if l.sys != nil {
		last = next // openLink asked
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		now := time.Now()
		// Expire.
		for k, e := range b.entries {
			if !now.Before(e.expires) {
				delete(b.entries, k)
				ev := e.ev
				ev.Removed = true
				if !emit(ev) {
					return
				}
			}
		}
		// Query on schedule or to refresh a record near the end of its
		// TTL.
		if !now.Before(next) {
			next = now.Add(interval)
			interval = min(interval*2, time.Hour)
			// The system keeps a schedule of its own, but not for
			// records near their end.
			due = due || l.sys == nil
		}
		for _, e := range b.entries {
			if e.refreshDue(now) {
				due = true
			}
		}
		// At most once a second (RFC 6762 5.2), whatever the answers'
		// TTLs: what is due sooner waits for a later round.
		if due && now.Sub(last) >= time.Second {
			due, last = false, now
			if l.sys != nil {
				l.sys.renew(b.question())
			} else {
				for _, q := range b.query(now) {
					l.send(q)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case m := <-l.pkts:
			for _, rec := range m.answers {
				if rec.rtype != typePTR || rec.name != typeKey {
					continue
				}
				labels := splitName(rec.target)
				if len(labels) != typeLabels+1 || checkInstance(labels[0]) != nil ||
					!strings.HasSuffix(asciiLower(rec.target), "."+typeKey) {
					continue
				}
				key := asciiLower(rec.target)
				e := b.entries[key]
				now := time.Now()
				if rec.ttl == 0 {
					// Goodbye: remove in one second (RFC 6762 10.1).
					if e != nil {
						e.ttl, e.expires = 0, now.Add(time.Second)
					}
					continue
				}
				if e == nil {
					if len(b.entries) >= MaxBrowseInstances {
						continue
					}
					e = &browseEntry{ev: BrowseEvent{Instance: labels[0], Service: b.svcType, Domain: b.domain}, target: rec.target}
					b.entries[key] = e
					if !emit(e.ev) {
						return
					}
				}
				t := min(rec.ttl, 24*3600)
				e.ttl, e.got, e.sent, e.jitter = t, now, 0, rand.IntN(21)
				e.expires = now.Add(time.Duration(t) * time.Second)
			}
		}
	}
}

// query builds a PTR query with the known answers whose TTL is more than
// half left (RFC 6762 7.1), in as many messages as they need, each but
// the last with the TC bit set (RFC 6762 7.2).
func (b *browser) query(now time.Time) [][]byte {
	var known []rr
	for _, e := range b.entries {
		left := e.expires.Sub(now)
		if e.ttl == 0 || left <= time.Duration(e.ttl)*time.Second/2 {
			continue
		}
		known = append(known, rr{name: b.typeName, rtype: typePTR, ttl: uint32(left / time.Second), rdata: appendName(nil, e.target)})
	}
	return buildPackets(0, false, []question{b.question()}, known)
}

// ResolveService looks up the host, port, TXT strings and addresses of
// one instance of service, as a BrowseEvent names it. It queries for the
// SRV and TXT records, then for the host's addresses, resending every
// second, and returns once it has the SRV record, at least one address
// and the TXT record (or a second after the first two, without TXT).
// Give ctx a deadline: if it passes first, ResolveService returns
// ErrNotFound; if ctx is cancelled, ctx.Err(). IPv6 link-local addresses
// (fe80::/10) come without a zone, since the interface the answer
// arrived on is not known: add the zone of the interface to use (with
// [netip.Addr.WithZone]) before dialling one.
func ResolveService(ctx context.Context, instance, service string, opt *Options) (Service, error) {
	if err := checkInstance(instance); err != nil {
		return Service{}, err
	}
	st, dom, err := parseServiceType(service)
	if err != nil {
		return Service{}, err
	}
	l, err := openLink(opt, st+"."+dom, question{name: escapeLabel(instance) + "." + st + "." + dom, qtype: typeSRV})
	if err != nil {
		return Service{}, err
	}
	defer l.close()
	return l.resolve(ctx, instance, st, dom, opt)
}

// resolve is ResolveService on l.
func (l *link) resolve(ctx context.Context, instance, st, dom string, opt *Options) (Service, error) {
	full := escapeLabel(instance) + "." + st + "." + dom
	fullKey := asciiLower(full)
	res := Service{Instance: instance, Service: st, Domain: dom}
	var haveSRV, haveTXT bool
	var grace <-chan time.Time
	asked := 0
	hostQuestions := func() []question {
		return []question{{name: res.Host, qtype: typeA}, {name: res.Host, qtype: typeAAAA}}
	}
	send := func() {
		asked++
		qs := []question{{name: full, qtype: typeSRV}, {name: full, qtype: typeTXT}}
		if haveSRV && len(res.Addrs) == 0 {
			qs = append(qs, hostQuestions()...)
		}
		if l.sys != nil {
			for _, q := range qs {
				l.sys.ask(q)
			}
			if haveSRV || asked < 3 || l.sys.can(qs[0]) {
				return
			}
			// The system can't ask for this instance, only for all of
			// the service, and no answer to that says where it is.
			l.addSockets(opt)
		}
		l.send(buildMessage(0, false, qs))
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	send()
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return Service{}, ErrNotFound
			}
			return Service{}, ctx.Err()
		case <-tick.C:
			send()
		case <-grace:
			return res, nil
		case m := <-l.pkts:
			hadSRV := haveSRV
			for _, rec := range m.answers {
				if rec.ttl == 0 || rec.name != fullKey {
					continue
				}
				switch rec.rtype {
				case typeSRV:
					if rec.target != "" {
						host := rec.target
						if haveSRV && asciiLower(host) == asciiLower(res.Host) {
							host = res.Host // as it was asked for
						} else if haveSRV {
							// Another host: what belongs to the
							// old one goes.
							if l.sys != nil {
								for _, q := range hostQuestions() {
									l.sys.drop(q)
								}
							}
							res.Addrs, grace = nil, nil
						}
						res.Host, res.Port, haveSRV = host, rec.port, true
					}
				case typeTXT:
					res.Text, haveTXT = rec.txt, true
				}
			}
			if haveSRV {
				hostKey := asciiLower(res.Host)
				for _, rec := range m.answers {
					if rec.ttl == 0 || rec.name != hostKey || len(res.Addrs) >= maxAddrs {
						continue
					}
					var a netip.Addr
					switch {
					case rec.rtype == typeA && len(rec.data) == 4:
						a = netip.AddrFrom4([4]byte(rec.data))
					case rec.rtype == typeAAAA && len(rec.data) == 16:
						a = netip.AddrFrom16([16]byte(rec.data))
					default:
						continue
					}
					if !slices.Contains(res.Addrs, a) {
						res.Addrs = append(res.Addrs, a)
					}
				}
			}
			switch {
			case haveSRV && len(res.Addrs) > 0 && haveTXT:
				return res, nil
			case haveSRV && len(res.Addrs) > 0 && grace == nil:
				grace = time.After(time.Second)
			case haveSRV && !hadSRV && len(res.Addrs) == 0:
				send()
			}
		}
	}
}
