// Package ice implements Interactive Connectivity Establishment (RFC 8445)
// for UDP, with trickle ICE (RFC 8838), mDNS host candidates
// (draft-ietf-mmusic-mdns-ice-candidates) and consent freshness (RFC 7675).
//
// An Agent gathers local candidates (host, server reflexive through STUN,
// relayed through TURN), exchanges them with the remote agent through your
// signalling channel, runs connectivity checks, and hands back a Conn that
// sends and receives datagrams over the selected candidate pair:
//
//	a, _ := ice.NewAgent(ice.Config{Servers: []ice.Server{{URLs: []string{"stun:stun.l.google.com:19302"}}}})
//	a.OnCandidate(func(c *ice.Candidate) { signal(c) }) // nil when gathering is done
//	a.Gather()
//	a.SetRemoteCredentials(remoteUfrag, remotePwd)
//	// for each candidate from the peer: a.AddRemoteCandidate(c)
//	conn, err := a.Connect(ctx, controlling)
//
// The agent uses one component (as WebRTC does with rtcp-mux and BUNDLE)
// and regular nomination. TCP candidates (RFC 6544) are not gathered or
// paired.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against a Pion ICE agent.
package ice

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
	"git.radon.win/radon/radgo/radlib/net/stun"
	"git.radon.win/radon/radgo/radlib/net/turn"
)

// Server is a STUN or TURN server, as in RTCIceServer. URLs use the
// "stun:", "turn:" and "turns:" schemes (RFC 7064, 7065), for example
// "turn:turn.example.com:3478?transport=tcp".
type Server struct {
	URLs       []string
	Username   string
	Credential string
}

// Policy selects which candidates are gathered (RTCIceTransportPolicy).
type Policy int

const (
	// PolicyAll gathers every kind of candidate.
	PolicyAll Policy = iota
	// PolicyRelay gathers only relay candidates, hiding local addresses.
	PolicyRelay
)

// MDNSMode controls mDNS candidates.
type MDNSMode int

const (
	// MDNSQuery resolves remote ".local" candidates and gathers host
	// candidates with plain IP addresses. This is the default.
	MDNSQuery MDNSMode = iota
	// MDNSGather also hides local host addresses behind random ".local"
	// names, as browsers do.
	MDNSGather
	// MDNSOff ignores remote ".local" candidates.
	MDNSOff
)

// Config configures an Agent. The zero value gathers host candidates only.
type Config struct {
	// Servers are the STUN and TURN servers to gather with.
	Servers []Server
	// Policy limits the gathered candidate types.
	Policy Policy
	// MDNS sets mDNS behaviour.
	MDNS MDNSMode
	// Interface, if set, filters the interfaces host candidates use.
	Interface func(*net.Interface) bool
	// IncludeLoopback gathers loopback addresses too (useful in tests).
	// Loopback is always used when no other address exists.
	IncludeLoopback bool
	// DisableIPv6 skips IPv6 host candidates.
	DisableIPv6 bool
	// LocalUfrag and LocalPassword override the random credentials.
	LocalUfrag, LocalPassword string
	// CheckInterval is the pacing timer Ta between checks (default 50 ms).
	CheckInterval time.Duration
	// KeepaliveInterval is how often consent is refreshed on the selected
	// pair (default 2 s).
	KeepaliveInterval time.Duration
	// DisconnectedTimeout is how long without traffic from the peer before
	// the state becomes Disconnected (default 5 s).
	DisconnectedTimeout time.Duration
	// FailedTimeout is how long without traffic before Failed, and how long
	// Connect waits for a pair once checks run out (default 25 s).
	FailedTimeout time.Duration
	// Logger receives debug logs; nil discards them.
	Logger *slog.Logger
}

// State is the agent's connection state (RTCIceConnectionState).
type State int

// States.
const (
	StateNew State = iota
	StateChecking
	StateConnected
	StateDisconnected
	StateFailed
	StateClosed
)

// String returns the State as readable text.
func (s State) String() string {
	return [...]string{"new", "checking", "connected", "disconnected", "failed", "closed"}[s]
}

// Errors.
var (
	ErrClosed       = errors.New("ice: agent closed")
	ErrFailed       = errors.New("ice: no candidate pair succeeded")
	ErrNoCredential = errors.New("ice: remote credentials not set")
	ErrNotConnected = errors.New("ice: no selected candidate pair")
)

type base struct {
	pc    net.PacketConn
	addr  netip.AddrPort // local transport address (relayed address for relays)
	relay *turn.Relay
	ifIdx int
}

func (b *base) write(p []byte, to netip.AddrPort) error {
	_, err := b.pc.WriteTo(p, net.UDPAddrFromAddrPort(to))
	return err
}

type local struct {
	c    Candidate
	base *base
	addr netip.AddrPort
}

type remote struct {
	c    Candidate
	addr netip.AddrPort
}

type pairState int

const (
	pairWaiting pairState = iota
	pairInProgress
	pairSucceeded
	pairFailed
)

