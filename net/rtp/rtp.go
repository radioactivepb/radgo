// Package rtp implements RTP packets (RFC 3550) with header extensions
// (RFC 8285), payload formats for Opus (RFC 7587), VP8 (RFC 7741) and
// H.264 (RFC 6184), retransmission packets (RFC 4588), and the receive
// side helpers real-time media needs: sequence number unwrapping, a jitter
// buffer and a sample builder that turns packets back into frames.
//
// Sending: a Packetizer splits encoded frames into packets:
//
//	p := rtp.NewPacketizer(1200, 111, ssrc, rtp.OpusPayloader{}, 48000)
//	for _, pkt := range p.Packetize(opusFrame, 960) { send(pkt.Marshal()) }
//
// Receiving: parse with Unmarshal and feed a SampleBuilder:
//
//	sb := rtp.NewSampleBuilder(&rtp.VP8Depacketizer{}, 90000, 100*time.Millisecond)
//	sb.Push(pkt)
//	for s := sb.Pop(); s != nil; s = sb.Pop() { decode(s.Data) }
//
// RTCP lives in net/rtcp and SRTP in net/srtp.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Not yet checked against another
// implementation beyond one recorded Chrome packet.
package rtp

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// HeaderSize is the size of the fixed RTP header.
const HeaderSize = 12

// Extension profiles (RFC 8285).
const (
	ProfileOneByte uint16 = 0xBEDE
	ProfileTwoByte uint16 = 0x1000
)

// Errors.
var (
	ErrShort   = errors.New("rtp: packet too short")
	ErrVersion = errors.New("rtp: not RTP version 2")
	ErrExtID   = errors.New("rtp: bad header extension id")
)

// Extension is one RFC 8285 header extension element.
type Extension struct {
	ID      uint8
	Payload []byte
}

// Header is an RTP header.
type Header struct {
	Padding        bool
	Marker         bool
	PayloadType    uint8
	SequenceNumber uint16
	Timestamp      uint32
	SSRC           uint32
	CSRC           []uint32
	// Extension is true when the header has an extension block.
	Extension bool
	// ExtensionProfile is 0xBEDE (one-byte), 0x1000 (two-byte) or another
	// profile, whose raw data is then in ExtensionData.
	ExtensionProfile uint16
	Extensions       []Extension
	// ExtensionData holds the raw block for profiles other than RFC 8285.
	ExtensionData []byte
}

// Packet is an RTP packet. Unmarshal fills it with slices that reference
// the input buffer.
type Packet struct {
	Header
	Payload []byte
	// PaddingSize is the number of padding bytes (including the count
	// byte) when Padding is set.
	PaddingSize uint8
}

// Unmarshal parses an RTP packet.
func (p *Packet) Unmarshal(b []byte) error {
	n, err := p.Header.unmarshal(b)
	if err != nil {
		return err
	}
	end := len(b)
	p.PaddingSize = 0
	if p.Padding {
		if end <= n {
			return ErrShort
		}
		pad := b[end-1]
		if pad == 0 || int(pad) > end-n {
			return ErrShort
		}
		p.PaddingSize = pad
		end -= int(pad)
	}
	p.Payload = b[n:end]
	return nil
}

