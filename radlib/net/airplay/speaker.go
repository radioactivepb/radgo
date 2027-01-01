// Parts of this file are translated to Go and changed from src/ap2_client.c of
// airplay-cli, Copyright (C) 2024-2026 Music Assistant Contributors,
// Apache-2.0. See NOTICE, section 30.

package airplay

import (
	"bufio"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
	"git.radon.win/radon/radgo/radlib/encoding/uuid"
)

const feedbackEvery = 2 * time.Second // else the speaker hangs up

// Speaker is a connected speaker, as Sender.Connect makes it. Its methods are
// safe for concurrent use.
type Speaker struct {
	dev Device
	s   *Sender
	c   *control

	aead   cipher.AEAD
	audio  *net.UDPConn // of a realtime stream
	data   net.Conn     // of a buffered stream
	ctl    *net.UDPConn
	timing *net.UDPConn
	events net.Conn
	ctlTo  netip.AddrPort
	from   map[netip.Addr]bool // whose UDP packets count; others are strangers
	timeTo netip.AddrPort      // where the speaker asks the time from, if it told

	clock *ptpClock // nil: the speaker follows NTP
	addr  netip.Addr

	hist history  // of a realtime stream
	buf  buffered // of a buffered stream

	asks chan struct{} // there is something for serve to do
	wake chan struct{} // there may be something to send
	want struct {
		sync.Mutex
		volume     float64
		setVolume  bool
		flush      bool
		flushSeq   uint16
		flushFrame uint32
	}
	flushed                    atomic.Bool  // since the last sync packet
	clockAsks                  atomic.Int64 // of the clock in use, NTP or PTP
	resent, missed, late, sent atomic.Int64

	quit    chan struct{} // ends serve
	stop    context.CancelFunc
	ctx     context.Context
	running group
	once    sync.Once
}

// Device is the speaker's Device.
func (sp *Speaker) Device() Device { return sp.dev }

// Stats is how a speaker's stream has gone so far. It tells what was sent,
// and not whether the speaker plays it.
type Stats struct {
	Buffered bool // the kind of stream
	// Sent counts the packets, of 8 ms each. A realtime stream has silence
	// in packets too.
	Sent int64
	// Resent counts the packets that the speaker missed and got again, and
	// Missed those that it asked for too late.
	Resent, Missed int64
	// Late counts how often this computer was too slow to send in time.
	Late int64
}

// Stats returns the numbers up to now.
func (sp *Speaker) Stats() Stats {
	return Stats{Buffered: sp.data != nil, Sent: sp.sent.Load(), Resent: sp.resent.Load(), Missed: sp.missed.Load(), Late: sp.late.Load()}
}

// Timed reports whether the speaker and this computer agree on a clock.
// Without one it plays nothing. Connect waits for it for up to 2 s; if it is
// false later, a firewall on this computer is the usual reason. Shairport
// Sync never asks, so with PTP it is true without proof.
func (sp *Speaker) Timed() bool {
	return sp.silentClock() || sp.clockAsks.Load() > 0 || sp.clock != nil && sp.clock.followed(sp.addr)
}

// silentClock reports whether there is no telling if the speaker has the clock.
func (sp *Speaker) silentClock() bool { return sp.clock != nil && sp.dev.shairport() }

// Clock says in English by what clock the speaker plays, for finding faults.
func (sp *Speaker) Clock() string {
	asks := sp.clockAsks.Load()
	switch {
	case sp.clock == nil && asks > 0:
		return "it follows this computer's clock (NTP)"
	case sp.clock == nil:
		return "it never asked for the time (NTP)"
	}
	if sp.clock.followed(sp.addr) {
		id, off := sp.clock.line(sp.addr)
		return fmt.Sprintf("it plays by its own clock %x, %v ahead (PTP)", id, time.Duration(off).Round(time.Microsecond))
	}
	if asks > 0 {
		return "it follows this computer's clock (PTP)"
	}
	if sp.silentClock() {
		return "it takes this computer's clock without asking for the time (PTP)"
	}
	return "it neither took this computer's clock nor told its own (PTP)"
}