type pair struct {
	local           *local
	remote          *remote
	state           pairState
	priority        uint64
	nominated       bool // selected by nomination
	remoteNominated bool // USE-CANDIDATE seen before the pair succeeded
	nominating      bool
	lastConsent     time.Time
	rtt             time.Duration
}

// Agent is an ICE agent. Its methods are safe for concurrent use.
type Agent struct {
	cfg Config
	log *slog.Logger

	gatherTr stun.Transactor
	checkTr  stun.Transactor

	mu          sync.Mutex
	localUfrag  string
	localPwd    string
	remoteUfrag string
	remotePwd   string
	controlling bool
	tiebreaker  uint64
	bases       []*base
	locals      []*local
	remotes     []*remote
	pairs       []*pair
	triggered   []*pair
	pending     map[[12]byte]netip.AddrPort // check transaction -> remote
	selected    *pair
	state       State
	started     bool
	gathering   bool
	gathered    bool
	firstValid  time.Time
	lastRecv    time.Time
	onCandidate func(*Candidate)
	onState     func(State)
	onSelected  func(local, remote Candidate)
	selectedCh  chan struct{}
	mdnsResp    *mdns.Responder
	mdnsNames   []string
	conn        *Conn
	closed      bool
	done        chan struct{}
	events      chan func()
	wg          sync.WaitGroup
}

// NewAgent returns an agent with fresh credentials. Call Gather to start
// collecting candidates.
func NewAgent(cfg Config) (*Agent, error) {
	if cfg.CheckInterval <= 0 {
		cfg.CheckInterval = 50 * time.Millisecond
	}
	if cfg.KeepaliveInterval <= 0 {
		cfg.KeepaliveInterval = 2 * time.Second
	}
	if cfg.DisconnectedTimeout <= 0 {
		cfg.DisconnectedTimeout = 5 * time.Second
	}
	if cfg.FailedTimeout <= 0 {
		cfg.FailedTimeout = 25 * time.Second
	}
	a := &Agent{
		cfg:        cfg,
		log:        cfg.Logger,
		localUfrag: cfg.LocalUfrag,
		localPwd:   cfg.LocalPassword,
		pending:    make(map[[12]byte]netip.AddrPort),
		selectedCh: make(chan struct{}),
		done:       make(chan struct{}),
		events:     make(chan func(), 64),
	}
	if a.log == nil {
		a.log = slog.New(discard{})
	}
	if a.localUfrag == "" {
		a.localUfrag = randString(8)
	}
	if a.localPwd == "" {
		a.localPwd = randString(24)
	}
	if len(a.localUfrag) < 4 || len(a.localPwd) < 22 {
		return nil, errors.New("ice: ufrag must have 4+ and password 22+ characters")
	}
	var tb [8]byte
	rand.Read(tb[:])
	a.tiebreaker = binary.BigEndian.Uint64(tb[:])
	a.checkTr.RTO = 250 * time.Millisecond
	a.checkTr.Rc = 7
	a.checkTr.Rm = 8
	a.conn = newConn(a)
	a.wg.Add(1)
	go a.runEvents()
	return a, nil
}

type discard struct{}

func (discard) Enabled(context.Context, slog.Level) bool  { return false }
func (discard) Handle(context.Context, slog.Record) error { return nil }
func (d discard) WithAttrs([]slog.Attr) slog.Handler      { return d }
func (d discard) WithGroup(string) slog.Handler           { return d }

const iceChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/"

func randString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = iceChars[int(b[i])%len(iceChars)]
	}
	return string(b)
}

func (a *Agent) runEvents() {
	defer a.wg.Done()
	for {
		select {
		case f := <-a.events:
			f()
		case <-a.done:
			// Drain what is queued so final state changes are seen.
			for {
				select {
				case f := <-a.events:
					f()
				default:
					return
				}
			}
		}
	}
}

// emit queues a callback; called with a.mu held or not.
func (a *Agent) emit(f func()) {
	select {
	case a.events <- f:
	case <-a.done:
	}
}

// LocalCredentials returns the local username fragment and password.
func (a *Agent) LocalCredentials() (ufrag, pwd string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.localUfrag, a.localPwd
}

// SetRemoteCredentials sets the peer's username fragment and password.
func (a *Agent) SetRemoteCredentials(ufrag, pwd string) {
	a.mu.Lock()
	a.remoteUfrag, a.remotePwd = ufrag, pwd
	a.mu.Unlock()
}

// OnCandidate sets the function called for each gathered local candidate,
// and once with nil when gathering is complete. Calls are serialized.
func (a *Agent) OnCandidate(f func(*Candidate)) {
	a.mu.Lock()
	a.onCandidate = f
	a.mu.Unlock()
}

// OnStateChange sets the function called when the state changes.
func (a *Agent) OnStateChange(f func(State)) {
	a.mu.Lock()
	a.onState = f
	a.mu.Unlock()
}

