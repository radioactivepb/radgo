// Package turn is a TURN client (RFC 8656). Allocate obtains a relayed
// transport address on a TURN server and returns it as a net.PacketConn:
// writes go to peers through the server and reads return what peers send
// to the relayed address.
//
// The client handles long-term credential authentication (with nonce
// renewal), refreshes the allocation, creates and refreshes permissions
// for the peers it writes to, and binds channels so that data uses the
// four-byte ChannelData framing instead of Send/Data indications. The
// connection to the server can be UDP, TCP or TLS (turns:).
//
// Only UDP relaying is supported (REQUESTED-TRANSPORT UDP), which is what
// WebRTC uses; TCP allocations (RFC 6062) are not.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against a Pion TURN server.
package turn

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/deadline"
	"git.radon.win/radon/radgo/radlib/net/stun"
)

// Config describes a TURN server and credentials.
type Config struct {
	// Server is host:port. The default port is 3478 (5349 for TLS).
	Server string
	// Network is "udp" (default), "tcp" or "tls". "udp4" and "udp6" are
	// also accepted and restrict the address family of the server lookup and socket.
	Network string
	// TLSConfig is used for "tls". ServerName defaults to Server's host.
	TLSConfig *tls.Config
	// Username and Password are long-term credentials.
	Username, Password string
	// Software, if set, is sent in the SOFTWARE attribute.
	Software string
	// Lifetime requested for the allocation; 0 lets the server choose
	// (usually 10 minutes).
	Lifetime time.Duration
	// PacketConn, if set, is used instead of dialing for "udp". The relay
	// owns its reads from then on and Relay.Close closes it.
	PacketConn net.PacketConn
	// Conn, if set, is used instead of dialing for "tcp" and "tls". It is
	// used as is (no TLS handshake is added, even for "tls") and Relay.Close
	// closes it.
	Conn net.Conn
}

// Errors.
var (
	ErrClosed = errors.New("turn: allocation closed")
	ErrAuth   = errors.New("turn: authentication failed")
)

// errTooLarge is returned by WriteTo for a payload whose length does not fit
// the 16-bit length of a ChannelData message or STUN message.
var errTooLarge = errors.New("turn: payload too large for one TURN message")

// Relay is a TURN allocation used as a net.PacketConn. Addresses passed to
// WriteTo and returned by ReadFrom are peer addresses (*net.UDPAddr).
type Relay struct {
	cfg     Config
	tr      stun.Transactor
	send    func([]byte) error
	closeFn func() error
	stream  bool
	local   net.Addr

	relayed netip.AddrPort
	mapped  netip.AddrPort
	server  net.Addr

	authMu sync.Mutex
	realm  string
	nonce  string
	key    []byte

	mu       sync.Mutex
	perms    map[netip.Addr]*perm
	channels map[netip.AddrPort]*channel
	byNum    map[uint16]*channel
	nextChan uint16
	lifetime time.Duration
	closed   bool

	in       chan packet
	done     chan struct{}
	closeErr error
	rd       deadline.Timer
	wd       deadline.Timer
	wg       sync.WaitGroup
}

type perm struct {
	expires time.Time
	ready   chan struct{}
	err     error
}

type channel struct {
	num     uint16
	peer    netip.AddrPort
	bound   bool
	pending bool
	expires time.Time
}

type packet struct {
	data []byte
	from netip.AddrPort
}

// Allocate connects to the server and creates an allocation.
func Allocate(ctx context.Context, cfg Config) (*Relay, error) {
	r := &Relay{
		cfg:      cfg,
		perms:    make(map[netip.Addr]*perm),
		channels: make(map[netip.AddrPort]*channel),
		byNum:    make(map[uint16]*channel),
		nextChan: 0x4000,
		in:       make(chan packet, 256),
		done:     make(chan struct{}),
	}
	if err := r.connect(ctx); err != nil {
		return nil, err
	}
	if err := r.allocate(ctx); err != nil {
		r.closeFn()
		return nil, err
	}
	r.wg.Add(1)
	go r.maintain()
	return r, nil
}

