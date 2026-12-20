package rtp

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
)

// Payloader splits one encoded frame into RTP payloads of at most mtu
// bytes each.
type Payloader interface {
	Payload(mtu int, frame []byte) [][]byte
}

// Depacketizer turns RTP payloads back into frame data.
type Depacketizer interface {
	// Depacketize returns the frame bytes carried by one payload. It may
	// return nil while a fragmented unit is still incomplete.
	Depacketize(payload []byte) ([]byte, error)
	// IsPartitionHead reports whether payload starts a frame.
	IsPartitionHead(payload []byte) bool
	// IsPartitionTail reports whether payload ends a frame.
	IsPartitionTail(marker bool, payload []byte) bool
}

// ErrBadPayload is returned for payloads that violate their format.
var ErrBadPayload = errors.New("rtp: malformed payload")

// OpusPayloader carries one Opus packet per RTP packet (RFC 7587).
type OpusPayloader struct{}

// Payload returns frame as the single payload.
func (OpusPayloader) Payload(mtu int, frame []byte) [][]byte {
	if len(frame) == 0 {
		return nil
	}
	return [][]byte{append([]byte(nil), frame...)}
}

// OpusDepacketizer is the receive side of OpusPayloader.
type OpusDepacketizer struct{}

// Depacketize returns the payload unchanged.
func (OpusDepacketizer) Depacketize(p []byte) ([]byte, error) {
	if len(p) == 0 {
		return nil, ErrBadPayload
	}
	return p, nil
}

// IsPartitionHead is always true for Opus.
func (OpusDepacketizer) IsPartitionHead([]byte) bool { return true }

// IsPartitionTail is always true for Opus.
func (OpusDepacketizer) IsPartitionTail(bool, []byte) bool { return true }

// VP8Payloader implements RFC 7741 with a 15-bit picture ID, which
// receivers use to detect lost frames.
type VP8Payloader struct {
	pictureID uint16
	started   bool
}

// Payload splits a VP8 frame.
func (v *VP8Payloader) Payload(mtu int, frame []byte) [][]byte {
	if !v.started {
		var b [2]byte
		rand.Read(b[:])
		v.pictureID = binary.BigEndian.Uint16(b[:]) & 0x7fff
		v.started = true
	}
	const hdr = 4 // X|S|PID, I, M|PictureID(15)
	room := mtu - hdr
	if room < 1 || len(frame) == 0 {
		return nil
	}
	var out [][]byte
	for off := 0; off < len(frame); off += room {
		n := min(room, len(frame)-off)
		p := make([]byte, hdr+n)
		p[0] = 0x80 // X
		if off == 0 {
			p[0] |= 0x10 // S, partition 0
		}
		p[1] = 0x80 // I
		p[2] = 0x80 | byte(v.pictureID>>8)
		p[3] = byte(v.pictureID)
		copy(p[hdr:], frame[off:off+n])
		out = append(out, p)
	}
	v.pictureID = (v.pictureID + 1) & 0x7fff
	return out
}

// VP8Depacketizer is the receive side of RFC 7741.
type VP8Depacketizer struct {
	// PictureID of the last payload, when present (-1 otherwise).
	PictureID int
	// KeyFrame reports whether the last head payload started a key frame.
	KeyFrame bool
}

func vp8DescriptorLen(p []byte) (int, bool) {
	if len(p) < 1 {
		return 0, false
	}
	n := 1
	if p[0]&0x80 != 0 { // X
		if len(p) < 2 {
			return 0, false
		}
		x := p[1]
		n = 2
		if x&0x80 != 0 { // I
			if len(p) < n+1 {
				return 0, false
			}
			if p[n]&0x80 != 0 {
				n += 2
			} else {
				n++
			}
		}
		if x&0x40 != 0 { // L
			n++
		}
		if x&0x30 != 0 { // T or K
			n++
		}
	}
	return n, n <= len(p)
}

// Depacketize strips the payload descriptor.
func (d *VP8Depacketizer) Depacketize(p []byte) ([]byte, error) {
	n, ok := vp8DescriptorLen(p)
	if !ok || n >= len(p) {
		return nil, ErrBadPayload
	}
	d.PictureID = -1
	if p[0]&0x80 != 0 && p[1]&0x80 != 0 {
		if p[2]&0x80 != 0 {
			d.PictureID = int(binary.BigEndian.Uint16(p[2:]) & 0x7fff)
		} else {
			d.PictureID = int(p[2] & 0x7f)
		}
	}
	if d.IsPartitionHead(p) {
		// VP8 frame tag: bit 0 of the first byte is 0 for key frames.
		d.KeyFrame = p[n]&1 == 0
	}
	return p[n:], nil
}

