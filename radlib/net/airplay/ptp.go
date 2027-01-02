// Parts of this file are translated to Go and changed from src/ap2_ptp.c of
// airplay-cli, Copyright (C) 2024-2026 Music Assistant Contributors,
// Apache-2.0. See NOTICE, section 30.

package airplay

import (
	"encoding/binary"
	hexenc "encoding/hex"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The ports of PTP, where the speakers look for the clock. A program needs
// the system's leave to open ports below 1024.
const (
	ptpEvent   = 319
	ptpGeneral = 320
)

const (
	ptpHeader     = 34
	ptpPortNumber = 0x8005

	ptpSync         = 0x0
	ptpDelayReq     = 0x1
	ptpPdelayReq    = 0x2
	ptpPdelayResp   = 0x3
	ptpFollowUp     = 0x8
	ptpDelayResp    = 0x9
	ptpPdelayFollow = 0xa
	ptpAnnounce     = 0xb
	ptpSignaling    = 0xc

	ptpTwoStep   = 0x0200
	ptpUnicast   = 0x0400
	ptpTimescale = 0x0008

	ptpSyncEvery     = 125 * time.Millisecond
	ptpAnnounceEvery = 8 // syncs
)

// ptpClock is the Sender's clock for speakers that want PTP, in the
// dialect of 802.1AS and sent to each speaker directly. It claims to be the
// best clock around, but some HomePods keep to their own all the same. Those
// are followed: they get the times of the Sender's clock as times of theirs.
// The Sender's clock runs at the rate of the first of them.
type ptpClock struct {
	id             [8]byte
	clk            *clock
	changed        func() // some speaker goes by another clock now; may be nil
	trace          func(string, ...any)
	event, general *net.UDPConn
	toEvent        uint16 // the speakers' ports
	toGeneral      uint16

	mu       sync.Mutex
	peers    map[netip.Addr]*ptpPeer
	stubborn map[netip.Addr]follower // of speakers that left, see ptpPeer
	seq      uint16
	lead     *ptpPeer // the Sender's clock keeps leadBy behind this one's
	leadBy   int64

	done chan struct{}
	idle group
}

type ptpPeer struct {
	addr netip.Addr
	// speakers has the counter of each connected Speaker with this address. An
	// address has one clock, however many there are.
	speakers []*atomic.Int64
	asks     int64   // for the time
	seen     [16]int // messages by type, for the trace

	since     time.Time // when it got to know the clock, or was last lost
	following bool
	stubborn  bool  // it had to be followed before
	asked     int64 // asks when that changed last
	askedAt   time.Duration
	theirs    follower
}

const (
	followAfter = time.Second // without a question for the time
	followLost  = 10 * time.Second
	followQuiet = time.Second     // without a Sync, if it took our clock after all
	askEvery    = 3 * time.Second // at least, by a speaker that took our clock
)

// correction is the correction field of m in ns.
func correction(m []byte) int64 { return int64(binary.BigEndian.Uint64(m[8:])) >> 16 }

// ptpTime reads a time in ns. It is false for one that can't be.
func ptpTime(b []byte) (int64, bool) {
	s := int64(binary.BigEndian.Uint16(b))<<32 | int64(binary.BigEndian.Uint32(b[2:]))
	ns := int64(binary.BigEndian.Uint32(b[6:]))
	return s*1e9 + ns, s < 1<<33 && ns < 1e9
}

// ptpID makes a clock's identity out of a network address, or makes one up.
// It ends in 00 08, as the identity that a HomePod announces for its own does.
func ptpID(mac string) (id [8]byte) {
	b, err := hexenc.DecodeString(strings.ReplaceAll(mac, ":", ""))
	if err != nil || len(b) != 6 {
		b = binary.BigEndian.AppendUint64(nil, rand.Uint64())[:6]
	}
	copy(id[:], b)
	id[7] = 8
	return id
}

// newPTPClock starts a clock on ports 319 and 320, which it closes in the end.
func newPTPClock(id [8]byte, clk *clock, changed func(), trace func(string, ...any), event, general *net.UDPConn) *ptpClock {
	p := &ptpClock{
		id: id, clk: clk, changed: changed, trace: trace, event: event, general: general, toEvent: ptpEvent, toGeneral: ptpGeneral,
		peers: map[netip.Addr]*ptpPeer{}, stubborn: map[netip.Addr]follower{}, done: make(chan struct{}),
	}
	p.idle.Go(func() { p.read(p.event) })
	p.idle.Go(func() { p.read(p.general) })
	p.idle.Go(p.run)
	return p
}

func (p *ptpClock) close() {
	close(p.done)
	_ = p.event.Close()
	_ = p.general.Close()
	p.idle.Wait()
}

// add gives a the clock from now on. Each question for the time that comes
// from it is counted in asks.
func (p *ptpClock) add(a netip.Addr, asks *atomic.Int64) {
	p.mu.Lock()
	peer := p.peers[a.Unmap()]
	if peer == nil {
		f, stubborn := p.stubborn[a.Unmap()]
		if stubborn {
			// Not to be followed before a Sync shows that it is the same.
			f.open, f.old, f.last = false, true, -followQuiet
		}
		peer = &ptpPeer{addr: a.Unmap(), since: time.Now(), stubborn: stubborn, theirs: f}
		p.peers[a.Unmap()] = peer
	}
	peer.speakers = append(peer.speakers, asks)
	p.mu.Unlock()
	p.offer(a)
}

// remove takes back an add with the same arguments.
func (p *ptpClock) remove(a netip.Addr, asks *atomic.Int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a = a.Unmap()
	peer := p.peers[a]
	if peer == nil {
		return
	}
	peer.speakers = slices.DeleteFunc(peer.speakers, func(c *atomic.Int64) bool { return c == asks })
	if len(peer.speakers) > 0 {
		return
	}
	if peer.stubborn {
		// Its clock goes on, so the next time one Sync is enough to know it.
		if len(p.stubborn) >= maxDevices {
			clear(p.stubborn)
		}
		p.stubborn[a] = peer.theirs
	}
	delete(p.peers, a)
}

// offer tells a about the clock at once. Speakers want to hear it twice
// before they take it.
func (p *ptpClock) offer(a netip.Addr) {
	p.sendAnnounce(a)
	p.sendSignaling(a)
	p.sendSync(a)
	time.AfterFunc(150*time.Millisecond, func() { p.sendAnnounce(a) })
}

// line is the clock that a goes by, and what to add to our time for its.
func (p *ptpClock) line(a netip.Addr) (id [8]byte, offset int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if peer := p.peers[a.Unmap()]; peer != nil && peer.following {
		raw := p.clk.raw()
		return peer.theirs.master, int64(raw) + peer.theirs.offset(raw) - p.clk.unix(p.clk.of(raw))
	}
	return p.id, 0
}

// followed reports whether a goes by its own clock.
func (p *ptpClock) followed(a netip.Addr) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	peer := p.peers[a.Unmap()]
	return peer != nil && peer.following
}