func connect(ctx context.Context, s *Sender, d Device, peer *homekit.Peer, volume float64) (_ *Speaker, err error) {
	c, err := dialControl(ctx, d)
	if err != nil {
		return nil, err
	}
	c.trace = s.trace
	s.trace("%s: connected from %v to %v", d.Name, c.conn.LocalAddr(), c.conn.RemoteAddr())
	sp := &Speaker{dev: d, s: s, c: c, asks: make(chan struct{}, 1), wake: make(chan struct{}, 1), quit: make(chan struct{})}
	sp.ctx, sp.stop = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			sp.hangUp()
		}
	}()
	if err := authorize(ctx, c, d, s.id, peer); err != nil {
		return nil, err
	}

	remote := c.conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
	local := c.conn.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
	listen := listenUDP
	if sp.ctl, err = listen(); err != nil {
		return nil, err
	}
	if sp.timing, err = listen(); err != nil {
		return nil, err
	}
	sp.addr = remote
	sp.from = map[netip.Addr]bool{remote: true}
	for _, a := range d.addrs() {
		sp.from[a.Addr().WithZone("")] = true
	}
	var noPTP error
	if d.Features&featPTP != 0 {
		if sp.clock, noPTP = s.clockPTP(); noPTP != nil {
			s.trace("no PTP: %v", noPTP)
			if errors.Is(noPTP, ErrClosed) {
				return nil, noPTP
			}
			if d.Kind() == HomePod {
				return nil, fmt.Errorf("%w: %w", ErrClockPorts, noPTP) // it won't take NTP
			}
		} else {
			// Now, so that the speaker knows the clock when it is told to use it.
			sp.clock.add(remote, &sp.clockAsks)
		}
	}
	s.trace("PTP %v, control on %v, time on %v", sp.clock != nil, sp.ctl.LocalAddr(), sp.timing.LocalAddr())
	// The speaker asks for the time while it sets up, so answer now.
	sp.running.Go(sp.answerTime)

	var r [4]byte
	rand.Read(r[:])
	session := binary.BigEndian.Uint32(r[:])
	host := local.WithZone("").String()
	if local.Is6() {
		host = "[" + host + "]"
	}
	c.url = fmt.Sprintf("rtsp://%s/%d", host, session)

	var first struct {
		EventPort  uint16 `plist:"eventPort"`
		TimingPort uint16 `plist:"timingPort"`
	}
	port := func(u *net.UDPConn) int { return u.LocalAddr().(*net.UDPAddr).Port }
	// Some speakers hold this answer back until they were told the time.
	setup := map[string]any{
		"deviceID":                 s.id.ID,
		"macAddress":               s.id.ID,
		"name":                     s.opt.Name,
		"sessionUUID":              strings.ToUpper(uuid.NewV4().String()),
		"sourceVersion":            sourceVersion,
		"isMultiSelectAirPlay":     true,
		"groupContainsGroupLeader": false,
		"senderSupportsRelay":      false,
		"statsCollectionEnabled":   false,
	}
	var us map[string]any
	if sp.clock != nil {
		us = timingPeer(local, sp.clock)
		setup["timingProtocol"] = "PTP"
		setup["groupUUID"] = strings.ToUpper(uuid.NewV4().String())
		setup["timingPeerInfo"] = us
		setup["timingPeerList"] = []any{us}
	} else {
		setup["timingProtocol"] = "NTP"
		setup["timingPort"] = port(sp.timing)
	}
	err = c.doPlist(ctx, "SETUP", "", setup, &first)
	if timedOut(err) && sp.clock == nil && sp.clockAsks.Load() == 0 {
		return nil, fmt.Errorf("%w: %v", ErrBlocked, err) // not ErrUnreachable
	}
	if err != nil {
		return nil, fmt.Errorf("opening the session: %w (the speaker asked for the time %d times)", err, sp.clockAsks.Load())
	}
	s.trace("event port %d, time port %d", first.EventPort, first.TimingPort)
	if first.TimingPort != 0 {
		sp.timeTo = netip.AddrPortFrom(remote, first.TimingPort)
		sp.openFirewall()
	}
	if first.EventPort != 0 {
		// Speakers answer nothing more before this connection is there.
		ev, err := dialEvents(ctx, netip.AddrPortFrom(remote, first.EventPort))
		s.trace("event connection: %v", err)
		if err == nil { // else go on: the speaker may do without
			sp.events = ev
			sp.running.Go(func() { sp.answerEvents(c.session.Conn(ev, homekit.AirPlayEvents)) })
		}
	}
	// Before the stream, as other makers' speakers may stay silent else.
	if _, err = c.do(ctx, "RECORD", "", "", nil); err != nil {
		return nil, err
	}

	if err := sp.openStream(ctx, session, remote, noPTP); err != nil {
		return nil, err
	}
	var se *statusError
	if sp.clock != nil {
		if err := sp.sendPeers(ctx, us, local); err != nil && !errors.As(err, &se) {
			return nil, err
		}
		sp.clock.offer(remote)
	}
	// Last, so that a speaker that couldn't be set up keeps its volume.
	if err := sp.sendVolume(ctx, volume); err != nil {
		if !errors.As(err, &se) {
			return nil, err
		}
	}
	if err := sp.settle(ctx); err != nil {
		return nil, err
	}
	return sp, nil
}