func (r *Relay) connect(ctx context.Context) error {
	network := r.cfg.Network
	if network == "" {
		network = "udp"
	}
	host, port, err := net.SplitHostPort(r.cfg.Server)
	if err != nil {
		host, port = r.cfg.Server, "3478"
		if network == "tls" {
			port = "5349"
		}
	}
	addr := net.JoinHostPort(host, port)
	switch network {
	case "udp", "udp4", "udp6":
		pc := r.cfg.PacketConn
		raddr, err := net.ResolveUDPAddr(network, addr)
		if err != nil {
			return err
		}
		if pc == nil {
			pc, err = net.ListenUDP(network, nil)
			if err != nil {
				return err
			}
		}
		r.server = raddr
		r.local = pc.LocalAddr()
		r.send = func(b []byte) error {
			_, err := pc.WriteTo(b, raddr)
			return err
		}
		r.closeFn = pc.Close
		r.wg.Add(1)
		go r.readPackets(pc, raddr)
	case "tcp", "tls":
		c := r.cfg.Conn
		if c == nil {
			var d net.Dialer
			c, err = d.DialContext(ctx, "tcp", addr)
			if err != nil {
				return err
			}
			if network == "tls" {
				tc := r.cfg.TLSConfig.Clone()
				if tc == nil {
					tc = &tls.Config{}
				}
				if tc.ServerName == "" {
					tc.ServerName = host
				}
				t := tls.Client(c, tc)
				if err := t.HandshakeContext(ctx); err != nil {
					c.Close()
					return err
				}
				c = t
			}
		}
		r.server = c.RemoteAddr()
		r.local = c.LocalAddr()
		r.stream = true
		r.tr.Rc = 1
		r.tr.RTO = 39500 * time.Millisecond / 16
		var wmu sync.Mutex
		r.send = func(b []byte) error {
			wmu.Lock()
			defer wmu.Unlock()
			_, err := c.Write(b)
			return err
		}
		r.closeFn = c.Close
		r.wg.Add(1)
		go r.readStream(c)
	default:
		return fmt.Errorf("turn: unknown network %q", network)
	}
	return nil
}

func (r *Relay) readPackets(pc net.PacketConn, server *net.UDPAddr) {
	defer r.wg.Done()
	buf := make([]byte, 65536)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			r.fail(err)
			return
		}
		if ua, ok := from.(*net.UDPAddr); !ok || !ua.IP.Equal(server.IP) || ua.Port != server.Port {
			continue
		}
		r.handle(buf[:n])
	}
}

func (r *Relay) readStream(c net.Conn) {
	defer r.wg.Done()
	var hdr [4]byte
	// The largest frame is a STUN message: a 20-byte header plus a 16-bit
	// length (ChannelData is at most 4+65536 after padding).
	buf := make([]byte, stun.HeaderSize+0xffff)
	for {
		if _, err := io.ReadFull(c, hdr[:]); err != nil {
			r.fail(err)
			return
		}
		var n int
		if hdr[0]&0xc0 == 0x40 {
			// ChannelData, padded to four bytes over streams.
			n = 4 + (int(binary.BigEndian.Uint16(hdr[2:]))+3)&^3
		} else {
			n, _ = stun.MessageLength(hdr[:])
		}
		copy(buf, hdr[:])
		if _, err := io.ReadFull(c, buf[4:n]); err != nil {
			r.fail(err)
			return
		}
		r.handle(buf[:n])
	}
}

func (r *Relay) fail(err error) {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		r.closeErr = err
		close(r.done)
	}
	r.mu.Unlock()
}

// handle processes one datagram or frame from the server.
func (r *Relay) handle(b []byte) {
	if len(b) >= 4 && b[0]&0xc0 == 0x40 {
		num := binary.BigEndian.Uint16(b)
		n := int(binary.BigEndian.Uint16(b[2:]))
		if 4+n > len(b) {
			return
		}
		r.mu.Lock()
		ch := r.byNum[num]
		r.mu.Unlock()
		if ch == nil {
			return
		}
		r.deliver(b[4:4+n], ch.peer)
		return
	}
	m, err := stun.Parse(b)
	if err != nil {
		return
	}
	if m.Type == (stun.Type{Method: stun.MethodData, Class: stun.ClassIndication}) {
		peer, err := m.XORAddress(stun.AttrXORPeerAddress)
		if err != nil {
			return
		}
		data, ok := m.Get(stun.AttrData)
		if !ok {
			return
		}
		r.deliver(data, peer)
		return
	}
	r.tr.Deliver(m)
}