// OnSelectedPairChange sets the function called when the selected pair
// changes.
func (a *Agent) OnSelectedPairChange(f func(local, remote Candidate)) {
	a.mu.Lock()
	a.onSelected = f
	a.mu.Unlock()
}

// State returns the current state.
func (a *Agent) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

func (a *Agent) setStateLocked(s State) {
	if a.state == s || a.state == StateClosed {
		return
	}
	a.state = s
	f := a.onState
	a.log.Debug("ice state", "state", s)
	if f != nil {
		a.emit(func() { f(s) })
	}
}

// LocalCandidates returns the candidates gathered so far.
func (a *Agent) LocalCandidates() []Candidate {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Candidate
	for _, l := range a.locals {
		if l.c.Type != PeerReflexive {
			out = append(out, l.c)
		}
	}
	return out
}

// SelectedPair returns the selected local and remote candidates.
func (a *Agent) SelectedPair() (local, remote Candidate, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.selected == nil {
		return Candidate{}, Candidate{}, false
	}
	return a.selected.local.c, a.selected.remote.c, true
}

// Gather starts gathering local candidates in the background. Candidates
// are reported through OnCandidate. It returns an error only if gathering
// was already started or the agent is closed.
func (a *Agent) Gather() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return ErrClosed
	}
	if a.gathering || a.gathered {
		a.mu.Unlock()
		return errors.New("ice: already gathering")
	}
	a.gathering = true
	a.mu.Unlock()
	a.wg.Add(1)
	go a.gather()
	return nil
}

func (a *Agent) addLocal(l *local) {
	a.mu.Lock()
	for _, o := range a.locals {
		if o.c.Type == l.c.Type && o.addr == l.addr && o.base == l.base {
			a.mu.Unlock()
			return
		}
	}
	a.locals = append(a.locals, l)
	if l.c.Type == Host || l.c.Type == Relay {
		for _, r := range a.remotes {
			a.addPairLocked(l, r)
		}
	}
	f := a.onCandidate
	a.mu.Unlock()
	a.log.Debug("local candidate", "candidate", l.c.String())
	if f != nil && l.c.Type != PeerReflexive {
		c := l.c
		a.emit(func() { f(&c) })
	}
}

type hostAddr struct {
	ip    netip.Addr
	ifIdx int
}

func (a *Agent) hostAddrs() []hostAddr {
	ifs, _ := net.Interfaces()
	var out, loop []hostAddr
	for i := range ifs {
		ifi := &ifs[i]
		if ifi.Flags&net.FlagUp == 0 {
			continue
		}
		if a.cfg.Interface != nil && !a.cfg.Interface(ifi) {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, ad := range addrs {
			ipn, ok := ad.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			if ip.Is6() && (a.cfg.DisableIPv6 || ip.IsLinkLocalUnicast()) {
				continue
			}
			if ip.Is4() && ip.IsLinkLocalUnicast() {
				continue
			}
			h := hostAddr{ip, ifi.Index}
			if ip.IsLoopback() {
				loop = append(loop, h)
				continue
			}
			out = append(out, h)
		}
	}
	if a.cfg.IncludeLoopback || len(out) == 0 {
		out = append(out, loop...)
	}
	return out
}

type serverURL struct {
	turn      bool
	tls       bool
	transport string
	hostport  string
	raw       string
	srv       Server
}

func parseServerURL(u string, s Server) (serverURL, error) {
	var r serverURL
	r.raw, r.srv = u, s
	scheme, rest, ok := strings.Cut(u, ":")
	if !ok {
		return r, fmt.Errorf("ice: bad server URL %q", u)
	}
	rest, query, _ := strings.Cut(rest, "?")
	r.transport = "udp"
	if t, ok := strings.CutPrefix(query, "transport="); ok {
		r.transport = strings.ToLower(t)
	}
	port := "3478"
	switch strings.ToLower(scheme) {
	case "stun":
	case "stuns":
		return r, fmt.Errorf("ice: stuns: is not supported (%q)", u)
	case "turn":
		r.turn = true
	case "turns":
		r.turn, r.tls, port = true, true, "5349"
		r.transport = "tcp"
	default:
		return r, fmt.Errorf("ice: bad server URL scheme %q", u)
	}
	if _, _, err := net.SplitHostPort(rest); err != nil {
		rest = net.JoinHostPort(strings.Trim(rest, "[]"), port)
	}
	r.hostport = rest
	return r, nil
}

func (a *Agent) gather() {
	defer a.wg.Done()
	defer func() {
		a.mu.Lock()
		a.gathering, a.gathered = false, true
		f := a.onCandidate
		a.mu.Unlock()
		if f != nil {
			a.emit(func() { f(nil) })
		}
	}()
	var servers []serverURL
	for _, s := range a.cfg.Servers {
		for _, u := range s.URLs {
			su, err := parseServerURL(u, s)
			if err != nil {
				a.log.Debug("ice server", "err", err)
				continue
			}
			servers = append(servers, su)
		}
	}
	var hostBases []*base
	if a.cfg.Policy != PolicyRelay {
		for i, h := range a.hostAddrs() {
			network := "udp4"
			if h.ip.Is6() {
				network = "udp6"
			}
			pc, err := net.ListenUDP(network, net.UDPAddrFromAddrPort(netip.AddrPortFrom(h.ip, 0)))
			if err != nil {
				continue
			}
			b := &base{pc: pc, addr: netip.AddrPortFrom(h.ip, uint16(pc.LocalAddr().(*net.UDPAddr).Port)), ifIdx: h.ifIdx}
			if !a.addBase(b) {
				pc.Close()
				return
			}
			hostBases = append(hostBases, b)
			lp := uint16(65535 - min(i, 200)*64)
			if h.ip.Is4() {
				lp -= 32
			}
			c := Candidate{
				Foundation: foundation(Host, h.ip, ""),
				Component:  1,
				Protocol:   "udp",
				Priority:   Priority(Host, lp, 1),
				Address:    h.ip.String(),
				Port:       int(b.addr.Port()),
				Type:       Host,
			}
			if a.cfg.MDNS == MDNSGather {
				if name := a.mdnsName(h.ip); name != "" {
					c.Address = name
				}
			}
			a.addLocal(&local{c: c, base: b, addr: b.addr})
		}
	}
	var wg sync.WaitGroup
	for _, s := range servers {
		if s.turn {
			if s.transport != "udp" && s.transport != "tcp" {
				continue
			}
			wg.Add(1)
			go func(s serverURL) {
				defer wg.Done()
				a.gatherRelay(s)
			}(s)
			continue
		}
		if a.cfg.Policy == PolicyRelay || s.transport != "udp" {
			continue
		}
		for _, b := range hostBases {
			wg.Add(1)
			go func(s serverURL, b *base) {
				defer wg.Done()
				a.gatherSrflx(s, b)
			}(s, b)
		}
	}
	wg.Wait()
}

func (a *Agent) mdnsName(ip netip.Addr) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mdnsResp == nil {
		r, err := mdns.NewResponder(nil)
		if err != nil {
			a.log.Debug("mdns responder", "err", err)
			return ""
		}
		a.mdnsResp = r
	}
	var u [16]byte
	rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	name := fmt.Sprintf("%x-%x-%x-%x-%x.local", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
	a.mdnsResp.Register(name, ip)
	a.mdnsNames = append(a.mdnsNames, name)
	return name
}

func (a *Agent) addBase(b *base) bool {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return false
	}
	a.bases = append(a.bases, b)
	a.mu.Unlock()
	a.wg.Add(1)
	go a.readLoop(b)
	return true
}