const (
	// settledAsks is how many questions for the time a speaker asks until it
	// surely knows our clock. A HomePod asks 8 in a second. In 14 tries it
	// swallowed an anchor up to 260 ms after the first question, and played
	// from 280 ms on.
	settledAsks = 5
	settleWait  = 2 * time.Second
)

// settled reports whether the speaker knows the clock that it is told times
// in.
func (sp *Speaker) settled() bool {
	return sp.clock == nil || sp.silentClock() || sp.clockAsks.Load() >= settledAsks || sp.clock.followed(sp.addr)
}

// settle waits for that. A HomePod says yes to the anchor of a clock that it
// doesn't know yet, and then plays nothing until the next one. The error is
// only ctx's: without a clock Timed tells.
func (sp *Speaker) settle(ctx context.Context) error {
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for began := time.Now(); !sp.settled(); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		if time.Since(began) > settleWait {
			sp.s.trace("%s: no clock after %v", sp.dev.Name, settleWait)
			return nil
		}
	}
	return nil
}

// openStream sets up the stream, a buffered one if that is wanted and the
// speaker takes it.
func (sp *Speaker) openStream(ctx context.Context, session uint32, remote netip.Addr, noPTP error) (err error) {
	key := make([]byte, chacha20poly1305.KeySize)
	rand.Read(key)
	if sp.aead, err = chacha20poly1305.New(key); err != nil {
		return err
	}
	if k := sp.s.opt.Stream; sp.clock != nil && sp.dev.Features&featBuffered != 0 &&
		!sp.dev.shairport() &&
		(k == BufferedStream || k == AutoStream && !sp.s.opt.Live && sp.dev.Kind() != OtherDevice) {
		port, _, err := sp.setupStream(ctx, typeBuffered, session, key)
		var refused *statusError
		if err == nil {
			dl := net.Dialer{Timeout: dialWait}
			if sp.data, err = dl.DialContext(ctx, "tcp", netip.AddrPortFrom(remote, port).String()); err != nil {
				return fmt.Errorf("%w: %w", ErrUnreachable, err)
			}
			// Not much more than the speaker takes, so that a jump isn't
			// held up by what is on its way.
			_ = sp.data.(*net.TCPConn).SetWriteBuffer(64 << 10)
			return nil
		} else if !errors.As(err, &refused) {
			return err
		}
		sp.s.trace("no buffered stream: %v", err)
	}
	data, control, err := sp.setupStream(ctx, typeRealtime, session, key)
	if timedOut(err) && noPTP != nil {
		return fmt.Errorf("%w: %w", ErrClockPorts, noPTP)
	}
	if err != nil {
		return err
	}
	if sp.audio, err = net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(remote, data))); err != nil {
		return err
	}
	_ = sp.audio.SetWriteBuffer(256 << 10)
	if control != 0 {
		sp.ctlTo = netip.AddrPortFrom(remote, control)
	}
	return nil
}

