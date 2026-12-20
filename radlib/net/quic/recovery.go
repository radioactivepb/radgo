package quic

import "time"

const (
	maxDatagram     = 1200
	initialRTT      = 333 * time.Millisecond
	granularity     = time.Millisecond
	minCwnd         = 2 * maxDatagram
	initialCwnd     = 10 * maxDatagram
	packetThreshold = 3
)

// sentFrame records enough about a sent frame to repair it if lost.
type sentFrame struct {
	kind uint8
	id   uint64
	off  uint64
	n    uint64
	fin  bool
}

const (
	sfCrypto = iota
	sfStream
	sfMaxData
	sfMaxStreamData
	sfMaxStreamsUni
	sfReset
	sfStopSending
	sfRetireCID
	sfHandshakeDone
)

type sentPacket struct {
	pn           uint64
	t            time.Time
	size         int
	ackEliciting bool
	inFlight     bool
	frames       []sentFrame
}

type rttState struct {
	latest, smoothed, rttvar, min time.Duration
	hasSample                     bool
}

func (r *rttState) init() {
	r.smoothed = initialRTT
	r.rttvar = initialRTT / 2
}

func (r *rttState) update(latest, ackDelay time.Duration) {
	r.latest = latest
	if !r.hasSample {
		r.hasSample = true
		r.min = latest
		r.smoothed = latest
		r.rttvar = latest / 2
		return
	}
	r.min = min(r.min, latest)
	adjusted := latest
	if latest >= r.min+ackDelay {
		adjusted = latest - ackDelay
	}
	d := r.smoothed - adjusted
	if d < 0 {
		d = -d
	}
	r.rttvar = (3*r.rttvar + d) / 4
	r.smoothed = (7*r.smoothed + adjusted) / 8
}

func (r *rttState) pto() time.Duration {
	return r.smoothed + max(4*r.rttvar, granularity)
}

// onAckReceived processes an ACK frame's ranges for one space (RFC 9002 A.7).
func (c *Conn) onAckReceived(sp *pnSpace, ranges []span, ackDelay time.Duration, now time.Time) error {
	largest := ranges[0].end - 1
	if largest >= sp.nextPN {
		return &TransportError{Code: ProtocolViolation, Reason: "ACK of unsent packet"}
	}
	if int64(largest) > sp.largestAcked {
		sp.largestAcked = int64(largest)
	}
	var acked []*sentPacket
	for pn, p := range sp.sent {
		for _, r := range ranges {
			if r.start <= pn && pn < r.end {
				acked = append(acked, p)
				break
			}
		}
	}
	if len(acked) == 0 {
		return nil
	}
	if p, ok := sp.sent[largest]; ok {
		elicit := false
		for _, a := range acked {
			elicit = elicit || a.ackEliciting
		}
		if elicit {
			if sp.id != spaceApp {
				ackDelay = 0
			} else if c.confirmed && c.peer != nil {
				ackDelay = min(ackDelay, c.peer.maxAckDelay)
			}
			c.rtt.update(now.Sub(p.t), ackDelay)
		}
	}
	for _, p := range acked {
		delete(sp.sent, p.pn)
		c.removeFromFlight(sp, p)
		c.onPacketAcked(sp, p)
		if p.inFlight && !p.t.Before(c.recoveryStart) {
			if c.cwnd < c.ssthresh {
				c.cwnd += p.size
			} else {
				c.cwnd += maxDatagram * p.size / c.cwnd
			}
		}
	}
	c.detectLoss(sp, now)
	c.ptoCount = 0
	return nil
}

func (c *Conn) removeFromFlight(sp *pnSpace, p *sentPacket) {
	if p.inFlight {
		c.bytesInFlight -= p.size
	}
	if p.ackEliciting {
		sp.ackElicitingInFlight--
	}
}

func (c *Conn) detectLoss(sp *pnSpace, now time.Time) {
	sp.lossTime = time.Time{}
	if sp.largestAcked < 0 {
		return
	}
	delay := max(time.Duration(float64(max(c.rtt.latest, c.rtt.smoothed))*9/8), granularity)
	lostBefore := now.Add(-delay)
	var lost []*sentPacket
	for pn, p := range sp.sent {
		if int64(pn) > sp.largestAcked {
			continue
		}
		if !p.t.After(lostBefore) || sp.largestAcked >= int64(pn)+packetThreshold {
			lost = append(lost, p)
			continue
		}
		t := p.t.Add(delay)
		if sp.lossTime.IsZero() || t.Before(sp.lossTime) {
			sp.lossTime = t
		}
	}
	congested := false
	for _, p := range lost {
		delete(sp.sent, p.pn)
		c.removeFromFlight(sp, p)
		c.onPacketLost(sp, p)
		if p.inFlight && p.t.After(c.recoveryStart) {
			congested = true
		}
	}
	if congested {
		c.recoveryStart = now
		c.ssthresh = max(c.cwnd/2, minCwnd)
		c.cwnd = c.ssthresh
	}
}

