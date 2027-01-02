// Parts of this file are translated to Go and changed from src/ap2_client.c of
// airplay-cli, Copyright (C) 2024-2026 Music Assistant Contributors,
// Apache-2.0. See NOTICE, section 30.

package airplay

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
)

const (
	packetHeader = 12
	// packetMax is a packet with its header, tag and nonce.
	packetMax = packetHeader + alacBytes + chacha20poly1305.Overhead + 8

	syncEvery = time.Second
	// tooLate is when a packet isn't worth sending any more.
	tooLate = 20 * time.Millisecond
	// batch is how many packets of a realtime stream go out in a tick at
	// most: 6 times as fast as they are heard.
	batch = 3
)

// sealer encrypts packets. It has the room for that, so that no packet needs
// new memory.
type sealer struct {
	aead   cipher.AEAD
	header [packetHeader]byte
	nonce  [chacha20poly1305.NonceSize]byte
	count  uint64 // packets so far
}

// seal appends the header, the encrypted payload and the nonce to dst.
func (e *sealer) seal(dst, payload []byte) []byte {
	binary.LittleEndian.PutUint64(e.nonce[4:], e.count)
	e.count++
	dst = append(dst, e.header[:]...)
	dst = e.aead.Seal(dst, e.nonce[:], payload, e.header[4:])
	return append(dst, e.nonce[4:]...)
}

// history keeps the packets of a realtime stream that a speaker can still
// ask for again.
type history struct {
	mu   sync.Mutex
	pkts [256]struct { // 2 s
		buf   [packetMax]byte
		n     int // 0: none yet
		seq   uint16
		heard time.Duration
	}
}

// line is where a realtime stream is. The speaker plays frame
// k*packetFrames+off at the start of slot k.
type line struct {
	slot  int64 // of the next packet
	off   uint32
	seq   uint16
	fresh bool // the next packet begins the stream, or a new line
	cuts  int64
	clock [8]byte       // that the last sync packet named
	sync  time.Duration // when that was
}

func (l *line) frame(slot int64) uint32 { return uint32(slot*packetFrames) + l.off }

// sendRealtime sends the packets of a realtime stream, sound or silence, each
// at its time. What is known of the sound goes ahead of that, as fast as is
// good for the network.
func (sp *Speaker) sendRealtime() {
	var quiet [alacBytes]byte
	alacEncode(&quiet, make([]byte, packetBytes))
	s := sp.s
	var r [8]byte
	_, _ = rand.Read(r[:])
	l := line{off: binary.BigEndian.Uint32(r[:]), seq: binary.BigEndian.Uint16(r[4:]), fresh: true}
	ssrc := uint32(0)
	if sp.clock == nil {
		ssrc = binary.BigEndian.Uint32(r[:]) ^ 0x5a5a5a5a
	}
	ahead := s.opt.Delay
	if !s.opt.Live {
		ahead = max(min(s.opt.Buffer, realtimeAhead), ahead)
	}
	s.mu.Lock()
	l.cuts = s.ep.cuts
	l.slot = slotAt(s.clk.now()+s.margin) + 1
	s.mu.Unlock()

	t := time.NewTicker(tick)
	defer t.Stop()
	enc := &sealer{aead: sp.aead}
	var out [batch][alacBytes]byte
	for {
		select {
		case <-sp.ctx.Done():
			return
		case <-t.C:
		}
		s.mu.Lock()
		now := s.clk.now()
		if l.cuts != s.ep.cuts {
			// What was sent is not to be heard. If that was more than the
			// silence takes, the slots are used again, for other frames.
			l.cuts, l.fresh = s.ep.cuts, true
			sp.flushAt(l.seq, l.frame(l.slot))
			from := slotAt(now+s.opt.Delay) + 1
			if s.ep.playing && s.ep.slot > slotAt(now+s.margin) {
				from = min(from, s.ep.slot)
			}
			if from < l.slot {
				l.off, l.slot = l.off+uint32((l.slot-from)*packetFrames), from
			}
		}
		if slotStart(l.slot)-now < tooLate {
			l.slot, l.fresh = slotAt(now+s.margin)+1, true
			sp.late.Add(1)
		}
		n := 0
		for ; n < batch; n++ {
			k := l.slot + int64(n)
			early := slotStart(k) - now
			if s.ep.playing && k >= s.ep.slot {
				p := s.ep.packetIn(k)
				if early > ahead || p >= s.tail {
					break
				}
				if p >= s.head {
					out[n] = s.ring[p%int64(len(s.ring))]
					continue
				}
			} else if early > s.opt.Delay {
				break
			}
			out[n] = quiet
		}
		s.mu.Unlock()

		id, offset := [8]byte{}, int64(0)
		if sp.clock != nil {
			if id, offset = sp.clock.line(sp.addr); id != l.clock {
				l.fresh = true
			}
		}
		if sp.flushed.Swap(false) {
			// A HomePod forgets the sync packets from before a FLUSH, and
			// would play nothing until the next.
			l.fresh = true
		}
		if l.fresh || now-l.sync >= syncEvery {
			sp.sendSync(sp.syncPacket(&l, now, id, offset))
			l.clock, l.sync = id, now
		}
		for i := range n {
			h := &enc.header
			h[0], h[1] = 0x80, 0x60
			if l.fresh {
				h[1] |= 0x80
			}
			binary.BigEndian.PutUint16(h[2:], l.seq)
			binary.BigEndian.PutUint32(h[4:], l.frame(l.slot))
			binary.BigEndian.PutUint32(h[8:], ssrc)
			sp.hist.mu.Lock()
			p := &sp.hist.pkts[int(l.seq)%len(sp.hist.pkts)]
			p.n = len(enc.seal(p.buf[:0], out[i][:]))
			p.seq, p.heard = l.seq, slotStart(l.slot)
			_, _ = sp.audio.Write(p.buf[:p.n]) // a lost one is asked for again
			sp.hist.mu.Unlock()
			l.fresh = false
			l.slot++
			l.seq++
			sp.sent.Add(1)
		}
	}
}