func (r *Relay) deliver(data []byte, from netip.AddrPort) {
	p := packet{append([]byte(nil), data...), from}
	select {
	case r.in <- p:
	default:
		// Queue full: drop, as a UDP socket would.
	}
}

// request sends an authenticated request built by build, handling 401 and
// 438 by updating realm and nonce and retrying once each.
func (r *Relay) request(ctx context.Context, method stun.Method, build func(*stun.Builder)) (*stun.Message, error) {
	for attempt := 0; attempt < 3; attempt++ {
		b := stun.NewRequest(method)
		if r.cfg.Software != "" {
			b.AddString(stun.AttrSoftware, r.cfg.Software)
		}
		build(b)
		r.authMu.Lock()
		key, realm, nonce := r.key, r.realm, r.nonce
		r.authMu.Unlock()
		if key != nil {
			b.AddString(stun.AttrUsername, r.cfg.Username)
			b.AddString(stun.AttrRealm, realm)
			b.AddString(stun.AttrNonce, nonce)
			b.AddIntegrity(key)
		}
		b.AddFingerprint()
		resp, err := r.tr.Do(ctx, b.Bytes(), r.send)
		if err != nil {
			return nil, err
		}
		if resp.Type.Class == stun.ClassSuccess {
			// An authenticated request's success response must carry a
			// valid MESSAGE-INTEGRITY (RFC 8489 9.2.5); one without it,
			// or with only MESSAGE-INTEGRITY-SHA256, is rejected (#316).
			if key != nil {
				if !resp.Has(stun.AttrMessageIntegrity) {
					return nil, stun.ErrIntegrity
				}
				if err := resp.CheckIntegrity(key); err != nil {
					return nil, err
				}
			}
			return resp, nil
		}
		e, err := resp.Error()
		if err != nil {
			return nil, stun.ErrMalformed
		}
		switch e.Code {
		case stun.CodeUnauthorized:
			if key != nil && attempt > 0 {
				return nil, ErrAuth
			}
			fallthrough
		case stun.CodeStaleNonce:
			realmV, ok1 := resp.String(stun.AttrRealm)
			nonceV, ok2 := resp.String(stun.AttrNonce)
			if !ok2 || (!ok1 && realm == "") {
				return nil, e
			}
			r.authMu.Lock()
			if ok1 {
				r.realm = realmV
			}
			r.nonce = nonceV
			r.key = stun.LongTermKey(r.cfg.Username, r.realm, r.cfg.Password)
			r.authMu.Unlock()
			continue
		}
		return nil, e
	}
	return nil, ErrAuth
}

func (r *Relay) allocate(ctx context.Context) error {
	resp, err := r.request(ctx, stun.MethodAllocate, func(b *stun.Builder) {
		b.AddRequestedTransport(17)
		if r.cfg.Lifetime > 0 {
			b.AddUint32(stun.AttrLifetime, uint32(r.cfg.Lifetime/time.Second))
		}
		b.AddFlag(stun.AttrDontFragment)
	})
	if err != nil {
		// Some servers reject DONT-FRAGMENT with 420; retry without.
		var e *stun.ErrorCode
		if errors.As(err, &e) && e.Code == stun.CodeUnknownAttribute {
			resp, err = r.request(ctx, stun.MethodAllocate, func(b *stun.Builder) {
				b.AddRequestedTransport(17)
			})
		}
		if err != nil {
			return err
		}
	}
	if r.relayed, err = resp.XORAddress(stun.AttrXORRelayedAddress); err != nil {
		return err
	}
	r.mapped, _ = resp.XORAddress(stun.AttrXORMappedAddress)
	lt, err := resp.Uint32(stun.AttrLifetime)
	if err != nil {
		lt = 600
	}
	r.lifetime = time.Duration(lt) * time.Second
	return nil
}

// RelayedAddr returns the relayed transport address peers send to.
func (r *Relay) RelayedAddr() netip.AddrPort { return r.relayed }