func (a *Agent) gatherSrflx(s serverURL, b *base) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		select {
		case <-a.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	network := "udp4"
	if b.addr.Addr().Is6() {
		network = "udp6"
	}
	raddr, err := net.ResolveUDPAddr(network, s.hostport)
	if err != nil {
		return
	}
	server := raddr.AddrPort()
	server = netip.AddrPortFrom(server.Addr().Unmap(), server.Port())
	req := stun.NewRequest(stun.MethodBinding).AddFingerprint().Bytes()
	resp, err := a.gatherTr.Do(ctx, req, func(p []byte) error { return b.write(p, server) })
	if err != nil || resp.Type.Class != stun.ClassSuccess {
		a.log.Debug("srflx", "server", s.raw, "err", err)
		return
	}
	mapped, err := resp.MappedAddress()
	if err != nil {
		return
	}
	mapped = netip.AddrPortFrom(mapped.Addr().Unmap(), mapped.Port())
	if mapped == b.addr {
		return // not behind NAT: same as the host candidate
	}
	c := Candidate{
		Foundation:     foundation(ServerReflexive, b.addr.Addr(), s.hostport),
		Component:      1,
		Protocol:       "udp",
		Priority:       Priority(ServerReflexive, 65535, 1),
		Address:        mapped.Addr().String(),
		Port:           int(mapped.Port()),
		Type:           ServerReflexive,
		RelatedAddress: b.addr.Addr().String(),
		RelatedPort:    int(b.addr.Port()),
	}
	if a.cfg.MDNS == MDNSGather {
		c.RelatedAddress, c.RelatedPort = "0.0.0.0", 0
	}
	a.addLocal(&local{c: c, base: b, addr: mapped})
}