// Speakers play the frame that a sync packet names this much later than the
// time next to it: a quarter of a second, and with PTP 10 frames more.
const (
	ntpLead   = 11025
	ptpLead   = 11035
	ptpBuffer = 77175 // what Apple's senders put between the two frames
)

// syncPacket tells which frame is heard at the start of the current slot. Id
// is the clock that the speaker goes by, and offset how far that is ahead.
func (sp *Speaker) syncPacket(l *line, now time.Duration, id [8]byte, offset int64) []byte {
	k := slotAt(now)
	at, heard := slotStart(k), l.frame(k)
	b := make([]byte, 28)
	b[0], b[1], b[3] = 0x80, 0xd7, 6
	if l.fresh {
		b[0] = 0x90
	}
	if sp.clock == nil {
		b = b[:20]
		b[1], b[3] = 0xd4, 7
		binary.BigEndian.PutUint32(b[4:], heard+ntpLead)
		binary.BigEndian.PutUint64(b[8:], sp.s.clk.ntp(at))
		binary.BigEndian.PutUint32(b[16:], l.frame(l.slot))
		return b
	}
	binary.BigEndian.PutUint32(b[4:], heard+ptpLead)
	binary.BigEndian.PutUint64(b[8:], uint64(sp.s.clk.unix(at)+offset))
	binary.BigEndian.PutUint32(b[16:], heard+ptpLead+ptpBuffer)
	copy(b[20:], id[:])
	return b
}

func (sp *Speaker) sendSync(pkt []byte) {
	if sp.ctlTo.IsValid() {
		_, _ = sp.ctl.WriteToUDPAddrPort(pkt, sp.ctlTo)
	}
}

// maxResend is how many packets a speaker can have sent again in a second:
// all of them twice.
const maxResend = 2 * SampleRate / packetFrames