// choose decides whether to follow the speaker, or to offer it our clock. A
// speaker that took our clock asks for the time and sends no Syncs.
func (peer *ptpPeer) choose(raw time.Duration) (changed bool) {
	f := &peer.theirs
	if peer.asks != peer.asked {
		peer.asked, peer.askedAt = peer.asks, raw
	}
	asking := peer.askedAt > 0 && raw-peer.askedAt < askEvery
	switch {
	case peer.following && (raw-f.last > followLost || raw-f.last > followQuiet && asking):
		f.reset()
		peer.following, peer.since = false, time.Now()
		return true
	case !peer.following && !asking && (peer.stubborn || time.Since(peer.since) > followAfter) &&
		f.n >= followNeeds && f.master != [8]byte{} && raw-f.last < followQuiet:
		peer.following, peer.stubborn = true, true
		return true
	}
	return false
}

// steerLocked has the Sender's clock run along with that of the speaker that
// is followed longest.
func (p *ptpClock) steerLocked(raw time.Duration) {
	by := func(peer *ptpPeer) int64 {
		return int64(raw) + peer.theirs.offset(raw) - p.clk.unix(p.clk.of(raw))
	}
	if p.lead != nil && (!p.lead.following || p.peers[p.lead.addr] != p.lead) {
		p.lead = nil
		p.clk.steer(raw, 0)
	}
	if p.lead == nil {
		for _, peer := range p.peers {
			if peer.following && (p.lead == nil || peer.since.Before(p.lead.since)) {
				p.lead = peer
			}
		}
		if p.lead != nil {
			p.leadBy = by(p.lead)
		}
		return
	}
	off := by(p.lead) - p.leadBy
	if abs(off) > int64(followJump) { // it was set
		p.leadBy += off
		off = 0
	}
	// What is off is made up for in 10 s, by at most 50 us in each.
	fix := min(max(float64(off)/1e10, -50e-6), 50e-6)
	p.clk.steer(raw, p.lead.theirs.rate+fix)
}

func (p *ptpClock) run() {
	t := time.NewTicker(ptpSyncEvery)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-p.done:
			return
		case <-t.C:
		}
		p.mu.Lock()
		to := make([]netip.Addr, 0, len(p.peers))
		raw, changed := p.clk.raw(), false
		for a, peer := range p.peers {
			if peer.choose(raw) {
				changed = true
				p.trace("clock: following %v: %v, clock %x", a, peer.following, peer.theirs.master)
			}
			if !peer.following {
				to = append(to, a)
			}
		}
		p.steerLocked(raw)
		p.mu.Unlock()
		if changed && p.changed != nil {
			p.changed()
		}
		for _, a := range to {
			if n%ptpAnnounceEvery == 0 {
				p.sendAnnounce(a)
				p.sendSignaling(a)
			}
			p.sendSync(a)
		}
	}
}