func (a *Agent) gatherRelay(s serverURL) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() {
		select {
		case <-a.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	network := s.transport
	if s.tls {
		network = "tls"
	}
	r, err := turn.Allocate(ctx, turn.Config{
		Server: s.hostport, Network: network,
		Username: s.srv.Username, Password: s.srv.Credential,
	})
	if err != nil {
		a.log.Debug("relay", "server", s.raw, "err", err)
		return
	}
	b := &base{pc: r, addr: r.RelayedAddr(), relay: r}
	if !a.addBase(b) {
		r.Close()
		return
	}
	// Prefer UDP relays over TCP over TLS (RFC 8656 / browser practice).
	lp := uint16(65535)
	if s.transport == "tcp" {
		lp = 32767
	}
	if s.tls {
		lp = 16383
	}
	raddr := r.MappedAddr()
	c := Candidate{
		Foundation:     foundation(Relay, r.RelayedAddr().Addr(), s.hostport),
		Component:      1,
		Protocol:       "udp",
		Priority:       Priority(Relay, lp, 1),
		Address:        r.RelayedAddr().Addr().String(),
		Port:           int(r.RelayedAddr().Port()),
		Type:           Relay,
		RelatedAddress: raddr.Addr().String(),
		RelatedPort:    int(raddr.Port()),
	}
	if !raddr.IsValid() || a.cfg.MDNS == MDNSGather {
		c.RelatedAddress, c.RelatedPort = "0.0.0.0", 0
	}
	a.mu.Lock()
	remotes := append([]*remote(nil), a.remotes...)
	a.mu.Unlock()
	for _, rm := range remotes {
		if rm.addr.Addr().Is4() == b.addr.Addr().Is4() {
			go r.CreatePermission(context.Background(), rm.addr.Addr())
		}
	}
	a.addLocal(&local{c: c, base: b, addr: b.addr})
}

// AddRemoteCandidate adds a candidate received from the peer. mDNS names
// are resolved in the background, with a 10 second limit; a name that does
// not resolve is dropped (and logged at debug level). Candidates that are
// not UDP or not component 1 are ignored without an error, and so are
// ".local" candidates when Config.MDNS is MDNSOff and candidates beyond
// the first 100.
func (a *Agent) AddRemoteCandidate(c Candidate) error {
	if c.Protocol != "udp" || c.Component != 1 {
		return nil
	}
	if c.IsMDNS() {
		if a.cfg.MDNS == MDNSOff {
			return nil
		}
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			go func() {
				select {
				case <-a.done:
					cancel()
				case <-ctx.Done():
				}
			}()
			ip, err := mdns.Resolve(ctx, c.Address, nil)
			if err != nil {
				a.log.Debug("mdns resolve", "name", c.Address, "err", err)
				return
			}
			a.addRemote(c, netip.AddrPortFrom(ip.Unmap(), uint16(c.Port)))
		}()
		return nil
	}
	ap, ok := c.AddrPort()
	if !ok {
		return ErrBadCandidate
	}
	a.addRemote(c, ap)
	return nil
}

func (a *Agent) addRemote(c Candidate, addr netip.AddrPort) *remote {
	a.mu.Lock()
	defer a.mu.Unlock()
	same := 0 // remotes of the same kind (peer-reflexive or signalled)
	for _, r := range a.remotes {
		if r.addr == addr {
			if r.c.Type == PeerReflexive && c.Type != PeerReflexive {
				r.c = c // learned candidate signalled later
			}
			return r
		}
		if (r.c.Type == PeerReflexive) == (c.Type == PeerReflexive) {
			same++
		}
	}
	// MESSAGE-INTEGRITY does not cover the source address, so one valid
	// Binding request replayed from many addresses must not add a remote
	// for each (#364). Signalled candidates have their own allowance.
	if same >= maxRemotes {
		a.log.Debug("remote candidate dropped: too many", "candidate", c.String(), "addr", addr)
		return nil
	}
	r := &remote{c: c, addr: addr}
	a.remotes = append(a.remotes, r)
	a.log.Debug("remote candidate", "candidate", c.String(), "addr", addr)
	for _, l := range a.locals {
		if l.c.Type == Host || l.c.Type == Relay {
			a.addPairLocked(l, r)
		}
		if l.base.relay != nil && l.c.Type == Relay && l.addr.Addr().Is4() == addr.Addr().Is4() {
			go l.base.relay.CreatePermission(context.Background(), addr.Addr())
		}
	}
	return r
}

const maxPairs = 100

// maxRemotes bounds the peer-reflexive and, separately, the signalled
// remote candidates.
const maxRemotes = maxPairs

func (a *Agent) addPairLocked(l *local, r *remote) *pair {
	if l.addr.Addr().Is4() != r.addr.Addr().Is4() {
		return nil
	}
	if r.addr.Addr().IsLoopback() != l.base.addr.Addr().IsLoopback() && l.base.relay == nil {
		return nil
	}
	for _, p := range a.pairs {
		if p.local.base == l.base && p.remote == r {
			return p
		}
	}
	if len(a.pairs) >= maxPairs {
		return nil
	}
	p := &pair{local: l, remote: r, priority: pairPriority(a.controlling, l.c.Priority, r.c.Priority)}
	a.pairs = append(a.pairs, p)
	return p
}