// lossTimer returns when the loss detection timer fires and for which space.
func (c *Conn) lossTimer(now time.Time) (time.Time, *pnSpace) {
	var t time.Time
	var which *pnSpace
	for _, sp := range c.spaces {
		if sp.discarded || sp.lossTime.IsZero() {
			continue
		}
		if t.IsZero() || sp.lossTime.Before(t) {
			t, which = sp.lossTime, sp
		}
	}
	if !t.IsZero() {
		return t, which
	}
	backoff := time.Duration(1) << min(c.ptoCount, 16)
	dur := c.rtt.pto() * backoff
	inflight := false
	for _, sp := range c.spaces {
		inflight = inflight || (!sp.discarded && sp.ackElicitingInFlight > 0)
	}
	if !inflight {
		if c.confirmed {
			return time.Time{}, nil
		}
		// Anti-deadlock: keep probing until the handshake is confirmed.
		sp := c.spaces[spaceInitial]
		if hs := c.spaces[spaceHandshake]; hs.sendKeys != nil {
			sp = hs
		}
		if sp.discarded {
			return time.Time{}, nil
		}
		base := c.lastAckElicitingSent
		if base.IsZero() {
			base = now
		}
		return base.Add(dur), sp
	}
	for _, sp := range c.spaces {
		if sp.discarded || sp.ackElicitingInFlight == 0 {
			continue
		}
		d := dur
		if sp.id == spaceApp {
			if !c.handshakeComplete {
				continue
			}
			if c.peer != nil {
				d += c.peer.maxAckDelay * backoff
			}
		}
		pt := sp.lastAckEliciting.Add(d)
		if t.IsZero() || pt.Before(t) {
			t, which = pt, sp
		}
	}
	return t, which
}

func (c *Conn) onLossTimer(now time.Time) {
	t, sp := c.lossTimer(now)
	if sp == nil || now.Before(t) {
		return
	}
	if !sp.lossTime.IsZero() {
		c.detectLoss(sp, now)
		return
	}
	c.ptoCount++
	// Probe: retransmit unacknowledged handshake data, or send a PING.
	for _, p := range sp.sent {
		for _, f := range p.frames {
			if f.kind == sfCrypto {
				sp.cryptoLost = append(sp.cryptoLost, span{f.off, f.off + f.n})
			}
		}
	}
	sp.probes = 2
}

// onPacketAcked releases what an acknowledged packet carried.
func (c *Conn) onPacketAcked(sp *pnSpace, p *sentPacket) {
	for _, f := range p.frames {
		switch f.kind {
		case sfCrypto:
			sp.cryptoAcked.add(f.off, f.off+f.n)
		case sfStream:
			if s := c.streams[f.id]; s != nil {
				s.onAcked(f)
			}
		case sfReset:
			if s := c.streams[f.id]; s != nil {
				s.resetAcked = true
				c.maybeRemove(s)
			}
		}
	}
}

// onPacketLost schedules the retransmission of what a lost packet carried.
func (c *Conn) onPacketLost(sp *pnSpace, p *sentPacket) {
	for _, f := range p.frames {
		switch f.kind {
		case sfCrypto:
			sp.cryptoLost = append(sp.cryptoLost, span{f.off, f.off + f.n})
		case sfStream:
			if s := c.streams[f.id]; s != nil && s.resetCode == nil {
				if f.n > 0 {
					s.sendLost = append(s.sendLost, span{f.off, f.off + f.n})
				}
				if f.fin && !s.finAcked {
					s.finSent = false
				}
			}
		case sfMaxData:
			c.maxDataPending = true
		case sfMaxStreamData:
			if s := c.streams[f.id]; s != nil && s.finalSize < 0 {
				s.msdPending = true
			}
		case sfMaxStreamsUni:
			c.maxStreamsPending = true
		case sfReset:
			if s := c.streams[f.id]; s != nil && !s.resetAcked {
				s.resetPending = true
			}
		case sfStopSending:
			if s := c.streams[f.id]; s != nil && s.finalSize < 0 && !s.resetRecv {
				s.stopPending = true
			}
		case sfRetireCID:
			c.retireQueue = append(c.retireQueue, f.id)
		}
	}
}