// answerControl sends lost packets again.
func (sp *Speaker) answerControl() {
	var b [64]byte
	var second time.Duration
	left := maxResend
	for {
		n, from, err := sp.ctl.ReadFromUDPAddrPort(b[:])
		if err != nil {
			if sp.ctx.Err() != nil {
				return
			}
			time.Sleep(time.Millisecond) // such as an ICMP error of an earlier send
			continue
		}
		seq, count, ok := parseResend(b[:n])
		if !ok || !sp.knows(from) {
			continue
		}
		now := sp.s.clk.now()
		if now-second > time.Second {
			second, left = now, maxResend
		}
		for range min(int(count), len(sp.hist.pkts), left) {
			left--
			sp.hist.mu.Lock()
			if p := &sp.hist.pkts[int(seq)%len(sp.hist.pkts)]; p.n > 0 && p.seq == seq && p.heard > now {
				_, _ = sp.audio.Write(p.buf[:p.n])
				sp.resent.Add(1)
			} else {
				sp.missed.Add(1)
			}
			sp.hist.mu.Unlock()
			seq++
		}
	}
}

// parseResend reads a request for lost packets.
func parseResend(b []byte) (seq, count uint16, ok bool) {
	if len(b) < 8 || b[0] != 0x80 || b[1] != 0xd5 {
		return 0, 0, false
	}
	return binary.BigEndian.Uint16(b[4:]), binary.BigEndian.Uint16(b[6:]), true
}

// buffered is what a speaker with a buffered stream was told. Its frame of
// packet n is n*packetFrames, whenever that is heard.
type buffered struct {
	mu      sync.Mutex
	epoch   int64 // up to which it knows all
	flushes int64
	playing bool
	clock   [8]byte
	offset  int64 // of that clock, when the anchor was set
	settled bool  // the speaker knew that clock then
	retry   *time.Timer
	refused int // anchors in a row

	check   time.Time // when to look whether it plays, if not zero
	starts  int       // that it swallowed
	started bool      // it was seen playing, or there is no telling
}

const (
	// anchorSlack is how far two clocks may drift apart before the speaker
	// gets a new anchor.
	anchorSlack = 2 * time.Millisecond
	anchorRetry = 250 * time.Millisecond
	anchorTries = 40 // 10 s; without an anchor it stays silent

	startCheck = 500 * time.Millisecond // after an anchor
	startTries = 4

	seqMask = 1<<23 - 1
)