// Connect runs connectivity checks in the given role and returns the
// connection once a pair is selected. Only the first call starts the checks
// and sets the role; a later call ignores controlling and waits for the same
// result. The role can still change if the peer claims the same role (RFC
// 8445 section 7.3.1.1). ctx bounds only the wait, not the connection.
// It returns ErrFailed if no pair could be selected and ErrClosed if the
// agent is closed.
func (a *Agent) Connect(ctx context.Context, controlling bool) (*Conn, error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, ErrClosed
	}
	if !a.started {
		a.started = true
		a.controlling = controlling
		for _, p := range a.pairs {
			p.priority = pairPriority(controlling, p.local.c.Priority, p.remote.c.Priority)
		}
		a.setStateLocked(StateChecking)
		a.wg.Add(1)
		go a.checkLoop()
	}
	ch := a.selectedCh
	a.mu.Unlock()
	select {
	case <-ch:
		a.mu.Lock()
		failed := a.state == StateFailed && a.selected == nil
		a.mu.Unlock()
		if failed {
			return nil, ErrFailed
		}
		return a.conn, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.done:
		return nil, ErrClosed
	}
}

// Controlling reports the current role.
func (a *Agent) Controlling() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.controlling
}

func (a *Agent) checkLoop() {
	defer a.wg.Done()
	t := time.NewTicker(a.cfg.CheckInterval)
	defer t.Stop()
	lastKeepalive := time.Now()
	idleSince := time.Time{}
	for {
		select {
		case <-a.done:
			return
		case <-t.C:
		}
		now := time.Now()
		a.mu.Lock()
		var p *pair
		nominate := false
		if len(a.triggered) > 0 {
			p = a.triggered[0]
			a.triggered = a.triggered[1:]
		} else {
			p = a.nextWaitingLocked()
		}
		if p == nil && a.controlling && a.selected == nil {
			if best := a.nominationCandidateLocked(now); best != nil {
				p, nominate = best, true
				best.nominating = true
			}
		}
		if p != nil && a.remotePwd != "" {
			if p.state != pairSucceeded || nominate {
				p.state = pairInProgress
			}
			a.wg.Add(1)
			go a.check(p, nominate)
		}
		// Failure: nothing left to try and nothing selected.
		if a.selected == nil && a.remotePwd != "" {
			busy := len(a.triggered) > 0
			for _, q := range a.pairs {
				if q.state == pairWaiting || q.state == pairInProgress || q.state == pairSucceeded {
					busy = true
				}
			}
			if busy || len(a.pairs) == 0 && !a.gathered {
				idleSince = time.Time{}
			} else if idleSince.IsZero() {
				idleSince = now
			} else if now.Sub(idleSince) > a.cfg.FailedTimeout && a.state == StateChecking {
				a.setStateLocked(StateFailed)
				close(a.selectedCh)
				a.selectedCh = make(chan struct{})
			}
		}
		sel := a.selected
		var keep *pair
		if sel != nil && now.Sub(lastKeepalive) >= a.cfg.KeepaliveInterval {
			keep = sel
			lastKeepalive = now
		}
		if sel != nil {
			last := a.lastRecv
			if sel.lastConsent.After(last) {
				last = sel.lastConsent
			}
			switch idle := now.Sub(last); {
			case idle > a.cfg.FailedTimeout:
				a.setStateLocked(StateFailed)
			case idle > a.cfg.DisconnectedTimeout:
				if a.state == StateConnected {
					a.setStateLocked(StateDisconnected)
				}
			default:
				if a.state == StateDisconnected {
					a.setStateLocked(StateConnected)
				}
			}
		}
		a.mu.Unlock()
		if keep != nil {
			a.wg.Add(1)
			go a.check(keep, false)
		}
	}
}

func (a *Agent) nextWaitingLocked() *pair {
	var best *pair
	for _, p := range a.pairs {
		if p.state == pairWaiting && (best == nil || p.priority > best.priority) {
			best = p
		}
	}
	return best
}

