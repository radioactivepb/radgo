package quic

import (
	"bytes"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"time"
)

func decodePN(largest int64, truncated uint64, nbits uint) uint64 {
	expected := uint64(largest + 1)
	win := uint64(1) << nbits
	hwin := win / 2
	mask := win - 1
	cand := (expected &^ mask) | truncated
	if cand+hwin <= expected && cand < (1<<62)-win {
		return cand + win
	}
	if cand > expected+hwin && cand >= win {
		return cand - win
	}
	return cand
}

func (c *Conn) handleDatagram(d []byte, now time.Time) {
	for len(d) > 0 && c.err == nil {
		if d[0]&0x80 == 0 {
			c.handleShort(d, now)
			return
		}
		if len(d) < 7 {
			return
		}
		version := binary.BigEndian.Uint32(d[1:5])
		r := &reader{b: d[5:]}
		dcid := r.bytes(uint64(r.byte()))
		scid := r.bytes(uint64(r.byte()))
		if r.err != nil {
			return
		}
		if version == 0 {
			// RFC 9000 6.2/17.2.1: the server echoes our connection
			// IDs; anything else is not a reply to our Initial.
			if bytes.Equal(dcid, c.scid) && bytes.Equal(scid, c.dcid) {
				c.handleVersionNegotiation(r.b)
			}
			return
		}
		if version != 1 {
			return
		}
		typ := (d[0] >> 4) & 3
		if !bytes.Equal(dcid, c.scid) {
			return
		}
		if typ == 3 {
			c.handleRetry(d, scid)
			return
		}
		if typ == 0 {
			r.bytes(r.varint()) // token
		}
		length := r.varint()
		if r.err != nil || length > uint64(len(r.b)) {
			return
		}
		pnOff := len(d) - len(r.b)
		pkt := d[:pnOff+int(length)]
		d = d[pnOff+int(length):]
		var sp *pnSpace
		switch typ {
		case 0:
			sp = c.spaces[spaceInitial]
		case 2:
			sp = c.spaces[spaceHandshake]
		default:
			continue // 0-RTT is never sent to clients
		}
		c.handlePacket(sp, pkt, pnOff, scid, now)
	}
}

func (c *Conn) handleVersionNegotiation(list []byte) {
	if c.gotServerPacket {
		return
	}
	for len(list) >= 4 {
		if binary.BigEndian.Uint32(list) == 1 {
			return // spurious: v1 is supported, ignore
		}
		list = list[4:]
	}
	c.closeLocked(ErrVersionNegotiation, false)
}

func (c *Conn) handleRetry(pkt, scid []byte) {
	if c.gotRetry || c.gotServerPacket || len(scid) == 0 || bytes.Equal(scid, c.dcid) {
		return
	}
	hdr := 1 + 4 + 1 + int(pkt[5]) + 1 + len(scid)
	if len(pkt) < hdr+16+1 || !retryTagValid(c.odcid, pkt) {
		return
	}
	c.gotRetry = true
	c.retrySCID = append([]byte(nil), scid...)
	c.dcid = c.retrySCID
	c.token = append([]byte(nil), pkt[hdr:len(pkt)-16]...)
	sp := c.spaces[spaceInitial]
	sp.sendKeys, sp.recvKeys = initialKeys(c.dcid)
	for _, p := range sp.sent {
		c.removeFromFlight(sp, p)
	}
	sp.sent = map[uint64]*sentPacket{}
	sp.lossTime = time.Time{}
	sp.cryptoLost = []span{{0, sp.cryptoNext}}
	sp.cryptoAcked = nil
}

func (c *Conn) handleShort(d []byte, now time.Time) {
	if len(d) < 1+len(c.scid) || !bytes.Equal(d[1:1+len(c.scid)], c.scid) {
		c.checkReset(d)
		return
	}
	if !c.handlePacket(c.spaces[spaceApp], d, 1+len(c.scid), nil, now) {
		c.checkReset(d)
	}
}