// The kinds of stream.
const (
	typeRealtime = 96
	typeBuffered = 103
)

func (sp *Speaker) setupStream(ctx context.Context, kind int, session uint32, key []byte) (data, control uint16, err error) {
	var answer struct {
		Streams []struct {
			DataPort    uint16 `plist:"dataPort"`
			ControlPort uint16 `plist:"controlPort"`
			// How long the speaker needs from getting to playing a packet.
			Render int64 `plist:"arrivalToRenderLatencyMs"`
			Buffer int64 `plist:"audioBufferSize"`
		} `plist:"streams"`
	}
	st := map[string]any{
		"type":                    kind,
		"ct":                      2, // ALAC
		"audioFormat":             formatALAC,
		"audioMode":               "default",
		"spf":                     packetFrames,
		"sr":                      SampleRate,
		"shk":                     key,
		"controlPort":             sp.ctl.LocalAddr().(*net.UDPAddr).Port,
		"isMedia":                 true,
		"supportsDynamicStreamID": false,
		"streamConnectionID":      int64(session),
	}
	if kind == typeRealtime { // the anchor says it for a buffered stream
		st["latencyMin"], st["latencyMax"] = SampleRate/4, SampleRate*2
	}
	err = sp.c.doPlist(ctx, "SETUP", "", map[string]any{"streams": []any{st}}, &answer)
	if err != nil {
		return 0, 0, fmt.Errorf("opening the stream: %w (the speaker asked for the time %d times)", err, sp.clockAsks.Load())
	}
	if len(answer.Streams) == 0 || answer.Streams[0].DataPort == 0 {
		return 0, 0, fmt.Errorf("%w: no port for the sound", ErrProtocol)
	}
	got := answer.Streams[0]
	sp.s.trace("stream %d: data port %d, control port %d, needs %d ms, holds %d bytes", kind, got.DataPort, got.ControlPort, got.Render, got.Buffer)
	return got.DataPort, got.ControlPort, nil
}

// formatALAC is 44.1 kHz, 16 bit, stereo.
const formatALAC = 0x40000

// timingPeer describes who takes part in the timing. Clock is nil for the
// speaker, whose clock isn't known.
func timingPeer(a netip.Addr, clock *ptpClock) map[string]any {
	m := map[string]any{
		"ID":                                strings.ToUpper(uuid.NewV4().String()),
		"DeviceType":                        0,
		"SupportsClockPortMatchingOverride": false,
		"Addresses":                         []any{a.WithZone("").String()},
	}
	if clock != nil {
		m["ClockID"] = int64(binary.BigEndian.Uint64(clock.id[:]))
	}
	return m
}

// sendPeers names those who take part in the timing. Apple's devices get the
// newer form: with the older one, the HomePod mini 2 ignores the clock.
func (sp *Speaker) sendPeers(ctx context.Context, us map[string]any, local netip.Addr) error {
	const path = "" // the session
	if sp.dev.Kind() == OtherDevice {
		return sp.c.doPlist(ctx, "SETPEERS", path, []any{sp.addr.WithZone("").String(), local.WithZone("").String()}, nil)
	}
	return sp.c.doPlist(ctx, "SETPEERSX", path, []any{us, timingPeer(sp.addr, nil)}, nil)
}

// Speakers send to this computer on UDP ports FirstPort to LastPort, so that
// a firewall can let them in. PTP has ports 319 and 320 besides. When all are
// taken, others are used.
const (
	FirstPort = 6001
	LastPort  = 6032
)

// listenIP is where listenUDP listens; nil is all addresses. The tests listen
// on this computer alone, so that Windows doesn't ask about its firewall.
var listenIP net.IP

// listenUDP takes the first free port. It listens on all addresses, as a
// speaker that was reached over IPv4 may still use IPv6.
func listenUDP() (*net.UDPConn, error) {
	for p := FirstPort; p <= LastPort; p++ {
		if u, err := net.ListenUDP("udp", &net.UDPAddr{IP: listenIP, Port: p}); err == nil {
			return u, nil
		}
	}
	return net.ListenUDP("udp", &net.UDPAddr{IP: listenIP})
}