// MappedAddr returns the server-reflexive address the server reported
// (XOR-MAPPED-ADDRESS), if any.
func (r *Relay) MappedAddr() netip.AddrPort { return r.mapped }

// LocalAddr returns the relayed address as a *net.UDPAddr.
func (r *Relay) LocalAddr() net.Addr { return net.UDPAddrFromAddrPort(r.relayed) }

// ServerAddr returns the TURN server's address.
func (r *Relay) ServerAddr() net.Addr { return r.server }

// maintain refreshes the allocation, permissions and channels.
func (r *Relay) maintain() {
	defer r.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	next := time.Now().Add(r.refreshIn())
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
		}
		now := time.Now()
		if now.After(next) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			resp, err := r.request(ctx, stun.MethodRefresh, func(b *stun.Builder) {
				if r.cfg.Lifetime > 0 {
					b.AddUint32(stun.AttrLifetime, uint32(r.cfg.Lifetime/time.Second))
				}
			})
			cancel()
			if err == nil {
				if lt, err := resp.Uint32(stun.AttrLifetime); err == nil {
					r.mu.Lock()
					r.lifetime = time.Duration(lt) * time.Second
					r.mu.Unlock()
				}
				next = now.Add(r.refreshIn())
			} else {
				next = now.Add(10 * time.Second)
			}
		}
		r.refreshPermissions(now)
	}
}

func (r *Relay) refreshIn() time.Duration {
	r.mu.Lock()
	lt := r.lifetime
	r.mu.Unlock()
	if lt > 2*time.Minute {
		return lt - time.Minute
	}
	return lt / 2
}

// Permissions last 5 minutes and channels 10; refresh a minute early.
const (
	permLifetime    = 5 * time.Minute
	channelLifetime = 10 * time.Minute
)

func (r *Relay) refreshPermissions(now time.Time) {
	r.mu.Lock()
	var ps []netip.Addr
	for ip, p := range r.perms {
		if p.err == nil && now.Add(time.Minute+15*time.Second).After(p.expires) {
			ps = append(ps, ip)
		}
	}
	var cs []*channel
	for _, c := range r.channels {
		if c.bound && now.Add(time.Minute+15*time.Second).After(c.expires) {
			cs = append(cs, c)
		}
	}
	r.mu.Unlock()
	for _, c := range cs {
		r.bindChannel(c)
	}
	if len(ps) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := r.request(ctx, stun.MethodCreatePermission, func(b *stun.Builder) {
			for _, ip := range ps {
				b.AddXORAddress(stun.AttrXORPeerAddress, netip.AddrPortFrom(ip, 0))
			}
		})
		cancel()
		if err == nil {
			r.mu.Lock()
			for _, ip := range ps {
				if p := r.perms[ip]; p != nil {
					p.expires = now.Add(permLifetime)
				}
			}
			r.mu.Unlock()
		}
	}
}