func (h *Header) unmarshal(b []byte) (int, error) {
	if len(b) < HeaderSize {
		return 0, ErrShort
	}
	if b[0]>>6 != 2 {
		return 0, ErrVersion
	}
	h.Padding = b[0]&0x20 != 0
	h.Extension = b[0]&0x10 != 0
	cc := int(b[0] & 0x0f)
	h.Marker = b[1]&0x80 != 0
	h.PayloadType = b[1] & 0x7f
	h.SequenceNumber = binary.BigEndian.Uint16(b[2:])
	h.Timestamp = binary.BigEndian.Uint32(b[4:])
	h.SSRC = binary.BigEndian.Uint32(b[8:])
	n := HeaderSize
	if len(b) < n+4*cc {
		return 0, ErrShort
	}
	h.CSRC = h.CSRC[:0]
	for i := 0; i < cc; i++ {
		h.CSRC = append(h.CSRC, binary.BigEndian.Uint32(b[n:]))
		n += 4
	}
	h.Extensions = h.Extensions[:0]
	h.ExtensionData = nil
	h.ExtensionProfile = 0
	if h.Extension {
		if len(b) < n+4 {
			return 0, ErrShort
		}
		h.ExtensionProfile = binary.BigEndian.Uint16(b[n:])
		l := 4 * int(binary.BigEndian.Uint16(b[n+2:]))
		n += 4
		if len(b) < n+l {
			return 0, ErrShort
		}
		data := b[n : n+l]
		n += l
		switch h.ExtensionProfile {
		case ProfileOneByte:
			for i := 0; i < len(data); {
				if data[i] == 0 {
					i++ // padding
					continue
				}
				id := data[i] >> 4
				size := int(data[i]&0x0f) + 1
				if id == 15 {
					break // reserved: stop parsing (RFC 8285 4.2)
				}
				i++
				if i+size > len(data) {
					return 0, ErrShort
				}
				h.Extensions = append(h.Extensions, Extension{id, data[i : i+size : i+size]})
				i += size
			}
		case ProfileTwoByte:
			for i := 0; i < len(data); {
				if data[i] == 0 {
					i++
					continue
				}
				if i+2 > len(data) {
					return 0, ErrShort
				}
				id, size := data[i], int(data[i+1])
				i += 2
				if i+size > len(data) {
					return 0, ErrShort
				}
				h.Extensions = append(h.Extensions, Extension{id, data[i : i+size : i+size]})
				i += size
			}
		default:
			h.ExtensionData = data
		}
	}
	return n, nil
}

// MarshalSize returns the encoded size of the header.
func (h *Header) MarshalSize() int {
	n := HeaderSize + 4*len(h.CSRC)
	if h.extensionUsed() {
		n += 4 + h.extLen()
	}
	return n
}

func (h *Header) extensionUsed() bool {
	return h.Extension || len(h.Extensions) > 0 || len(h.ExtensionData) > 0
}

func (h *Header) profile() uint16 {
	if h.ExtensionProfile != 0 {
		return h.ExtensionProfile
	}
	for _, e := range h.Extensions {
		if e.ID > 14 || len(e.Payload) == 0 || len(e.Payload) > 16 {
			return ProfileTwoByte
		}
	}
	return ProfileOneByte
}

func (h *Header) extLen() int {
	var n int
	switch h.profile() {
	case ProfileOneByte:
		for _, e := range h.Extensions {
			n += 1 + len(e.Payload)
		}
	case ProfileTwoByte:
		for _, e := range h.Extensions {
			n += 2 + len(e.Payload)
		}
	default:
		n = len(h.ExtensionData)
	}
	return (n + 3) &^ 3
}

// AppendMarshal appends the encoded header to b.
func (h *Header) AppendMarshal(b []byte) ([]byte, error) {
	if len(h.CSRC) > 15 {
		return nil, errors.New("rtp: more than 15 CSRCs")
	}
	b0 := byte(2<<6) | byte(len(h.CSRC))
	if h.Padding {
		b0 |= 0x20
	}
	ext := h.extensionUsed()
	if ext {
		b0 |= 0x10
	}
	b1 := h.PayloadType & 0x7f
	if h.Marker {
		b1 |= 0x80
	}
	b = append(b, b0, b1)
	b = binary.BigEndian.AppendUint16(b, h.SequenceNumber)
	b = binary.BigEndian.AppendUint32(b, h.Timestamp)
	b = binary.BigEndian.AppendUint32(b, h.SSRC)
	for _, c := range h.CSRC {
		b = binary.BigEndian.AppendUint32(b, c)
	}
	if !ext {
		return b, nil
	}
	prof := h.profile()
	l := h.extLen()
	b = binary.BigEndian.AppendUint16(b, prof)
	b = binary.BigEndian.AppendUint16(b, uint16(l/4))
	start := len(b)
	switch prof {
	case ProfileOneByte:
		for _, e := range h.Extensions {
			if e.ID < 1 || e.ID > 14 || len(e.Payload) < 1 || len(e.Payload) > 16 {
				return nil, ErrExtID
			}
			b = append(b, e.ID<<4|byte(len(e.Payload)-1))
			b = append(b, e.Payload...)
		}
	case ProfileTwoByte:
		for _, e := range h.Extensions {
			if e.ID < 1 || len(e.Payload) > 255 {
				return nil, ErrExtID
			}
			b = append(b, e.ID, byte(len(e.Payload)))
			b = append(b, e.Payload...)
		}
	default:
		b = append(b, h.ExtensionData...)
	}
	for len(b)-start < l {
		b = append(b, 0)
	}
	return b, nil
}