func (c *Conn) checkReset(d []byte) {
	if len(d) < 21 {
		return
	}
	tail := d[len(d)-16:]
	for _, t := range c.resetTokens {
		if subtle.ConstantTimeCompare(t, tail) == 1 {
			c.closeLocked(ErrStatelessReset, false)
			return
		}
	}
}

// handlePacket removes protection and processes one packet. It reports
// whether the packet decrypted.
func (c *Conn) handlePacket(sp *pnSpace, pkt []byte, pnOff int, scid []byte, now time.Time) bool {
	k := sp.recvKeys
	if k == nil || sp.discarded || len(pkt) < pnOff+20 {
		return false
	}
	long := pkt[0]&0x80 != 0
	mask := k.hp(pkt[pnOff+4 : pnOff+20])
	first := pkt[0]
	if long {
		first ^= mask[0] & 0x0f
	} else {
		first ^= mask[0] & 0x1f
	}
	pnLen := int(first&3) + 1
	var trunc uint64
	hdr := make([]byte, pnOff+pnLen)
	copy(hdr, pkt[:pnOff+pnLen])
	hdr[0] = first
	for i := 0; i < pnLen; i++ {
		hdr[pnOff+i] ^= mask[1+i]
		trunc = trunc<<8 | uint64(hdr[pnOff+i])
	}
	pn := decodePN(sp.largestRecv, trunc, uint(pnLen*8))
	ct := pkt[pnOff+pnLen:]
	var payload []byte
	var err error
	phaseChange := false
	if !long && sp.id == spaceApp {
		phase := first&0x04 != 0
		switch {
		case phase == c.recvPhase:
			payload, err = k.aead.Open(nil, k.nonce(pn), ct, hdr)
		case c.recvPrev != nil && pn < c.phaseStart:
			payload, err = c.recvPrev.aead.Open(nil, c.recvPrev.nonce(pn), ct, hdr)
		case c.recvNext != nil:
			payload, err = c.recvNext.aead.Open(nil, c.recvNext.nonce(pn), ct, hdr)
			phaseChange = err == nil
		default:
			return false
		}
	} else {
		payload, err = k.aead.Open(nil, k.nonce(pn), ct, hdr)
	}
	if err != nil {
		return false
	}
	if (long && first&0x0c != 0) || (!long && first&0x18 != 0) {
		c.closeWithTransportError(&TransportError{Code: ProtocolViolation, Reason: "reserved bits set"})
		return true
	}
	if phaseChange {
		if !c.confirmed {
			c.closeWithTransportError(&TransportError{Code: KeyUpdateError, Reason: "key update before handshake confirmed"})
			return true
		}
		c.recvPrev = sp.recvKeys
		sp.recvKeys = c.recvNext
		c.recvNext = c.recvNext.next()
		c.recvPhase = !c.recvPhase
		c.phaseStart = pn
		if c.sendPhase != c.recvPhase {
			sp.sendKeys = sp.sendKeys.next()
			c.sendPhase = c.recvPhase
		}
	}
	if sp.recvd.has(pn) || pn < sp.recvFloor {
		return true // duplicate, or too old to tell
	}
	if !c.gotServerPacket && long && scid != nil {
		c.gotServerPacket = true
		c.dcid = append([]byte(nil), scid...)
	}
	c.gotServerPacket = true
	elicit, ferr := c.handleFrames(sp, payload, now)
	if ferr != nil {
		var te *TransportError
		if errors.As(ferr, &te) {
			c.closeWithTransportError(te)
		} else {
			c.closeWithTransportError(&TransportError{Code: InternalError, Reason: ferr.Error()})
		}
		return true
	}
	if c.err != nil {
		return true
	}
	sp.recvd.add(pn, pn+1)
	if len(sp.recvd) > 64 {
		sp.recvd = sp.recvd[len(sp.recvd)-64:]
		// Packets below the forgotten ranges can no longer be told
		// apart from duplicates; treat them as such.
		sp.recvFloor = sp.recvd[0].start
	}
	if int64(pn) > sp.largestRecv {
		sp.largestRecv = int64(pn)
		sp.largestRecvTime = now
	}
	c.lastActivity = now
	c.elicitedSince = false
	if elicit {
		sp.ackPending = true
		sp.unackedElicit++
		if sp.id == spaceApp && sp.ackDeadline.IsZero() {
			sp.ackDeadline = now.Add(20 * time.Millisecond)
		}
	}
	return true
}