// IsPartitionHead reports S=1 with partition index 0.
func (d *VP8Depacketizer) IsPartitionHead(p []byte) bool {
	return len(p) > 0 && p[0]&0x10 != 0 && p[0]&0x07 == 0
}

// IsPartitionTail is the RTP marker bit.
func (d *VP8Depacketizer) IsPartitionTail(marker bool, _ []byte) bool { return marker }

// H264Payloader implements RFC 6184 packetization mode 1: single NAL unit
// packets, STAP-A aggregation of small NAL units and FU-A fragmentation.
// Frames are Annex B byte streams (start-code separated NAL units).
type H264Payloader struct {
	// DisableSTAPA sends every NAL unit separately.
	DisableSTAPA bool
}

// SplitAnnexB returns the NAL units in an Annex B byte stream.
func SplitAnnexB(b []byte) [][]byte {
	var nals [][]byte
	start := -1
	for i := 0; i+2 < len(b); {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			if start >= 0 {
				end := i
				if end > start && b[end-1] == 0 {
					end--
				}
				nals = append(nals, b[start:end])
			}
			i += 3
			start = i
			continue
		}
		i++
	}
	if start >= 0 && start < len(b) {
		nals = append(nals, b[start:])
	} else if start < 0 && len(b) > 0 {
		nals = append(nals, b) // no start codes: a single NAL unit
	}
	return nals
}

// Payload packetizes an Annex B access unit.
func (h *H264Payloader) Payload(mtu int, frame []byte) [][]byte {
	var out [][]byte
	var stap []byte
	stapCount := 0
	flush := func() {
		if stapCount == 1 {
			// A one-element STAP-A is just a single NAL unit packet.
			out = append(out, stap[3:])
		} else if stapCount > 1 {
			out = append(out, stap)
		}
		stap, stapCount = nil, 0
	}
	for _, nal := range SplitAnnexB(frame) {
		if len(nal) == 0 {
			continue
		}
		typ := nal[0] & 0x1f
		if typ == 9 || typ == 12 { // access unit delimiter, filler
			continue
		}
		if len(nal) <= mtu {
			if !h.DisableSTAPA && len(nal)+2 <= mtu-1 {
				if stapCount > 0 && len(stap)+2+len(nal) > mtu {
					flush()
				}
				if stapCount == 0 {
					stap = []byte{0}
				}
				stap[0] = max(stap[0]&0x60, nal[0]&0x60) | 24
				stap = binary.BigEndian.AppendUint16(stap, uint16(len(nal)))
				stap = append(stap, nal...)
				stapCount++
				continue
			}
			flush()
			out = append(out, append([]byte(nil), nal...))
			continue
		}
		flush()
		// FU-A.
		room := mtu - 2
		if room < 1 {
			return nil
		}
		indicator := nal[0]&0xe0 | 28
		data := nal[1:]
		for off := 0; off < len(data); off += room {
			n := min(room, len(data)-off)
			hdr := typ
			if off == 0 {
				hdr |= 0x80
			}
			if off+n == len(data) {
				hdr |= 0x40
			}
			p := append([]byte{indicator, hdr}, data[off:off+n]...)
			out = append(out, p)
		}
	}
	flush()
	return out
}

// H264Depacketizer reassembles RFC 6184 payloads into Annex B NAL units.
type H264Depacketizer struct {
	fu []byte
}

var annexB = []byte{0, 0, 0, 1}

// maxH264NAL bounds an FU-A reassembly (#366): far above any real NAL
// unit, small enough that a sender which never sets the end bit cannot
// grow the buffer without limit.
const maxH264NAL = 8 << 20

// Depacketize returns Annex B data for the payload (nil while an FU-A is
// incomplete). An FU-A unit that grows past 8 MiB is dropped with
// ErrBadPayload; a STAP-A or single NAL unit drops an unfinished one.
func (d *H264Depacketizer) Depacketize(p []byte) ([]byte, error) {
	if len(p) < 1 {
		return nil, ErrBadPayload
	}
	switch typ := p[0] & 0x1f; {
	case typ >= 1 && typ <= 23:
		d.fu = nil
		return append(append([]byte(nil), annexB...), p...), nil
	case typ == 24: // STAP-A
		d.fu = nil // RFC 6184 5.8: fragments are not interleaved, so the unit was cut
		var out []byte
		for q := p[1:]; len(q) > 0; {
			if len(q) < 2 {
				return nil, ErrBadPayload
			}
			n := int(binary.BigEndian.Uint16(q))
			q = q[2:]
			if n == 0 || n > len(q) {
				return nil, ErrBadPayload
			}
			out = append(out, annexB...)
			out = append(out, q[:n]...)
			q = q[n:]
		}
		return out, nil
	case typ == 28: // FU-A
		if len(p) < 2 {
			return nil, ErrBadPayload
		}
		start, end := p[1]&0x80 != 0, p[1]&0x40 != 0
		if start {
			d.fu = append(append([]byte(nil), annexB...), p[0]&0xe0|p[1]&0x1f)
		} else if d.fu == nil {
			return nil, nil // missed the start: drop
		}
		if len(d.fu)+len(p)-2 > maxH264NAL {
			d.fu = nil
			return nil, ErrBadPayload
		}
		d.fu = append(d.fu, p[2:]...)
		if end {
			out := d.fu
			d.fu = nil
			return out, nil
		}
		return nil, nil
	}
	return nil, ErrBadPayload
}