// checkStart has a HomePod that swallowed the start get another anchor. It says
// yes to one that comes before it is ready, and plays nothing. The only sign is
// that flagPlaying stays off, which goes on within 0.4 s of a good anchor.
func (sp *Speaker) checkStart(ctx context.Context) error {
	b := &sp.buf
	b.mu.Lock()
	due := !b.check.IsZero() && b.playing && !time.Now().Before(b.check)
	b.mu.Unlock()
	if !due {
		return nil
	}
	flags, err := getFlags(ctx, sp.c)
	var refused *statusError
	if err != nil && !errors.As(err, &refused) {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.check = time.Time{}
	if b.started = err != nil || flags&flagPlaying != 0 || b.starts >= startTries; b.started {
		return nil
	}
	b.starts++
	b.epoch = -1 // it knows nothing
	sp.s.trace("%s: it swallowed start %d, flags %#x", sp.dev.Name, b.starts, flags)
	return nil
}

// keepAnchor tells the speaker which frame is heard when, if that is new. The
// error is one of the connection, or that the speaker keeps refusing.
func (sp *Speaker) keepAnchor(ctx context.Context) error {
	if err := sp.checkStart(ctx); err != nil {
		return err
	}
	s := sp.s
	b := &sp.buf
	s.mu.Lock()
	ep, now := s.ep, s.clk.now()
	flushed := s.flushed
	over := !ep.playing && now >= slotStart(ep.slotOf(ep.next)) // all was heard
	s.mu.Unlock()
	settled := sp.settled()
	id, offset := sp.clock.line(sp.addr)
	b.mu.Lock()
	told, flushes, playing := b.epoch, b.flushes, b.playing
	moved := id != b.clock || abs(offset-b.offset) > int64(anchorSlack) || settled && !b.settled
	b.mu.Unlock()

	var refused *statusError
	if flushes != ep.flushes {
		err := sp.c.doPlist(ctx, "FLUSHBUFFERED", "", map[string]any{
			"flushUntilSeq": flushed & seqMask,
			"flushUntilTS":  int64(uint32(flushed * packetFrames)),
		}, nil)
		if err != nil && !errors.As(err, &refused) {
			return err
		}
		b.mu.Lock()
		b.flushes = ep.flushes
		b.mu.Unlock()
	}
	switch {
	case ep.playing && (told != ep.id || moved || !playing):
		k := max(ep.slot, slotAt(now)+1)
		t := uint64(s.clk.unix(slotStart(k)) + offset)
		err := sp.c.doPlist(ctx, "SETRATEANCHORTIME", "", map[string]any{
			"rate":                  1,
			"rtpTime":               int64(uint32(ep.packetIn(k) * packetFrames)),
			"networkTimeSecs":       int64(t / 1e9),
			"networkTimeFrac":       int64(fraction(t % 1e9)),
			"networkTimeTimelineID": int64(binary.BigEndian.Uint64(id[:])),
			"networkTimeFlags":      0, // without it, HomePods on OS 27 refuse
		}, nil)
		if errors.As(err, &refused) {
			// It may not have settled on a clock yet.
			s.trace("anchor: %v", err)
			b.mu.Lock()
			if b.refused++; b.refused >= anchorTries {
				b.mu.Unlock()
				return fmt.Errorf("%w: it refuses every time to play at: %v", ErrProtocol, err)
			}
			if b.retry == nil {
				b.retry = time.AfterFunc(anchorRetry, sp.ask)
			} else {
				b.retry.Reset(anchorRetry)
			}
			b.mu.Unlock()
			return nil
		}
		if err != nil {
			return err
		}
		b.mu.Lock()
		if !b.started && sp.dev.Kind() == HomePod {
			b.check = time.Now().Add(startCheck)
			time.AfterFunc(startCheck, sp.ask)
		}
		b.refused = 0
		b.mu.Unlock()
		playing = true
	case !ep.playing && playing && (over || told != ep.id && ep.next == ep.first):
		if err := sp.c.doPlist(ctx, "SETRATEANCHORTIME", "", map[string]any{"rate": 0}, nil); err != nil && !errors.As(err, &refused) {
			return err
		}
		playing = false
	}
	b.mu.Lock()
	b.epoch, b.playing = ep.id, playing
	b.clock, b.offset, b.settled = id, offset, settled
	b.mu.Unlock()
	sp.wakeUp()
	return nil
}

// fraction is ns of a second in units of 2^-64 s.
func fraction(ns uint64) uint64 {
	hi := ns << 32 / 1e9
	return hi<<32 | (ns<<32%1e9)<<32/1e9
}

// sendBuffered sends the sound as soon as it is there. The connection holds it
// back when the speaker has enough.
func (sp *Speaker) sendBuffered() {
	const at = 8 // packets that go out together at most
	s := sp.s
	var out [at][alacBytes]byte
	wire := make([]byte, 0, at*(2+packetMax))
	enc := &sealer{aead: sp.aead}
	var next, flushes int64
	for {
		sp.buf.mu.Lock()
		told := sp.buf.epoch
		sp.buf.mu.Unlock()
		n := 0
		s.mu.Lock()
		if told == s.ep.id { // else it might take the sound for too late
			if flushes != s.ep.flushes {
				flushes, next = s.ep.flushes, s.flushed
			}
			next = max(next, s.head)
			for ; n < at && next+int64(n) < s.tail; n++ {
				out[n] = s.ring[(next+int64(n))%int64(len(s.ring))]
			}
		}
		s.mu.Unlock()
		if n == 0 {
			select {
			case <-sp.ctx.Done():
				return
			case <-sp.wake:
			}
			continue
		}
		wire = wire[:0]
		for i := range n {
			h := &enc.header
			binary.BigEndian.PutUint32(h[0:], 0x80000000|uint32(next&seqMask))
			binary.BigEndian.PutUint32(h[4:], uint32(next*packetFrames))
			binary.BigEndian.PutUint32(h[8:], formatALAC)
			from := len(wire)
			wire = append(wire, 0, 0)
			wire = enc.seal(wire, out[i][:])
			binary.BigEndian.PutUint16(wire[from:], uint16(len(wire)-from))
			next++
		}
		if _, err := sp.data.Write(wire); err != nil {
			if sp.ctx.Err() == nil {
				sp.lost(fmt.Errorf("airplay: sending: %w", err))
			}
			return
		}
		sp.sent.Add(int64(n))
	}
}