func frameErr(r string) error { return &TransportError{Code: FrameEncodingError, Reason: r} }

func (c *Conn) handleFrames(sp *pnSpace, p []byte, now time.Time) (bool, error) {
	if len(p) == 0 {
		return false, &TransportError{Code: ProtocolViolation, Reason: "empty packet"}
	}
	r := &reader{b: p}
	elicit := false
	for len(r.b) > 0 {
		typ := r.varint()
		if r.err != nil {
			return false, frameErr("bad frame type")
		}
		if typ != 0x00 && typ != 0x02 && typ != 0x03 && typ != 0x1c && typ != 0x1d {
			elicit = true
		}
		if sp.id != spaceApp {
			switch typ {
			case 0x00, 0x01, 0x02, 0x03, 0x06, 0x1c:
			default:
				return false, &TransportError{Code: ProtocolViolation, Reason: "frame not allowed in handshake packet"}
			}
		}
		switch {
		case typ == 0x00, typ == 0x01:
		case typ == 0x02 || typ == 0x03:
			largest := r.varint()
			delay := r.varint()
			count := r.varint()
			first := r.varint()
			if r.err != nil || first > largest {
				return false, frameErr("bad ACK")
			}
			ranges := []span{{largest - first, largest + 1}}
			smallest := largest - first
			for i := uint64(0); i < count; i++ {
				gap, l := r.varint(), r.varint()
				if r.err != nil || gap+2 > smallest || l > smallest-gap-2 {
					return false, frameErr("bad ACK range")
				}
				hi := smallest - gap - 2
				smallest = hi - l
				ranges = append(ranges, span{smallest, hi + 1})
			}
			if typ == 0x03 {
				r.varint()
				r.varint()
				r.varint()
			}
			if r.err != nil {
				return false, frameErr("bad ACK")
			}
			exp := uint64(3)
			if c.peer != nil {
				exp = c.peer.ackDelayExponent
			}
			// Clamp so a huge value cannot overflow the Duration.
			ad := time.Hour
			if delay < uint64(time.Hour/time.Microsecond)>>exp {
				ad = time.Duration(delay<<exp) * time.Microsecond
			}
			if err := c.onAckReceived(sp, ranges, ad, now); err != nil {
				return false, err
			}
		case typ == 0x04: // RESET_STREAM
			id, code, final := r.varint(), r.varint(), r.varint()
			if r.err != nil {
				return false, frameErr("bad RESET_STREAM")
			}
			s, err := c.getStream(id, true)
			if err != nil {
				return false, err
			}
			if s != nil {
				if !s.recv {
					return false, &TransportError{Code: StreamStateError}
				}
				if err := s.onReset(code, final); err != nil {
					return false, err
				}
				if c.recvData > c.recvMaxData {
					return false, &TransportError{Code: FlowControlError}
				}
				c.maybeRemove(s)
			}
		case typ == 0x05: // STOP_SENDING
			id, code := r.varint(), r.varint()
			if r.err != nil {
				return false, frameErr("bad STOP_SENDING")
			}
			s, err := c.getStream(id, false)
			if err != nil {
				return false, err
			}
			if s != nil {
				if !s.send {
					return false, &TransportError{Code: StreamStateError}
				}
				s.resetLocked(code, &StreamError{StreamID: id, Code: code, Remote: true})
			}
		case typ == 0x06: // CRYPTO
			off := r.varint()
			data := r.bytes(r.varint())
			if r.err != nil {
				return false, frameErr("bad CRYPTO")
			}
			if err := c.handleCrypto(sp, off, data); err != nil {
				return false, err
			}
		case typ == 0x07: // NEW_TOKEN
			r.bytes(r.varint())
		case typ >= 0x08 && typ <= 0x0f: // STREAM
			id := r.varint()
			var off uint64
			if typ&0x04 != 0 {
				off = r.varint()
			}
			var data []byte
			if typ&0x02 != 0 {
				data = r.bytes(r.varint())
			} else {
				data = r.b
				r.b = nil
			}
			if r.err != nil || off+uint64(len(data)) > MaxVarint {
				return false, frameErr("bad STREAM")
			}
			s, err := c.getStream(id, true)
			if err != nil {
				return false, err
			}
			if s != nil {
				if !s.recv {
					return false, &TransportError{Code: StreamStateError}
				}
				if err := s.receive(off, data, typ&0x01 != 0); err != nil {
					return false, err
				}
			}
		case typ == 0x10:
			v := r.varint()
			if v > c.peerMaxData {
				c.peerMaxData = v
			}
		case typ == 0x11:
			id, v := r.varint(), r.varint()
			if r.err != nil {
				return false, frameErr("bad MAX_STREAM_DATA")
			}
			s, err := c.getStream(id, false)
			if err != nil {
				return false, err
			}
			if s != nil && v > s.sendMax {
				s.sendMax = v
			}
		case typ == 0x12, typ == 0x13:
			v := r.varint()
			if v > 1<<60 {
				return false, frameErr("bad MAX_STREAMS")
			}
			if typ == 0x12 && v > c.peerMaxBidi {
				c.peerMaxBidi = v
			} else if typ == 0x13 && v > c.peerMaxUni {
				c.peerMaxUni = v
			}
			signal(c.streamsNotify)
		case typ == 0x14, typ == 0x16, typ == 0x17:
			r.varint()
		case typ == 0x15:
			r.varint()
			r.varint()
		case typ == 0x18: // NEW_CONNECTION_ID
			seq, prior := r.varint(), r.varint()
			cid := r.bytes(uint64(r.byte()))
			tok := r.bytes(16)
			if r.err != nil || len(cid) == 0 || len(cid) > 20 || prior > seq {
				return false, frameErr("bad NEW_CONNECTION_ID")
			}
			if err := c.newConnectionID(seq, prior, cid, tok); err != nil {
				return false, err
			}
		case typ == 0x19:
			r.varint()
		case typ == 0x1a:
			var d [8]byte
			copy(d[:], r.bytes(8))
			if r.err == nil && len(c.pathResp) < 16 {
				c.pathResp = append(c.pathResp, d)
			}
		case typ == 0x1b:
			r.bytes(8)
		case typ == 0x1c, typ == 0x1d:
			code := r.varint()
			if typ == 0x1c {
				r.varint()
			}
			reason := r.bytes(r.varint())
			if r.err != nil {
				return false, frameErr("bad CONNECTION_CLOSE")
			}
			if typ == 0x1c {
				c.closeLocked(&TransportError{Code: code, Reason: string(reason), Remote: true}, false)
			} else {
				c.closeLocked(&ApplicationError{Code: code, Reason: string(reason), Remote: true}, false)
			}
			return false, nil
		case typ == 0x1e: // HANDSHAKE_DONE
			if !c.confirmed {
				c.confirmed = true
				c.discardSpace(c.spaces[spaceHandshake])
			}
		default:
			return false, frameErr("unknown frame type")
		}
		if r.err != nil {
			return false, frameErr("truncated frame")
		}
	}
	return elicit, nil
}

