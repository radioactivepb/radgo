package quic

import (
	"bytes"
	"errors"
	"math"
	"time"
)

// transportParams holds the QUIC transport parameters (RFC 9000 18.2).
type transportParams struct {
	originalDCID       []byte
	maxIdleTimeout     time.Duration
	statelessReset     []byte
	maxUDPPayload      uint64
	initialMaxData     uint64
	maxStreamDataBidiL uint64
	maxStreamDataBidiR uint64
	maxStreamDataUni   uint64
	maxStreamsBidi     uint64
	maxStreamsUni      uint64
	ackDelayExponent   uint64
	maxAckDelay        time.Duration
	disableMigration   bool
	activeCIDLimit     uint64
	initialSCID        []byte
	retrySCID          []byte
	hasInitialSCID     bool
	hasOriginalDCID    bool
	hasRetrySCID       bool
}

const (
	tpOriginalDCID       = 0x00
	tpMaxIdleTimeout     = 0x01
	tpStatelessReset     = 0x02
	tpMaxUDPPayload      = 0x03
	tpInitialMaxData     = 0x04
	tpMaxStreamDataBidiL = 0x05
	tpMaxStreamDataBidiR = 0x06
	tpMaxStreamDataUni   = 0x07
	tpMaxStreamsBidi     = 0x08
	tpMaxStreamsUni      = 0x09
	tpAckDelayExponent   = 0x0a
	tpMaxAckDelay        = 0x0b
	tpDisableMigration   = 0x0c
	tpPreferredAddress   = 0x0d
	tpActiveCIDLimit     = 0x0e
	tpInitialSCID        = 0x0f
	tpRetrySCID          = 0x10
)

func appendParam(b []byte, id uint64, v uint64) []byte {
	b = AppendVarint(b, id)
	b = AppendVarint(b, uint64(VarintLen(v)))
	return AppendVarint(b, v)
}

func appendParamBytes(b []byte, id uint64, v []byte) []byte {
	b = AppendVarint(b, id)
	b = AppendVarint(b, uint64(len(v)))
	return append(b, v...)
}

// marshalClient encodes the parameters a client is allowed to send.
func (p *transportParams) marshalClient() []byte {
	var b []byte
	b = appendParam(b, tpMaxIdleTimeout, uint64(p.maxIdleTimeout/time.Millisecond))
	b = appendParam(b, tpMaxUDPPayload, p.maxUDPPayload)
	b = appendParam(b, tpInitialMaxData, p.initialMaxData)
	b = appendParam(b, tpMaxStreamDataBidiL, p.maxStreamDataBidiL)
	b = appendParam(b, tpMaxStreamDataBidiR, p.maxStreamDataBidiR)
	b = appendParam(b, tpMaxStreamDataUni, p.maxStreamDataUni)
	b = appendParam(b, tpMaxStreamsBidi, p.maxStreamsBidi)
	b = appendParam(b, tpMaxStreamsUni, p.maxStreamsUni)
	b = appendParam(b, tpActiveCIDLimit, p.activeCIDLimit)
	b = appendParamBytes(b, tpInitialSCID, p.initialSCID)
	return b
}

var errBadParams = errors.New("quic: malformed transport parameters")

func parseParams(b []byte) (*transportParams, error) {
	p := &transportParams{
		maxUDPPayload:    65527,
		ackDelayExponent: 3,
		maxAckDelay:      25 * time.Millisecond,
		activeCIDLimit:   2,
	}
	seen := map[uint64]bool{}
	r := &reader{b: b}
	for len(r.b) > 0 {
		id := r.varint()
		l := r.varint()
		val := r.bytes(l)
		if r.err != nil {
			return nil, errBadParams
		}
		if seen[id] {
			return nil, errors.New("quic: duplicate transport parameter")
		}
		seen[id] = true
		vr := &reader{b: val}
		num := func() uint64 {
			v := vr.varint()
			if vr.err != nil || len(vr.b) != 0 {
				vr.err = errBadParams
			}
			return v
		}
		switch id {
		case tpOriginalDCID:
			p.originalDCID, p.hasOriginalDCID = bytes.Clone(val), true
		case tpMaxIdleTimeout:
			// Clamp values that would overflow time.Duration: a timeout of
			// hundreds of years means no practical limit from the peer.
			if v := num(); v > uint64(math.MaxInt64/int64(time.Millisecond)) {
				p.maxIdleTimeout = math.MaxInt64
			} else {
				p.maxIdleTimeout = time.Duration(v) * time.Millisecond
			}
		case tpStatelessReset:
			if len(val) != 16 {
				return nil, errBadParams
			}
			p.statelessReset = bytes.Clone(val)
		case tpMaxUDPPayload:
			p.maxUDPPayload = num()
		case tpInitialMaxData:
			p.initialMaxData = num()
		case tpMaxStreamDataBidiL:
			p.maxStreamDataBidiL = num()
		case tpMaxStreamDataBidiR:
			p.maxStreamDataBidiR = num()
		case tpMaxStreamDataUni:
			p.maxStreamDataUni = num()
		case tpMaxStreamsBidi:
			p.maxStreamsBidi = num()
		case tpMaxStreamsUni:
			p.maxStreamsUni = num()
		case tpAckDelayExponent:
			p.ackDelayExponent = num()
			if p.ackDelayExponent > 20 {
				return nil, errBadParams
			}
		case tpMaxAckDelay:
			v := num()
			if v >= 1<<14 {
				return nil, errBadParams
			}
			p.maxAckDelay = time.Duration(v) * time.Millisecond
		case tpDisableMigration:
			p.disableMigration = true
		case tpActiveCIDLimit:
			p.activeCIDLimit = num()
		case tpInitialSCID:
			p.initialSCID, p.hasInitialSCID = bytes.Clone(val), true
		case tpRetrySCID:
			p.retrySCID, p.hasRetrySCID = bytes.Clone(val), true
		}
		if vr.err != nil {
			return nil, errBadParams
		}
	}
	if p.maxUDPPayload < 1200 || p.maxStreamsBidi > 1<<60 || p.maxStreamsUni > 1<<60 || p.activeCIDLimit < 2 {
		return nil, errBadParams
	}
	return p, nil
}
