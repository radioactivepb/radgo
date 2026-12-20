package quic

import (
	"encoding/binary"
	"sort"
	"time"
)

type pktPlan struct {
	sp      *pnSpace
	payload []byte
	frames  []sentFrame
	elicit  bool
	padded  bool
	pnLen   int
	hdrLen  int
}

func (c *Conn) pnLen(sp *pnSpace) int {
	num := sp.nextPN - uint64(sp.largestAcked+1) + 1
	n := 1
	for n < 4 && uint64(1)<<(8*n) <= 2*num {
		n++
	}
	return n
}

func (c *Conn) headerLen(sp *pnSpace, pnLen int) int {
	if sp.id == spaceApp {
		return 1 + len(c.dcid) + pnLen
	}
	n := 1 + 4 + 1 + len(c.dcid) + 1 + len(c.scid) + 2 + pnLen
	if sp.id == spaceInitial {
		n += VarintLen(uint64(len(c.token))) + len(c.token)
	}
	return n
}

// sendPackets sends everything that is ready.
func (c *Conn) sendPackets(now time.Time) {
	for i := 0; i < 256; i++ {
		d := c.buildDatagram(now)
		if d == nil {
			return
		}
		c.pc.Write(d)
	}
	c.kick() // more to send; yield to receive processing first
}

func (c *Conn) buildDatagram(now time.Time) []byte {
	var plans []*pktPlan
	remaining := maxDatagram
	hasInitial := false
	for _, sp := range c.spaces {
		if sp.discarded || sp.sendKeys == nil {
			continue
		}
		if sp.id == spaceApp && !c.handshakeComplete {
			continue
		}
		pl := c.pnLen(sp)
		hl := c.headerLen(sp, pl)
		avail := remaining - hl - 16
		if avail < 24 {
			break
		}
		p := c.buildPayload(sp, avail, now)
		if p == nil {
			continue
		}
		p.pnLen, p.hdrLen = pl, hl
		plans = append(plans, p)
		remaining -= hl + len(p.payload) + 16
		if sp.id == spaceInitial {
			hasInitial = true
		}
	}
	if len(plans) == 0 {
		return nil
	}
	for _, p := range plans {
		if n := 4 - p.pnLen - len(p.payload); n > 0 {
			p.payload = append(p.payload, make([]byte, n)...)
			p.padded = true
			remaining -= n
		}
	}
	if hasInitial && remaining > 0 {
		last := plans[len(plans)-1]
		last.payload = append(last.payload, make([]byte, remaining)...)
		last.padded = true
	}
	out := make([]byte, 0, maxDatagram)
	sentHandshake := false
	for _, p := range plans {
		start := len(out)
		out = c.seal(out, p.sp, p.pnLen, p.payload)
		sp := p.sp
		pn := sp.nextPN - 1
		sp.sent[pn] = &sentPacket{pn: pn, t: now, size: len(out) - start, ackEliciting: p.elicit,
			inFlight: p.elicit || p.padded, frames: p.frames}
		if p.elicit || p.padded {
			c.bytesInFlight += len(out) - start
		}
		if p.elicit {
			sp.ackElicitingInFlight++
			sp.lastAckEliciting = now
			c.lastAckElicitingSent = now
			if !c.elicitedSince {
				c.elicitedSince = true
				c.lastActivity = now
			}
		}
		if sp.id == spaceHandshake {
			sentHandshake = true
		}
	}
	if sentHandshake {
		c.discardSpace(c.spaces[spaceInitial])
	}
	return out
}

// seal appends a protected packet carrying payload.
func (c *Conn) seal(out []byte, sp *pnSpace, pnLen int, payload []byte) []byte {
	k := sp.sendKeys
	pn := sp.nextPN
	sp.nextPN++
	start := len(out)
	if sp.id == spaceApp {
		first := byte(0x40) | byte(pnLen-1)
		if c.sendPhase {
			first |= 0x04
		}
		out = append(out, first)
		out = append(out, c.dcid...)
	} else {
		typ := byte(0)
		if sp.id == spaceHandshake {
			typ = 2
		}
		out = append(out, 0xc0|typ<<4|byte(pnLen-1))
		out = binary.BigEndian.AppendUint32(out, 1)
		out = append(out, byte(len(c.dcid)))
		out = append(out, c.dcid...)
		out = append(out, byte(len(c.scid)))
		out = append(out, c.scid...)
		if sp.id == spaceInitial {
			out = AppendVarint(out, uint64(len(c.token)))
			out = append(out, c.token...)
		}
		out = appendVarint2(out, uint64(pnLen+len(payload)+16))
	}
	pnOff := len(out) - start
	for i := pnLen - 1; i >= 0; i-- {
		out = append(out, byte(pn>>(8*i)))
	}
	hdr := append([]byte(nil), out[start:]...)
	out = k.aead.Seal(out, k.nonce(pn), payload, hdr)
	mask := k.hp(out[start+pnOff+4 : start+pnOff+20])
	if sp.id == spaceApp {
		out[start] ^= mask[0] & 0x1f
	} else {
		out[start] ^= mask[0] & 0x0f
	}
	for i := 0; i < pnLen; i++ {
		out[start+pnOff+i] ^= mask[1+i]
	}
	return out
}