func (c *Conn) newConnectionID(seq, prior uint64, cid, tok []byte) error {
	if len(c.dcid) == 0 {
		return &TransportError{Code: ProtocolViolation, Reason: "NEW_CONNECTION_ID with zero-length connection IDs in use"}
	}
	for _, p := range c.peerCIDs {
		if p.seq == seq {
			if !bytes.Equal(p.cid, cid) {
				return &TransportError{Code: ProtocolViolation, Reason: "connection ID sequence number reused"}
			}
			return nil
		}
	}
	if prior > c.retirePrior {
		c.retirePrior = prior
	}
	if seq < c.retirePrior {
		// Already told to retire it: do so without ever using it.
		if len(c.retireQueue) >= maxRetireQueue {
			return &TransportError{Code: ConnectionIDLimitError, Reason: "too many retired connection IDs"}
		}
		c.retireQueue = append(c.retireQueue, seq)
		return nil
	}
	c.peerCIDs = append(c.peerCIDs, peerCID{seq: seq, cid: append([]byte(nil), cid...), token: append([]byte(nil), tok...)})
	kept := c.peerCIDs[:0]
	for _, p := range c.peerCIDs {
		if p.seq < c.retirePrior {
			c.retireQueue = append(c.retireQueue, p.seq)
		} else {
			kept = append(kept, p)
		}
	}
	c.peerCIDs = kept
	if len(c.peerCIDs) > activeCIDLimit {
		return &TransportError{Code: ConnectionIDLimitError}
	}
	if len(c.retireQueue) > maxRetireQueue {
		return &TransportError{Code: ConnectionIDLimitError, Reason: "too many retired connection IDs"}
	}
	c.resetTokens = c.resetTokens[:0]
	for _, p := range c.peerCIDs {
		if len(p.token) == 16 {
			c.resetTokens = append(c.resetTokens, p.token)
		}
	}
	if c.dcidSeq < c.retirePrior {
		// kept holds at least the ID just added.
		c.dcid = kept[0].cid
		c.dcidSeq = kept[0].seq
	}
	return nil
}