// dialEvents connects to the port for events, which a speaker may name
// a moment before it listens there.
func dialEvents(ctx context.Context, to netip.AddrPort) (c net.Conn, err error) {
	dl := net.Dialer{Timeout: 3 * time.Second}
	for range 5 {
		if c, err = dl.DialContext(ctx, "tcp", to.String()); err == nil || timedOut(err) {
			return c, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil, err
}

func timedOut(err error) bool {
	var t net.Error
	return errors.As(err, &t) && t.Timeout()
}

func (sp *Speaker) start() {
	sp.running.Go(sp.serve)
	if sp.data != nil {
		sp.ask() // for an anchor: the sound may be running already
		sp.running.Go(sp.sendBuffered)
	} else {
		sp.running.Go(sp.answerControl)
		sp.running.Go(sp.sendRealtime)
	}
}

func (sp *Speaker) wakeUp() {
	select {
	case sp.wake <- struct{}{}:
	default:
	}
}

// answerTime answers the speaker's questions for the time.
func (sp *Speaker) answerTime() {
	var b [64]byte
	for {
		n, from, err := sp.timing.ReadFromUDPAddrPort(b[:])
		if err != nil {
			if sp.ctx.Err() != nil {
				return
			}
			time.Sleep(time.Millisecond) // such as an ICMP error of an earlier send
			continue
		}
		got := sp.s.clk.ntp(sp.s.clk.now())
		if !sp.knows(from) {
			continue
		}
		if sp.clockAsks.Load() < 3 {
			sp.s.trace("%d bytes from %v at the time port: % x", n, from, b[:min(n, 8)])
		}
		if n < 32 || b[0] != 0x80 || b[1] != 0xd2 {
			continue
		}
		if sp.clock == nil {
			sp.clockAsks.Add(1)
		}
		r := make([]byte, 32)
		r[0], r[1], r[3] = 0x80, 0xd3, 7
		copy(r[8:16], b[24:32])
		binary.BigEndian.PutUint64(r[16:], got)
		binary.BigEndian.PutUint64(r[24:], sp.s.clk.ntp(sp.s.clk.now()))
		_, _ = sp.timing.WriteToUDPAddrPort(r, from)
	}
}

// knows reports whether a packet is from one of the speaker's addresses.
func (sp *Speaker) knows(from netip.AddrPort) bool {
	return sp.from[from.Addr().Unmap().WithZone("")]
}

// openFirewall sends something to where the speaker's questions for the
// time come from. A firewall that only lets answers in, like Fedora's on
// networks marked public, then lets the questions in as well.
func (sp *Speaker) openFirewall() {
	if !sp.timeTo.IsValid() {
		return
	}
	r := make([]byte, 32)
	r[0], r[1], r[3] = 0x80, 0xd3, 7
	now := sp.s.clk.ntp(sp.s.clk.now())
	for _, i := range []int{8, 16, 24} {
		binary.BigEndian.PutUint64(r[i:], now)
	}
	_, _ = sp.timing.WriteToUDPAddrPort(r, sp.timeTo)
}

// answerEvents says OK to everything the speaker tells, such as a press of
// its buttons. These are requests like ours, so each is owed a response.
func (sp *Speaker) answerEvents(h net.Conn) {
	br := bufio.NewReader(h)
	for {
		m, err := readMessage(br)
		if err != nil {
			if sp.ctx.Err() == nil {
				sp.s.trace("%s: the event connection ended: %v", sp.dev.Name, err)
			}
			return
		}
		// Nothing else: some speakers go silent after a Content-Length here.
		r := "RTSP/1.0 200 OK\r\n"
		if n := m.header["cseq"]; n != "" {
			r += "CSeq: " + n + "\r\n"
		}
		if _, err := h.Write([]byte(r + "\r\n")); err != nil {
			return
		}
	}
}

// SetVolume sets the speaker's volume, from 0, silence, to 1. It does not wait
// for the speaker, and of several in a row only the last may be sent.
func (sp *Speaker) SetVolume(v float64) {
	sp.want.Lock()
	sp.want.volume, sp.want.setVolume = v, true
	sp.want.Unlock()
	sp.ask()
}

func (sp *Speaker) flushAt(seq uint16, frame uint32) {
	sp.want.Lock()
	sp.want.flush, sp.want.flushSeq, sp.want.flushFrame = true, seq, frame
	sp.want.Unlock()
	sp.ask()
}

func (sp *Speaker) ask() {
	select {
	case sp.asks <- struct{}{}:
	default:
	}
}

// volumeDB is AirPlay's scale: -30 to 0, and -144 for silence.
func volumeDB(v float64) float64 {
	if !(v > 0) {
		return -144
	}
	return -30 + 30*min(v, 1)
}

func (sp *Speaker) sendVolume(ctx context.Context, v float64) error {
	_, err := sp.c.do(ctx, "SET_PARAMETER", "", typeParams, fmt.Appendf(nil, "volume: %.6f\r\n", volumeDB(v)))
	return err
}

// lost closes the speaker because of err.
func (sp *Speaker) lost(err error) {
	go func() {
		if f := sp.s.opt.OnLost; sp.close() && f != nil {
			f(sp, err)
		}
	}()
}

// serve makes the requests of a running stream, and notices when the
// speaker is gone.
func (sp *Speaker) serve() {
	t := time.NewTicker(feedbackEvery)
	defer t.Stop()
	lost := func(err error) bool {
		var se *statusError
		if err == nil || errors.As(err, &se) || sp.ctx.Err() != nil {
			return false
		}
		sp.lost(err)
		return true
	}
	for {
		select {
		case <-sp.quit:
			return
		case <-t.C:
			if sp.data != nil && lost(sp.keepAnchor(sp.ctx)) {
				return
			}
			sp.openFirewall()
			_, err := sp.c.do(sp.ctx, "POST", "/feedback", "", nil)
			if lost(err) {
				return
			}
		case <-sp.asks:
			sp.want.Lock()
			w := struct {
				volume           float64
				setVolume, flush bool
				seq              uint16
				frame            uint32
			}{sp.want.volume, sp.want.setVolume, sp.want.flush, sp.want.flushSeq, sp.want.flushFrame}
			sp.want.setVolume, sp.want.flush = false, false
			sp.want.Unlock()
			if w.flush {
				_, err := sp.c.do(sp.ctx, "FLUSH", "", "", nil, fmt.Sprintf("RTP-Info: seq=%d;rtptime=%d", w.seq, w.frame))
				if lost(err) {
					return
				}
				sp.flushed.Store(true)
			}
			if sp.data != nil && lost(sp.keepAnchor(sp.ctx)) {
				return
			}
			if w.setVolume && lost(sp.sendVolume(sp.ctx, w.volume)) {
				return
			}
		}
	}
}

// Close stops the speaker and hangs up. It takes up to 2 s if the speaker
// does not answer. It always returns nil.
func (sp *Speaker) Close() error {
	sp.close()
	return nil
}

// close is Close. It reports whether this call was the one that closed.
func (sp *Speaker) close() (first bool) {
	sp.once.Do(func() {
		first = true
		sp.s.remove(sp)
		close(sp.quit)
		// Say goodbye, but don't wait for long, nor for a request that hangs.
		limit := time.AfterFunc(2*time.Second, sp.c.close)
		_ = sp.c.doPlist(sp.ctx, "TEARDOWN", "", map[string]any{}, nil)
		limit.Stop()
		sp.hangUp()
	})
	return first
}

func (sp *Speaker) hangUp() {
	sp.stop()
	if sp.clock != nil {
		sp.clock.remove(sp.addr, &sp.clockAsks)
	}
	sp.c.close()
	for _, u := range []*net.UDPConn{sp.audio, sp.ctl, sp.timing} {
		if u != nil {
			_ = u.Close()
		}
	}
	for _, c := range []net.Conn{sp.data, sp.events} {
		if c != nil {
			_ = c.Close()
		}
	}
	sp.running.Wait()
}