func (c *Conn) appendAck(b []byte, sp *pnSpace, now time.Time) []byte {
	r := sp.recvd
	if len(r) == 0 {
		return b
	}
	largest := r[len(r)-1].end - 1
	delay := uint64(0)
	if sp.id == spaceApp {
		delay = uint64(now.Sub(sp.largestRecvTime).Microseconds()) >> 3
	}
	n := min(len(r), 32)
	b = AppendVarint(b, 0x02)
	b = AppendVarint(b, largest)
	b = AppendVarint(b, delay)
	b = AppendVarint(b, uint64(n-1))
	top := r[len(r)-1]
	b = AppendVarint(b, top.end-1-top.start)
	smallest := top.start
	for i := len(r) - 2; i >= len(r)-n; i-- {
		x := r[i]
		b = AppendVarint(b, smallest-x.end-1)
		b = AppendVarint(b, x.end-1-x.start)
		smallest = x.start
	}
	return b
}

func cryptoOverhead(off uint64) int { return 1 + VarintLen(off) + 2 }

func (c *Conn) buildPayload(sp *pnSpace, avail int, now time.Time) *pktPlan {
	p := &pktPlan{sp: sp}
	var ack []byte
	if sp.ackPending {
		ack = c.appendAck(nil, sp, now)
	}
	wantAck := sp.ackPending && (sp.id != spaceApp || sp.unackedElicit >= 2 || !now.Before(sp.ackDeadline))
	budget := avail - len(ack)
	allow := c.bytesInFlight < c.cwnd || sp.probes > 0
	var b []byte
	add := func(f []byte, sf *sentFrame) bool {
		if len(b)+len(f) > budget {
			return false
		}
		b = append(b, f...)
		p.elicit = true
		if sf != nil {
			p.frames = append(p.frames, *sf)
		}
		return true
	}
	if allow {
		// CRYPTO retransmissions, then new handshake data.
		for len(sp.cryptoLost) > 0 {
			l := sp.cryptoLost[0]
			parts := sp.cryptoAcked.subtract(l.start, l.end)
			sp.cryptoLost = sp.cryptoLost[1:]
			var rest []span
			for i, part := range parts {
				room := budget - len(b) - cryptoOverhead(part.start)
				if room <= 0 {
					rest = append(rest, parts[i:]...)
					break
				}
				n := min(uint64(room), part.end-part.start)
				f := AppendVarint([]byte{0x06}, part.start)
				f = AppendVarint(f, n)
				f = append(f, sp.cryptoSend[part.start:part.start+n]...)
				add(f, &sentFrame{kind: sfCrypto, off: part.start, n: n})
				if part.start+n < part.end {
					rest = append(rest, span{part.start + n, part.end})
					rest = append(rest, parts[i+1:]...)
					break
				}
			}
			if len(rest) > 0 {
				sp.cryptoLost = append(rest, sp.cryptoLost...)
				break
			}
		}
		for sp.cryptoNext < uint64(len(sp.cryptoSend)) {
			room := budget - len(b) - cryptoOverhead(sp.cryptoNext)
			if room <= 0 {
				break
			}
			n := min(uint64(room), uint64(len(sp.cryptoSend))-sp.cryptoNext)
			f := AppendVarint([]byte{0x06}, sp.cryptoNext)
			f = AppendVarint(f, n)
			f = append(f, sp.cryptoSend[sp.cryptoNext:sp.cryptoNext+n]...)
			add(f, &sentFrame{kind: sfCrypto, off: sp.cryptoNext, n: n})
			sp.cryptoNext += n
		}
		if sp.id == spaceApp {
			c.appFrames(&b, budget, p, add)
		}
	}
	if sp.probes > 0 {
		sp.probes--
		if !p.elicit {
			b = append(b, 0x01)
			p.elicit = true
		}
	}
	if len(b) == 0 && !wantAck {
		return nil
	}
	if sp.ackPending && ack != nil {
		b = append(ack, b...)
		sp.ackPending = false
		sp.unackedElicit = 0
		sp.ackDeadline = time.Time{}
	}
	if len(b) == 0 {
		return nil
	}
	p.payload = b
	return p
}