func (c *Conn) handleCrypto(sp *pnSpace, off uint64, data []byte) error {
	end := off + uint64(len(data))
	if end <= sp.cryptoOff {
		return nil
	}
	if end-sp.cryptoOff > 1<<20 {
		return &TransportError{Code: CryptoBufferExceeded}
	}
	if off > sp.cryptoOff {
		sp.cryptoRecv = insertChunk(sp.cryptoRecv, off, data)
		if len(sp.cryptoRecv) > maxChunks {
			return &TransportError{Code: CryptoBufferExceeded}
		}
		return nil
	}
	buf := append([]byte(nil), data[sp.cryptoOff-off:]...)
	sp.cryptoOff = end
	for len(sp.cryptoRecv) > 0 && sp.cryptoRecv[0].off <= sp.cryptoOff {
		ch := sp.cryptoRecv[0]
		sp.cryptoRecv = sp.cryptoRecv[1:]
		if e := ch.off + uint64(len(ch.data)); e > sp.cryptoOff {
			buf = append(buf, ch.data[sp.cryptoOff-ch.off:]...)
			sp.cryptoOff = e
		}
	}
	lvl := []tls.QUICEncryptionLevel{tls.QUICEncryptionLevelInitial, tls.QUICEncryptionLevelHandshake, tls.QUICEncryptionLevelApplication}[sp.id]
	if err := c.tls.HandleData(lvl, buf); err != nil {
		return tlsError(err)
	}
	if err := c.processTLS(); err != nil {
		return tlsError(err)
	}
	return nil
}

func tlsError(err error) error {
	var te *TransportError
	if errors.As(err, &te) {
		return te
	}
	var ae tls.AlertError
	if errors.As(err, &ae) {
		return &TransportError{Code: CryptoErrorBase + uint64(ae), Reason: err.Error(), Err: err}
	}
	return &TransportError{Code: CryptoErrorBase + 80, Reason: err.Error(), Err: err}
}

func (c *Conn) discardSpace(sp *pnSpace) {
	if sp.discarded {
		return
	}
	for _, p := range sp.sent {
		c.removeFromFlight(sp, p)
	}
	sp.sent = nil
	sp.discarded = true
	sp.sendKeys, sp.recvKeys = nil, nil
	sp.lossTime = time.Time{}
	sp.ackPending = false
	sp.cryptoLost, sp.cryptoRecv = nil, nil
	c.ptoCount = 0
}