// nominationCandidateLocked picks the pair to nominate (regular
// nomination): the best valid pair, once no higher-priority pair is still
// being checked or a second has passed since the first success.
func (a *Agent) nominationCandidateLocked(now time.Time) *pair {
	var best *pair
	for _, p := range a.pairs {
		if p.nominating {
			return nil
		}
		if p.state == pairSucceeded && (best == nil || p.priority > best.priority) {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	if now.Sub(a.firstValid) > time.Second {
		return best
	}
	for _, p := range a.pairs {
		if p.priority > best.priority && (p.state == pairWaiting || p.state == pairInProgress) {
			return nil
		}
	}
	return best
}

func (a *Agent) prflxPriority(l *local) uint32 {
	return Priority(PeerReflexive, uint16(l.c.Priority>>8), 1)
}

// check sends one connectivity check on p.
func (a *Agent) check(p *pair, nominate bool) {
	defer a.wg.Done()
	a.mu.Lock()
	if a.remotePwd == "" {
		a.mu.Unlock()
		return
	}
	b := stun.NewRequest(stun.MethodBinding).
		AddString(stun.AttrUsername, a.remoteUfrag+":"+a.localUfrag).
		AddUint32(stun.AttrPriority, a.prflxPriority(p.local))
	controlling := a.controlling
	if controlling {
		b.AddUint64(stun.AttrICEControlling, a.tiebreaker)
	} else {
		b.AddUint64(stun.AttrICEControlled, a.tiebreaker)
	}
	if nominate {
		b.AddFlag(stun.AttrUseCandidate)
	}
	pwd := a.remotePwd
	req := b.AddIntegrity([]byte(pwd)).AddFingerprint().Bytes()
	m, _ := stun.Parse(req)
	a.pending[m.TransactionID] = p.remote.addr
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.pending, m.TransactionID)
		a.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-a.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	start := time.Now()
	resp, err := a.checkTr.Do(ctx, req, func(x []byte) error { return p.local.base.write(x, p.remote.addr) })
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.nominating && nominate {
		p.nominating = false
	}
	if err != nil {
		if p.state == pairInProgress {
			p.state = pairFailed
		}
		if a.selected == p {
			a.log.Debug("consent check failed", "err", err)
		}
		return
	}
	if resp.Type.Class == stun.ClassError {
		if e, _ := resp.Error(); e != nil && e.Code == stun.CodeRoleConflict {
			if controlling == a.controlling {
				a.switchRoleLocked(!controlling)
			}
			p.state = pairWaiting
			a.triggered = append(a.triggered, p)
			return
		}
		p.state = pairFailed
		return
	}
	if resp.CheckIntegrity([]byte(pwd)) != nil {
		p.state = pairFailed
		return
	}
	resp = authenticated(resp)
	now := time.Now()
	p.rtt = now.Sub(start)
	p.lastConsent = now
	if mapped, err := resp.MappedAddress(); err == nil {
		mapped = netip.AddrPortFrom(mapped.Addr().Unmap(), mapped.Port())
		known := false
		for _, l := range a.locals {
			if l.addr == mapped && l.base == p.local.base {
				known = true
			}
		}
		if !known && p.local.base.relay == nil {
			c := Candidate{
				Foundation: foundation(PeerReflexive, p.local.base.addr.Addr(), ""),
				Component:  1, Protocol: "udp", Priority: a.prflxPriority(p.local),
				Address: mapped.Addr().String(), Port: int(mapped.Port()), Type: PeerReflexive,
			}
			a.locals = append(a.locals, &local{c: c, base: p.local.base, addr: mapped})
		}
	}
	if p.state != pairSucceeded {
		a.log.Debug("pair succeeded", "local", p.local.addr, "remote", p.remote.addr, "rtt", p.rtt)
	}
	p.state = pairSucceeded
	if a.firstValid.IsZero() {
		a.firstValid = now
	}
	if (nominate && a.controlling) || (!a.controlling && p.remoteNominated) {
		p.nominated = true
		a.selectLocked()
	}
}

func (a *Agent) switchRoleLocked(controlling bool) {
	a.log.Debug("role switch", "controlling", controlling)
	a.controlling = controlling
	for _, p := range a.pairs {
		p.priority = pairPriority(controlling, p.local.c.Priority, p.remote.c.Priority)
	}
}

// selectLocked selects the highest-priority nominated pair.
func (a *Agent) selectLocked() {
	var best *pair
	for _, p := range a.pairs {
		if p.nominated && p.state == pairSucceeded && (best == nil || p.priority > best.priority) {
			best = p
		}
	}
	if best == nil || best == a.selected {
		return
	}
	first := a.selected == nil
	a.selected = best
	a.lastRecv = time.Now()
	a.log.Debug("selected pair", "local", best.local.addr, "remote", best.remote.addr)
	if f := a.onSelected; f != nil {
		l, r := best.local.c, best.remote.c
		a.emit(func() { f(l, r) })
	}
	a.setStateLocked(StateConnected)
	if first {
		close(a.selectedCh)
	}
}

func (a *Agent) readLoop(b *base) {
	defer a.wg.Done()
	buf := make([]byte, 65536)
	for {
		n, from, err := b.pc.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		src := ua.AddrPort()
		src = netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
		pkt := buf[:n]
		if stun.IsMessage(pkt) {
			m, err := stun.Parse(pkt)
			if err != nil {
				continue
			}
			switch m.Type.Class {
			case stun.ClassRequest:
				if m.Type.Method == stun.MethodBinding {
					a.handleRequest(b, src, m)
				}
			case stun.ClassSuccess, stun.ClassError:
				a.mu.Lock()
				want, isCheck := a.pending[m.TransactionID]
				a.mu.Unlock()
				if isCheck {
					if want != src {
						continue // RFC 8445 7.2.5.2.1: non-symmetric
					}
					a.checkTr.Deliver(m)
				} else {
					a.gatherTr.Deliver(m)
				}
			}
			continue
		}
		a.mu.Lock()
		known := false
		for _, r := range a.remotes {
			if r.addr == src {
				known = true
				break
			}
		}
		if known {
			a.lastRecv = time.Now()
		}
		a.mu.Unlock()
		if known {
			a.conn.deliver(pkt, b, src)
		}
	}
}

func (a *Agent) handleRequest(b *base, src netip.AddrPort, m *stun.Message) {
	if m.CheckFingerprint() != nil {
		return
	}
	user, ok := m.String(stun.AttrUsername)
	a.mu.Lock()
	lufrag, lpwd := a.localUfrag, a.localPwd
	a.mu.Unlock()
	reply := func(r []byte) { b.write(r, src) }
	if !ok || !m.Has(stun.AttrMessageIntegrity) {
		reply(stun.NewResponse(m, stun.ClassError).AddError(stun.CodeBadRequest, "Bad Request").AddFingerprint().Bytes())
		return
	}
	lu, _, _ := strings.Cut(user, ":")
	if lu != lufrag || m.CheckIntegrity([]byte(lpwd)) != nil {
		reply(stun.NewResponse(m, stun.ClassError).AddError(stun.CodeUnauthorized, "Unauthorized").AddFingerprint().Bytes())
		return
	}
	m = authenticated(m)
	theirControlling, errC := m.Uint64(stun.AttrICEControlling)
	theirControlled, errD := m.Uint64(stun.AttrICEControlled)
	a.mu.Lock()
	if a.started {
		if a.controlling && errC == nil {
			if a.tiebreaker >= theirControlling {
				a.mu.Unlock()
				reply(stun.NewResponse(m, stun.ClassError).AddError(stun.CodeRoleConflict, "Role Conflict").
					AddIntegrity([]byte(lpwd)).AddFingerprint().Bytes())
				return
			}
			a.switchRoleLocked(false)
		} else if !a.controlling && errD == nil {
			if a.tiebreaker >= theirControlled {
				a.switchRoleLocked(true)
			} else {
				a.mu.Unlock()
				reply(stun.NewResponse(m, stun.ClassError).AddError(stun.CodeRoleConflict, "Role Conflict").
					AddIntegrity([]byte(lpwd)).AddFingerprint().Bytes())
				return
			}
		}
	}
	a.mu.Unlock()
	reply(stun.NewResponse(m, stun.ClassSuccess).
		AddXORAddress(stun.AttrXORMappedAddress, src).
		AddIntegrity([]byte(lpwd)).AddFingerprint().Bytes())

	prio, _ := m.Uint32(stun.AttrPriority)
	r := a.addRemote(Candidate{
		Foundation: randString(8), Component: 1, Protocol: "udp", Priority: prio,
		Address: src.Addr().String(), Port: int(src.Port()), Type: PeerReflexive,
	}, src)
	if r == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started {
		// Checks before Connect: answered, and checked back once started.
		return
	}
	var l *local
	for _, x := range a.locals {
		if x.base == b && (x.c.Type == Host || x.c.Type == Relay) {
			l = x
			break
		}
	}
	if l == nil {
		return
	}
	p := a.addPairLocked(l, r)
	if p == nil {
		return
	}
	a.lastRecv = time.Now()
	useCand := m.Has(stun.AttrUseCandidate)
	if useCand && !a.controlling {
		if p.state == pairSucceeded {
			p.nominated = true
			a.selectLocked()
			return
		}
		p.remoteNominated = true
	}
	if p.state == pairWaiting || p.state == pairFailed {
		p.state = pairWaiting
		for _, q := range a.triggered {
			if q == p {
				return
			}
		}
		a.triggered = append(a.triggered, p)
	}
}

// Close stops the agent, closes its sockets and TURN allocations, and
// closes the Conn.
func (a *Agent) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	a.setStateLocked(StateClosed)
	bases := a.bases
	resp := a.mdnsResp
	close(a.done)
	a.mu.Unlock()
	for _, b := range bases {
		b.pc.Close()
	}
	if resp != nil {
		resp.Close()
	}
	a.conn.closeLocal()
	a.wg.Wait()
	return nil
}

// PairStats describes one candidate pair, for diagnostics.
type PairStats struct {
	Local, Remote Candidate
	State         string
	Nominated     bool
	Selected      bool
	RTT           time.Duration
}

// Pairs returns a snapshot of the candidate pairs, best first.
func (a *Agent) Pairs() []PairStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	ps := append([]*pair(nil), a.pairs...)
	sort.Slice(ps, func(i, j int) bool { return ps[i].priority > ps[j].priority })
	out := make([]PairStats, len(ps))
	for i, p := range ps {
		out[i] = PairStats{
			Local: p.local.c, Remote: p.remote.c,
			State:     [...]string{"waiting", "in-progress", "succeeded", "failed"}[p.state],
			Nominated: p.nominated, Selected: p == a.selected, RTT: p.rtt,
		}
	}
	return out
}

// authenticated returns m with only the attributes MESSAGE-INTEGRITY
// covers: RFC 8489 section 14.5 says attributes after it are ignored, and
// an on-path attacker can append them (#309). Call it only after
// CheckIntegrity succeeded.
func authenticated(m *stun.Message) *stun.Message {
	c := *m
	c.Attributes = m.Covered()
	return &c
}