// IsPartitionHead reports whether p starts a NAL unit.
func (d *H264Depacketizer) IsPartitionHead(p []byte) bool {
	if len(p) < 2 {
		return false
	}
	if p[0]&0x1f == 28 {
		return p[1]&0x80 != 0
	}
	return true
}

// IsPartitionTail is the marker bit (end of access unit).
func (d *H264Depacketizer) IsPartitionTail(marker bool, _ []byte) bool { return marker }

// Packetizer turns frames into RTP packets with consecutive sequence
// numbers and a running timestamp.
type Packetizer struct {
	MTU         int
	PayloadType uint8
	SSRC        uint32
	Payloader   Payloader
	ClockRate   uint32
	// Sequence and Timestamp are the values of the next packet; they
	// start random.
	Sequence  uint16
	Timestamp uint32
	// Extensions are added to every packet (for example audio level or
	// a mid). Packetizers do not modify them, but every packet from one
	// Packetize call shares this slice; Clone a packet before changing its
	// extensions.
	Extensions []Extension
}

// NewPacketizer returns a packetizer whose packets fit mtu bytes: the
// payload size limit is mtu minus the 12-byte header and the size of the
// header extensions in Extensions, if any. Sequence and Timestamp start at
// random values.
func NewPacketizer(mtu int, pt uint8, ssrc uint32, p Payloader, clockRate uint32) *Packetizer {
	var b [6]byte
	rand.Read(b[:])
	return &Packetizer{
		MTU: mtu, PayloadType: pt, SSRC: ssrc, Payloader: p, ClockRate: clockRate,
		Sequence: binary.BigEndian.Uint16(b[:]), Timestamp: binary.BigEndian.Uint32(b[2:]),
	}
}

// Packetize packetizes one frame lasting samples clock ticks and advances
// the timestamp. The last packet of the frame carries the marker bit.
func (z *Packetizer) Packetize(frame []byte, samples uint32) []*Packet {
	hdr := (&Header{Extensions: z.Extensions}).MarshalSize()
	payloads := z.Payloader.Payload(z.MTU-hdr, frame)
	pkts := make([]*Packet, len(payloads))
	for i, pl := range payloads {
		pkts[i] = &Packet{
			Header: Header{
				Marker:         i == len(payloads)-1,
				PayloadType:    z.PayloadType,
				SequenceNumber: z.Sequence,
				Timestamp:      z.Timestamp,
				SSRC:           z.SSRC,
				Extensions:     z.Extensions,
			},
			Payload: pl,
		}
		z.Sequence++
	}
	z.Timestamp += samples
	return pkts
}

// RTX helpers (RFC 4588): a retransmission carries the original sequence
// number (OSN) in the first two payload bytes, on its own SSRC and payload
// type.

// RTXEncode builds the retransmission of p for the RTX stream.
func RTXEncode(p *Packet, rtxSSRC uint32, rtxPT uint8, rtxSeq uint16) *Packet {
	r := *p
	r.SSRC = rtxSSRC
	r.PayloadType = rtxPT
	r.SequenceNumber = rtxSeq
	r.Padding, r.PaddingSize = false, 0
	r.Payload = binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(p.Payload)), p.SequenceNumber)
	r.Payload = append(r.Payload, p.Payload...)
	return &r
}

// RTXDecode restores the original packet from a retransmission, given the
// original stream's SSRC and payload type.
func RTXDecode(r *Packet, ssrc uint32, pt uint8) (*Packet, error) {
	if len(r.Payload) < 2 {
		return nil, ErrBadPayload
	}
	p := *r
	p.SSRC = ssrc
	p.PayloadType = pt
	p.SequenceNumber = binary.BigEndian.Uint16(r.Payload)
	p.Payload = r.Payload[2:]
	return &p, nil
}