// CreatePermission installs a permission for peer's IP address so the
// server relays its packets to us. WriteTo does this automatically; call
// it to receive from a peer before writing to it (as ICE does for remote
// candidates).
func (r *Relay) CreatePermission(ctx context.Context, peer netip.Addr) error {
	peer = peer.Unmap()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	p := r.perms[peer]
	if p != nil {
		r.mu.Unlock()
		select {
		case <-p.ready:
			return p.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p = &perm{ready: make(chan struct{})}
	r.perms[peer] = p
	r.mu.Unlock()
	_, err := r.request(ctx, stun.MethodCreatePermission, func(b *stun.Builder) {
		b.AddXORAddress(stun.AttrXORPeerAddress, netip.AddrPortFrom(peer, 0))
	})
	r.mu.Lock()
	p.err = err
	p.expires = time.Now().Add(permLifetime)
	if err != nil {
		delete(r.perms, peer)
	}
	r.mu.Unlock()
	close(p.ready)
	return err
}

func (r *Relay) bindChannel(c *channel) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := r.request(ctx, stun.MethodChannelBind, func(b *stun.Builder) {
		b.AddChannelNumber(c.num)
		b.AddXORAddress(stun.AttrXORPeerAddress, c.peer)
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	c.pending = false
	if err == nil {
		c.bound = true
		c.expires = time.Now().Add(channelLifetime)
		if p := r.perms[c.peer.Addr()]; p != nil {
			p.expires = time.Now().Add(permLifetime)
		}
	}
}

// WriteTo sends p to the peer at addr (a *net.UDPAddr) through the relay.
// A p too long for one ChannelData message or Send indication (both carry
// a 16-bit length, so at most 65535 bytes, a little less for a Send
// indication) is rejected with an error and nothing is sent.
func (r *Relay) WriteTo(p []byte, addr net.Addr) (int, error) {
	ua, ok := addr.(*net.UDPAddr)
	if !ok {
		return 0, fmt.Errorf("turn: unsupported address %T", addr)
	}
	if len(p) > 0xffff {
		return 0, errTooLarge
	}
	peer := ua.AddrPort()
	peer = netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-r.wd.Done():
			cancel()
		case <-r.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := r.CreatePermission(ctx, peer.Addr()); err != nil {
		if ctx.Err() != nil {
			select {
			case <-r.done:
				return 0, ErrClosed
			default:
				return 0, deadline.Error{}
			}
		}
		return 0, err
	}
	r.mu.Lock()
	c := r.channels[peer]
	if c == nil && r.nextChan <= 0x4FFF {
		c = &channel{num: r.nextChan, peer: peer}
		r.nextChan++
		r.channels[peer] = c
		r.byNum[c.num] = c
	}
	bound := c != nil && c.bound
	if c != nil && !c.bound && !c.pending {
		c.pending = true
		go r.bindChannel(c)
	}
	r.mu.Unlock()
	if bound {
		n := 4 + len(p)
		if r.stream {
			n = (n + 3) &^ 3
		}
		b := make([]byte, n)
		binary.BigEndian.PutUint16(b, c.num)
		binary.BigEndian.PutUint16(b[2:], uint16(len(p)))
		copy(b[4:], p)
		return len(p), r.send(b)
	}
	msg := stun.New(stun.Type{Method: stun.MethodSend, Class: stun.ClassIndication}, stun.NewTransactionID()).
		AddXORAddress(stun.AttrXORPeerAddress, peer).
		Add(stun.AttrData, p).Bytes()
	if len(msg)-stun.HeaderSize > 0xffff {
		return 0, errTooLarge
	}
	return len(p), r.send(msg)
}

// ReadFrom reads the next packet a peer sent to the relayed address. If p is
// shorter than the packet the rest is discarded. The relay queues up to 256
// received packets; when the queue is full, new ones are dropped, as a UDP
// socket would.
func (r *Relay) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case pk := <-r.in:
		n := copy(p, pk.data)
		return n, net.UDPAddrFromAddrPort(pk.from), nil
	case <-r.done:
		return 0, nil, r.err()
	case <-r.rd.Done():
		return 0, nil, deadline.Error{}
	}
}

func (r *Relay) err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closeErr != nil {
		return r.closeErr
	}
	return ErrClosed
}

// SetDeadline sets read and write deadlines.
func (r *Relay) SetDeadline(t time.Time) error {
	r.rd.Set(t)
	r.wd.Set(t)
	return nil
}

// SetReadDeadline sets the read deadline.
func (r *Relay) SetReadDeadline(t time.Time) error { r.rd.Set(t); return nil }

// SetWriteDeadline sets the write deadline (it bounds permission setup).
func (r *Relay) SetWriteDeadline(t time.Time) error { r.wd.Set(t); return nil }

// Close deletes the allocation (Refresh with lifetime 0, waiting at most 2
// seconds for the answer) and closes the connection to the server.
func (r *Relay) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.closeFn()
		r.wg.Wait()
		return nil
	}
	r.mu.Unlock()
	// The 2-second context bounds retransmissions. Do not change r.tr's
	// fields here: maintain or a bindChannel goroutine may be inside
	// r.tr.Do, which reads them.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	r.request(ctx, stun.MethodRefresh, func(b *stun.Builder) {
		b.AddUint32(stun.AttrLifetime, 0)
	})
	cancel()
	r.fail(ErrClosed)
	err := r.closeFn()
	r.wg.Wait()
	return err
}
