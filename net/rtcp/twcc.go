package rtcp

import (
	"encoding/binary"
	"time"
)

// Packet status symbols of transport-wide feedback.
const (
	statusNotReceived = 0
	statusSmallDelta  = 1
	statusLargeDelta  = 2
)

// deltaUnit is the receive delta resolution (250 µs).
const deltaUnit = 250 * time.Microsecond

// refUnit is the reference time resolution (64 ms).
const refUnit = 64 * time.Millisecond

// TWCCPacket is the fate of one transport-wide sequence number.
type TWCCPacket struct {
	Sequence uint16
	Received bool
	// Arrival is the receive time relative to the feedback's reference
	// time (only meaningful when Received). It has 250 µs resolution.
	Arrival time.Duration
}

// TransportCC is transport-wide congestion control feedback
// (draft-holmer-rmcat-transport-wide-cc-extensions-01 section 3.1).
type TransportCC struct {
	SenderSSRC uint32
	MediaSSRC  uint32
	// ReferenceTime is the arrival time base in 64 ms units (24 bits).
	ReferenceTime int32
	// FeedbackCount increments with each feedback packet (mod 256).
	FeedbackCount uint8
	// Packets lists consecutive sequence numbers from the base.
	Packets []TWCCPacket
}

// DestinationSSRC returns the media source.
func (p *TransportCC) DestinationSSRC() []uint32 { return []uint32{p.MediaSSRC} }

// Marshal encodes the feedback, choosing run-length or status vector
// chunks.
func (p *TransportCC) Marshal() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, p.SenderSSRC)
	b = binary.BigEndian.AppendUint32(b, p.MediaSSRC)
	base := uint16(0)
	if len(p.Packets) > 0 {
		base = p.Packets[0].Sequence
	}
	b = binary.BigEndian.AppendUint16(b, base)
	b = binary.BigEndian.AppendUint16(b, uint16(len(p.Packets)))
	ref := uint32(p.ReferenceTime) & 0xffffff
	b = append(b, byte(ref>>16), byte(ref>>8), byte(ref), p.FeedbackCount)

	// Symbols and deltas.
	syms := make([]uint8, len(p.Packets))
	var deltas []byte
	prev := time.Duration(0)
	for i, pk := range p.Packets {
		if !pk.Received {
			continue
		}
		d := (pk.Arrival - prev) / deltaUnit
		prev += d * deltaUnit
		if d >= 0 && d <= 255 {
			syms[i] = statusSmallDelta
			deltas = append(deltas, byte(d))
		} else {
			if d < -32768 {
				d = -32768
			} else if d > 32767 {
				d = 32767
			}
			syms[i] = statusLargeDelta
			deltas = binary.BigEndian.AppendUint16(deltas, uint16(int16(d)))
		}
	}
	for i := 0; i < len(syms); {
		// Run length when at least 7 equal symbols follow.
		run := 1
		for i+run < len(syms) && syms[i+run] == syms[i] && run < 0x1fff {
			run++
		}
		if run >= 7 {
			b = binary.BigEndian.AppendUint16(b, uint16(syms[i])<<13|uint16(run))
			i += run
			continue
		}
		// Two-bit status vector with 7 symbols, or one-bit with 14 if
		// there are no large deltas among them.
		n14 := min(14, len(syms)-i)
		oneBit := true
		for _, s := range syms[i : i+n14] {
			if s == statusLargeDelta {
				oneBit = false
			}
		}
		if oneBit {
			c := uint16(0x8000)
			for k := 0; k < 14; k++ {
				if k < n14 && syms[i+k] == statusSmallDelta {
					c |= 1 << (13 - k)
				}
			}
			b = binary.BigEndian.AppendUint16(b, c)
			i += n14
			continue
		}
		n7 := min(7, len(syms)-i)
		c := uint16(0xc000)
		for k := 0; k < n7; k++ {
			c |= uint16(syms[i+k]) << (12 - 2*k)
		}
		b = binary.BigEndian.AppendUint16(b, c)
		i += n7
	}
	b = append(b, deltas...)
	padded := (len(b) + 3) &^ 3
	pad := padded - len(b)
	if pad == 0 {
		return finish(fmtTCC, TypeRTPFB, b), nil
	}
	for i := 1; i < pad; i++ {
		b = append(b, 0)
	}
	b = append(b, byte(pad))
	out := finish(fmtTCC, TypeRTPFB, b)
	out[0] |= 0x20 // padding bit
	return out, nil
}

func parseTransportCC(b []byte) (*TransportCC, error) {
	if len(b) < 16 {
		return nil, ErrShort
	}
	p := &TransportCC{SenderSSRC: be32(b), MediaSSRC: be32(b[4:])}
	base := binary.BigEndian.Uint16(b[8:])
	count := int(binary.BigEndian.Uint16(b[10:]))
	ref := int32(uint32(b[12])<<16|uint32(b[13])<<8|uint32(b[14])) << 8 >> 8
	p.ReferenceTime = ref
	p.FeedbackCount = b[15]
	q := b[16:]
	syms := make([]uint8, 0, count)
	for len(syms) < count {
		if len(q) < 2 {
			return nil, ErrShort
		}
		c := binary.BigEndian.Uint16(q)
		q = q[2:]
		switch {
		case c&0x8000 == 0: // run length
			s := uint8(c >> 13 & 3)
			n := int(c & 0x1fff)
			for k := 0; k < n && len(syms) < count; k++ {
				syms = append(syms, s)
			}
		case c&0x4000 == 0: // one-bit vector
			for k := 0; k < 14 && len(syms) < count; k++ {
				syms = append(syms, uint8(c>>(13-k)&1))
			}
		default: // two-bit vector
			for k := 0; k < 7 && len(syms) < count; k++ {
				syms = append(syms, uint8(c>>(12-2*k)&3))
			}
		}
	}
	p.Packets = make([]TWCCPacket, count)
	arrival := time.Duration(0)
	for i, s := range syms {
		p.Packets[i].Sequence = base + uint16(i)
		switch s {
		case statusSmallDelta:
			if len(q) < 1 {
				return nil, ErrShort
			}
			arrival += time.Duration(q[0]) * deltaUnit
			q = q[1:]
		case statusLargeDelta:
			if len(q) < 2 {
				return nil, ErrShort
			}
			arrival += time.Duration(int16(binary.BigEndian.Uint16(q))) * deltaUnit
			q = q[2:]
		case statusNotReceived:
			continue
		default:
			return nil, ErrMalformed
		}
		p.Packets[i].Received = true
		p.Packets[i].Arrival = arrival
	}
	return p, nil
}

// ReferenceDuration returns the reference time as a duration.
func (p *TransportCC) ReferenceDuration() time.Duration {
	return time.Duration(p.ReferenceTime) * refUnit
}