func (c *Conn) appFrames(bp *[]byte, budget int, p *pktPlan, add func([]byte, *sentFrame) bool) {
	for len(c.pathResp) > 0 {
		f := append([]byte{0x1b}, c.pathResp[0][:]...)
		if !add(f, nil) {
			return
		}
		c.pathResp = c.pathResp[1:]
	}
	for len(c.retireQueue) > 0 {
		seq := c.retireQueue[0]
		if !add(AppendVarint([]byte{0x19}, seq), &sentFrame{kind: sfRetireCID, id: seq}) {
			return
		}
		c.retireQueue = c.retireQueue[1:]
	}
	if c.maxDataPending {
		if !add(AppendVarint([]byte{0x10}, c.recvMaxData), &sentFrame{kind: sfMaxData}) {
			return
		}
		c.maxDataPending = false
	}
	if c.maxStreamsPending {
		if !add(AppendVarint([]byte{0x13}, c.maxIncomingUni), &sentFrame{kind: sfMaxStreamsUni}) {
			return
		}
		c.maxStreamsPending = false
	}
	ids := make([]uint64, 0, len(c.streams))
	for id := range c.streams {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		s := c.streams[id]
		credit := c.peerMaxData - c.sentData
		if !s.hasSendWork(credit) {
			continue
		}
		if s.msdPending {
			f := AppendVarint(AppendVarint([]byte{0x11}, id), s.recvMax)
			if !add(f, &sentFrame{kind: sfMaxStreamData, id: id}) {
				return
			}
			s.msdPending = false
		}
		if s.stopPending {
			f := AppendVarint(AppendVarint([]byte{0x05}, id), s.stopCode)
			if !add(f, &sentFrame{kind: sfStopSending, id: id}) {
				return
			}
			s.stopPending = false
		}
		if s.resetPending {
			f := AppendVarint(AppendVarint(AppendVarint([]byte{0x04}, id), *s.resetCode), s.sendNext)
			if !add(f, &sentFrame{kind: sfReset, id: id}) {
				return
			}
			s.resetPending = false
			c.maybeRemove(s)
			continue
		}
		if !s.send || s.resetCode != nil {
			c.maybeRemove(s)
			continue
		}
		if !c.streamData(s, bp, budget, add) {
			return
		}
	}
}

func streamOverhead(id, off uint64) int { return 1 + VarintLen(id) + VarintLen(off) + 2 }

// streamData adds STREAM frames for s; it returns false when the packet is full.
func (c *Conn) streamData(s *Stream, bp *[]byte, budget int, add func([]byte, *sentFrame) bool) bool {
	end := s.sendBase + uint64(len(s.sendBuf))
	frame := func(off, n uint64, fin bool) bool {
		typ := byte(0x08 | 0x02)
		if off > 0 {
			typ |= 0x04
		}
		if fin {
			typ |= 0x01
		}
		f := AppendVarint([]byte{typ}, s.id)
		if off > 0 {
			f = AppendVarint(f, off)
		}
		f = AppendVarint(f, n)
		f = append(f, s.sendBuf[off-s.sendBase:off-s.sendBase+n]...)
		if fin {
			s.finSent = true
		}
		return add(f, &sentFrame{kind: sfStream, id: s.id, off: off, n: n, fin: fin})
	}
	finNow := func(e uint64) bool { return s.finQueued && !s.finSent && e == end && s.sendNext == end }
	for len(s.sendLost) > 0 {
		l := s.sendLost[0]
		l.start = max(l.start, s.sendBase)
		s.sendLost = s.sendLost[1:]
		parts := s.sendAcked.subtract(l.start, l.end)
		for i, part := range parts {
			room := budget - len(*bp) - streamOverhead(s.id, part.start)
			if room <= 0 {
				s.sendLost = append(append([]span(nil), parts[i:]...), s.sendLost...)
				return false
			}
			n := min(uint64(room), part.end-part.start)
			frame(part.start, n, finNow(part.start+n))
			if part.start+n < part.end {
				rest := append([]span{{part.start + n, part.end}}, parts[i+1:]...)
				s.sendLost = append(rest, s.sendLost...)
				return false
			}
		}
	}
	for s.sendNext < end {
		credit := c.peerMaxData - c.sentData
		room := budget - len(*bp) - streamOverhead(s.id, s.sendNext)
		if room <= 0 {
			return false
		}
		n := min(uint64(room), end-s.sendNext, credit, s.sendMax-min(s.sendMax, s.sendNext))
		if n == 0 {
			break
		}
		off := s.sendNext
		s.sendNext += n
		c.sentData += n
		frame(off, n, finNow(off+n))
	}
	if s.finQueued && !s.finSent && s.sendNext == end {
		if budget-len(*bp)-streamOverhead(s.id, end) < 0 {
			return false
		}
		frame(end, 0, true)
	}
	return true
}

// sendClose sends c.closeFrame immediately.
func (c *Conn) sendClose() {
	if c.closeFrame == nil {
		return
	}
	var out []byte
	app := c.spaces[spaceApp]
	if c.handshakeComplete && app.sendKeys != nil {
		out = c.seal(out, app, c.pnLen(app), c.closeFrame)
	} else {
		hasInitial := false
		for _, sp := range c.spaces[:2] {
			if sp.discarded || sp.sendKeys == nil {
				continue
			}
			payload := c.closeFrame
			if sp.id == spaceInitial {
				hasInitial = true
				pl := c.pnLen(sp)
				extra := maxDatagram - c.headerLen(sp, pl) - len(payload) - 16
				if extra > 0 && c.spaces[spaceHandshake].sendKeys == nil {
					payload = append(append([]byte(nil), payload...), make([]byte, extra)...)
				}
			}
			out = c.seal(out, sp, c.pnLen(sp), payload)
		}
		if hasInitial && len(out) < maxDatagram {
			// pad with a trailing zero region; receivers ignore it
			out = append(out, make([]byte, maxDatagram-len(out))...)
		}
	}
	if out != nil {
		c.pc.Write(out)
	}
}