func abs(v int64) int64 { return max(v, -v) }

// now is ns since 1970.
func (p *ptpClock) now() uint64 { return uint64(p.clk.unix(p.clk.now())) }

func (p *ptpClock) next() uint16 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seq++
	return p.seq
}

// message starts a message with room for body bytes.
func (p *ptpClock) message(kind byte, body int, flags, seq uint16, interval int8) []byte {
	b := make([]byte, ptpHeader+body)
	b[0] = 0x10 | kind // 1: 802.1AS. Speakers don't listen to plain 1588.
	b[1] = 2
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	binary.BigEndian.PutUint16(b[6:], flags)
	copy(b[20:], p.id[:])
	binary.BigEndian.PutUint16(b[28:], ptpPortNumber)
	binary.BigEndian.PutUint16(b[30:], seq)
	b[32] = 5
	switch kind {
	case ptpSync:
		b[32] = 0
	case ptpFollowUp:
		b[32] = 2
	case ptpDelayResp:
		b[32] = 3
	}
	b[33] = byte(interval)
	return b
}

func putPTPTime(b []byte, ns uint64) {
	s := ns / 1e9
	binary.BigEndian.PutUint16(b, uint16(s>>32))
	binary.BigEndian.PutUint32(b[2:], uint32(s))
	binary.BigEndian.PutUint32(b[6:], uint32(ns%1e9))
}

func (p *ptpClock) sendEvent(a netip.Addr, b []byte) {
	_, _ = p.event.WriteToUDPAddrPort(b, netip.AddrPortFrom(a, p.toEvent))
}

func (p *ptpClock) sendGeneral(a netip.Addr, b []byte) {
	_, _ = p.general.WriteToUDPAddrPort(b, netip.AddrPortFrom(a, p.toGeneral))
}

func (p *ptpClock) sendAnnounce(a netip.Addr) {
	b := p.message(ptpAnnounce, 30+12, ptpUnicast|ptpTimescale, p.next(), 0)
	d := b[ptpHeader:]
	// A better clock than any speaker claims to be, so that ours wins.
	d[13] = 128                                 // priority 1
	d[14] = 6                                   // class: follows a primary source
	d[15] = 0x21                                // within 100 ns
	binary.BigEndian.PutUint16(d[16:], 0x436a)  // variance
	d[18] = 128                                 // priority 2
	copy(d[19:], p.id[:])                       // the master
	d[29] = 0x20                                // source: GPS
	binary.BigEndian.PutUint32(d[30:], 8<<16|8) // path trace, 8 bytes
	copy(d[34:], p.id[:])
	p.sendGeneral(a, b)
}

// sendSignaling sends what Apple's senders send along with an Announce. What
// it means is not known.
func (p *ptpClock) sendSignaling(a netip.Addr) {
	b := p.message(ptpSignaling, 10+26+36, ptpUnicast|ptpTimescale, p.next(), -128)
	d := b[ptpHeader+10:]
	for _, t := range []struct {
		b   []byte
		sub uint32
	}{{d[:26], 1}, {d[26:], 5}} {
		orgTLV(t.b, 0x000d93, t.sub)
		t.b[12], t.b[13] = 3, 1
	}
	p.sendGeneral(a, b)
}

// orgTLV fills b, less its first 4 bytes, with an organization's extension.
func orgTLV(b []byte, org, sub uint32) {
	binary.BigEndian.PutUint16(b, 3)
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-4))
	b[4], b[5], b[6] = byte(org>>16), byte(org>>8), byte(org)
	b[7], b[8], b[9] = byte(sub>>16), byte(sub>>8), byte(sub)
}

func (p *ptpClock) sendSync(a netip.Addr) {
	seq := p.next()
	b := p.message(ptpSync, 10, ptpTwoStep|ptpUnicast|ptpTimescale, seq, -3)
	f := p.message(ptpFollowUp, 10+32+20, ptpUnicast|ptpTimescale, seq, -3)
	orgTLV(f[ptpHeader+10:][:32], 0x0080c2, 1)
	apple := f[ptpHeader+42:]
	orgTLV(apple, 0x000d93, 4)
	copy(apple[10:], p.id[:])
	at := p.now()
	p.sendEvent(a, b)
	putPTPTime(f[ptpHeader:], at)
	p.sendGeneral(a, f)
}