// GetExtension returns the payload of extension id.
func (h *Header) GetExtension(id uint8) ([]byte, bool) {
	for _, e := range h.Extensions {
		if e.ID == id {
			return e.Payload, true
		}
	}
	return nil, false
}

// SetExtension adds or replaces extension id. The profile is chosen when
// marshalling: one-byte unless an element needs two-byte form.
func (h *Header) SetExtension(id uint8, payload []byte) error {
	if id == 0 {
		return ErrExtID
	}
	h.Extension = true
	for i := range h.Extensions {
		if h.Extensions[i].ID == id {
			h.Extensions[i].Payload = payload
			return nil
		}
	}
	h.Extensions = append(h.Extensions, Extension{id, payload})
	return nil
}

// DelExtension removes extension id.
func (h *Header) DelExtension(id uint8) {
	for i := range h.Extensions {
		if h.Extensions[i].ID == id {
			h.Extensions = append(h.Extensions[:i], h.Extensions[i+1:]...)
			break
		}
	}
	if len(h.Extensions) == 0 && len(h.ExtensionData) == 0 {
		h.Extension = false
	}
}

// Marshal returns the encoded packet. It panics if AppendMarshal would
// return an error (for example an invalid extension ID or Padding set with
// PaddingSize 0); use AppendMarshal when the packet comes from outside.
func (p *Packet) Marshal() []byte {
	b, err := p.AppendMarshal(make([]byte, 0, p.MarshalSize()))
	if err != nil {
		panic(err)
	}
	return b
}

// MarshalSize returns the encoded size of the packet.
func (p *Packet) MarshalSize() int {
	n := p.Header.MarshalSize() + len(p.Payload)
	if p.Padding {
		n += int(p.PaddingSize)
	}
	return n
}

// AppendMarshal appends the encoded packet to b.
func (p *Packet) AppendMarshal(b []byte) ([]byte, error) {
	if p.Padding && p.PaddingSize == 0 {
		return nil, errors.New("rtp: Padding set with PaddingSize 0")
	}
	b, err := p.Header.AppendMarshal(b)
	if err != nil {
		return nil, err
	}
	b = append(b, p.Payload...)
	if p.Padding {
		for i := 1; i < int(p.PaddingSize); i++ {
			b = append(b, 0)
		}
		b = append(b, p.PaddingSize)
	}
	return b, nil
}

// Clone returns a deep copy of p.
func (p *Packet) Clone() *Packet {
	c := *p
	c.CSRC = append([]uint32(nil), p.CSRC...)
	c.Extensions = make([]Extension, len(p.Extensions))
	for i, e := range p.Extensions {
		c.Extensions[i] = Extension{e.ID, append([]byte(nil), e.Payload...)}
	}
	c.ExtensionData = append([]byte(nil), p.ExtensionData...)
	c.Payload = append([]byte(nil), p.Payload...)
	return &c
}

// String returns the Packet as readable text.
func (p *Packet) String() string {
	return fmt.Sprintf("RTP pt=%d seq=%d ts=%d ssrc=%08x marker=%v payload=%d", p.PayloadType,
		p.SequenceNumber, p.Timestamp, p.SSRC, p.Marker, len(p.Payload))
}

// SeqLess reports whether sequence number a precedes b, modulo 2^16.
func SeqLess(a, b uint16) bool { return a != b && b-a < 0x8000 }

// SeqDiff returns b - a as a signed distance modulo 2^16.
func SeqDiff(a, b uint16) int { return int(int16(b - a)) }

// Unwrapper extends 16-bit sequence numbers to 64 bits, following wraps in
// both directions. The zero value is ready to use.
type Unwrapper struct {
	last    int64
	started bool
}

// Unwrap returns the extended value of seq.
func (u *Unwrapper) Unwrap(seq uint16) int64 {
	if !u.started {
		u.started = true
		u.last = int64(seq)
		return u.last
	}
	d := int64(int16(seq - uint16(u.last)))
	u.last += d
	return u.last
}

// IsRTCP reports whether a packet multiplexed with RTP (RFC 5761) is RTCP:
// the version is 2 and the second byte is an RTCP packet type from 192 to
// 223 (an RTP payload type of 64 to 95 with the marker bit set).
func IsRTCP(b []byte) bool {
	return len(b) >= 2 && b[0]>>6 == 2 && b[1] >= 192 && b[1] <= 223
}