func (p *ptpClock) read(u *net.UDPConn) {
	var b [512]byte
	for {
		n, from, err := u.ReadFromUDPAddrPort(b[:])
		raw := p.clk.raw()
		if err != nil {
			select {
			case <-p.done:
				return
			default:
				time.Sleep(time.Millisecond) // such as an ICMP error of an earlier send
				continue
			}
		}
		p.handle(b[:n], from.Addr().Unmap(), raw)
	}
}

func (p *ptpClock) handle(m []byte, from netip.Addr, raw time.Duration) {
	if len(m) < ptpHeader+10 || m[1]&15 != 2 {
		return
	}
	kind := m[0] & 15
	p.mu.Lock()
	peer := p.peers[from]
	seen := 0
	if peer != nil {
		peer.seen[kind]++
		seen = peer.seen[kind]
		switch kind {
		case ptpSync:
			peer.theirs.sync(binary.BigEndian.Uint16(m[30:]), correction(m), raw)
		case ptpFollowUp:
			if sent, ok := ptpTime(m[ptpHeader:]); ok {
				peer.theirs.followUp(binary.BigEndian.Uint16(m[30:]), sent+correction(m))
			}
		case ptpAnnounce:
			if len(m) >= ptpHeader+30 {
				if id := [8]byte(m[ptpHeader+19:]); id != p.id && id != peer.theirs.master {
					peer.theirs = follower{master: id}
				}
			}
		}
	}
	p.mu.Unlock()
	if peer == nil {
		return
	}
	if seen == 1 || kind == ptpAnnounce && seen <= 5 {
		p.trace("clock: %v sent %s", from, ptpDescribe(m))
	}
	seq := binary.BigEndian.Uint16(m[30:])
	at := uint64(p.clk.unix(p.clk.of(raw)))
	switch kind {
	case ptpDelayReq:
		p.asked(peer)
		r := p.message(ptpDelayResp, 20, ptpUnicast|ptpTimescale, seq, -3)
		copy(r[8:16], m[8:16]) // the correction
		putPTPTime(r[ptpHeader:], at)
		copy(r[ptpHeader+10:], m[20:30])
		p.sendGeneral(from, r)
	case ptpPdelayReq:
		p.asked(peer)
		r := p.message(ptpPdelayResp, 20, ptpTwoStep|ptpUnicast|ptpTimescale, seq, 0x7f)
		putPTPTime(r[ptpHeader:], at)
		copy(r[ptpHeader+10:], m[20:30])
		f := p.message(ptpPdelayFollow, 20, ptpUnicast|ptpTimescale, seq, 0x7f)
		copy(f[8:16], m[8:16])
		copy(f[ptpHeader+10:], m[20:30])
		sent := p.now()
		p.sendEvent(from, r)
		putPTPTime(f[ptpHeader:], sent)
		p.sendGeneral(from, f)
	case ptpSignaling:
		if r := p.grant(m); r != nil {
			p.sendGeneral(from, r)
		}
	}
}

// asked counts a question for the time.
func (p *ptpClock) asked(peer *ptpPeer) {
	settled := false
	p.mu.Lock()
	peer.asks++
	for _, c := range peer.speakers {
		settled = c.Add(1) == settledAsks || settled
	}
	p.mu.Unlock()
	if settled && p.changed != nil {
		p.changed()
	}
}

// grant says yes to all that a speaker wants to have sent: it gets that
// anyway. It is nil when m asks for nothing.
func (p *ptpClock) grant(m []byte) []byte {
	const request, granted = 4, 5
	var out []byte
	for t := m[ptpHeader+10:]; len(t) >= 4 && len(out) < 8*12; {
		n := int(binary.BigEndian.Uint16(t[2:]))
		if n > len(t)-4 {
			break
		}
		if binary.BigEndian.Uint16(t) == request && n >= 6 {
			out = append(out, 0, granted, 0, 8, t[4], t[5], t[6], t[7], t[8], t[9], 0, 1)
		}
		t = t[4+n:]
	}
	if out == nil {
		return nil
	}
	r := p.message(ptpSignaling, 10+len(out), ptpUnicast, p.next(), 0x7f)
	copy(r[ptpHeader:], m[20:30])
	copy(r[ptpHeader+10:], out)
	return r
}

func ptpDescribe(m []byte) string {
	name := map[byte]string{
		ptpSync: "Sync", ptpDelayReq: "Delay_Req", ptpPdelayReq: "Pdelay_Req", ptpFollowUp: "Follow_Up",
		ptpAnnounce: "Announce", ptpSignaling: "Signaling",
	}[m[0]&15]
	if name == "" {
		name = fmt.Sprintf("message %d", m[0]&15)
	}
	if m[0]&15 == ptpAnnounce && len(m) >= ptpHeader+30 {
		d := m[ptpHeader:]
		return fmt.Sprintf("%s: master %x, priority %d/%d, class %d", name, d[19:27], d[13], d[18], d[14])
	}
	return fmt.Sprintf("%s from clock %x", name, m[20:28])
}
