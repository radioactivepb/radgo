// Package rtcp implements the RTP Control Protocol (RFC 3550) and the
// feedback messages real-time media uses: sender and receiver reports,
// SDES, BYE, generic NACK (RFC 4585), PLI and FIR (RFC 5104), REMB and
// transport-wide congestion control feedback
// (draft-holmer-rmcat-transport-wide-cc-extensions).
//
// It also has the machinery around those messages: ReceiverStats builds
// reception reports, NACKGenerator and RetransmitBuffer implement
// retransmission, TWCCRecorder produces transport-wide feedback and
// BandwidthEstimator turns that feedback into a target send bitrate.
//
// Parse a compound packet with Unmarshal and build one with Marshal:
//
//	pkts, err := rtcp.Unmarshal(b)
//	for _, p := range pkts {
//		switch p := p.(type) {
//		case *rtcp.PictureLossIndication: sendKeyFrame(p.MediaSSRC)
//		case *rtcp.TransportLayerNACK:    retransmit(p.Sequences())
//		}
//	}
//	b, err = rtcp.Marshal(&rtcp.ReceiverReport{SSRC: me, Reports: reports})
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against Pion RTCP.
package rtcp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Packet types.
const (
	TypeSR    = 200
	TypeRR    = 201
	TypeSDES  = 202
	TypeBYE   = 203
	TypeAPP   = 204
	TypeRTPFB = 205
	TypePSFB  = 206
)

// Feedback message types (FMT).
const (
	fmtNACK = 1
	fmtTCC  = 15
	fmtPLI  = 1
	fmtFIR  = 4
	fmtAFB  = 15
)

// Errors.
var (
	ErrShort     = errors.New("rtcp: packet too short")
	ErrVersion   = errors.New("rtcp: not version 2")
	ErrMalformed = errors.New("rtcp: malformed packet")
)

// Packet is one RTCP packet of a compound packet.
type Packet interface {
	// Marshal encodes the packet, padded to 32 bits.
	Marshal() ([]byte, error)
	// DestinationSSRC lists the media sources the packet is about.
	DestinationSSRC() []uint32
}

// header is the common 4-byte header.
type header struct {
	padding bool
	count   uint8 // reception report count, source count or FMT
	typ     uint8
	length  int // in bytes, header included
}

func parseHeader(b []byte) (header, error) {
	if len(b) < 4 {
		return header{}, ErrShort
	}
	if b[0]>>6 != 2 {
		return header{}, ErrVersion
	}
	h := header{
		padding: b[0]&0x20 != 0,
		count:   b[0] & 0x1f,
		typ:     b[1],
		length:  4 * (int(binary.BigEndian.Uint16(b[2:])) + 1),
	}
	if h.length > len(b) {
		return header{}, ErrShort
	}
	return h, nil
}

func appendHeader(b []byte, count, typ uint8, bodyLen int) []byte {
	return append(b, 2<<6|count&0x1f, typ, byte((bodyLen/4)>>8), byte(bodyLen/4))
}

// finish pads body to 32 bits and prefixes the header.
func finish(count, typ uint8, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	out := appendHeader(make([]byte, 0, 4+len(body)), count, typ, len(body))
	return append(out, body...)
}

// Unmarshal parses a compound RTCP packet. Unknown packet types are
// returned as *RawPacket. Reduced-size RTCP (RFC 5506), which need not
// start with a report, is accepted.
func Unmarshal(b []byte) ([]Packet, error) {
	var out []Packet
	for len(b) > 0 {
		h, err := parseHeader(b)
		if err != nil {
			return nil, err
		}
		raw := b[:h.length]
		b = b[h.length:]
		body := raw[4:]
		if h.padding {
			if len(body) == 0 || int(body[len(body)-1]) > len(body) || body[len(body)-1] == 0 {
				return nil, ErrMalformed
			}
			body = body[:len(body)-int(body[len(body)-1])]
		}
		p, err := parsePacket(h, body, raw)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, ErrShort
	}
	return out, nil
}

func parsePacket(h header, body, raw []byte) (Packet, error) {
	switch h.typ {
	case TypeSR:
		return parseSR(h, body)
	case TypeRR:
		return parseRR(h, body)
	case TypeSDES:
		return parseSDES(h, body)
	case TypeBYE:
		return parseBYE(h, body)
	case TypeRTPFB:
		switch h.count {
		case fmtNACK:
			return parseNACK(body)
		case fmtTCC:
			return parseTransportCC(body)
		}
	case TypePSFB:
		switch h.count {
		case fmtPLI:
			if len(body) < 8 {
				return nil, ErrShort
			}
			return &PictureLossIndication{SenderSSRC: be32(body), MediaSSRC: be32(body[4:])}, nil
		case fmtFIR:
			return parseFIR(body)
		case fmtAFB:
			if len(body) >= 12 && string(body[8:12]) == "REMB" {
				return parseREMB(body)
			}
		}
	}
	return &RawPacket{Data: append([]byte(nil), raw...)}, nil
}

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// Marshal encodes packets as one compound packet.
func Marshal(pkts ...Packet) ([]byte, error) {
	var out []byte
	for _, p := range pkts {
		b, err := p.Marshal()
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	return out, nil
}

// ReceptionReport is a report block of an SR or RR.
type ReceptionReport struct {
	SSRC uint32
	// FractionLost is the fraction of packets lost since the last report,
	// in units of 1/256.
	FractionLost uint8
	// TotalLost is the cumulative number of packets lost (24-bit signed;
	// duplicates can make it negative).
	TotalLost int32
	// LastSequence is the extended highest sequence number received.
	LastSequence uint32
	// Jitter is the interarrival jitter in RTP timestamp units.
	Jitter uint32
	// LastSenderReport is the middle 32 bits of the last SR's NTP time.
	LastSenderReport uint32
	// Delay is the delay since that SR, in 1/65536 seconds.
	Delay uint32
}

func (r *ReceptionReport) append(b []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, r.SSRC)
	lost := uint32(r.TotalLost) & 0xffffff
	if r.TotalLost > 0x7fffff {
		lost = 0x7fffff
	} else if r.TotalLost < -0x800000 {
		lost = 0x800000
	}
	b = binary.BigEndian.AppendUint32(b, uint32(r.FractionLost)<<24|lost)
	b = binary.BigEndian.AppendUint32(b, r.LastSequence)
	b = binary.BigEndian.AppendUint32(b, r.Jitter)
	b = binary.BigEndian.AppendUint32(b, r.LastSenderReport)
	return binary.BigEndian.AppendUint32(b, r.Delay)
}

func parseReports(b []byte, n int) ([]ReceptionReport, error) {
	if len(b) < 24*n {
		return nil, ErrShort
	}
	out := make([]ReceptionReport, n)
	for i := range out {
		r := b[24*i:]
		lost := int32(be32(r[4:])&0xffffff) << 8 >> 8
		out[i] = ReceptionReport{
			SSRC: be32(r), FractionLost: r[4], TotalLost: lost, LastSequence: be32(r[8:]),
			Jitter: be32(r[12:]), LastSenderReport: be32(r[16:]), Delay: be32(r[20:]),
		}
	}
	return out, nil
}

// RoundTripTime computes the RTT from a report block about our stream
// (RFC 3550 section 6.4.1), given the time the report arrived. It returns
// 0 when the block has no SR reference.
func (r *ReceptionReport) RoundTripTime(arrival time.Time) time.Duration {
	if r.LastSenderReport == 0 {
		return 0
	}
	now := uint32(NTPTime(arrival) >> 16)
	rtt := now - r.Delay - r.LastSenderReport
	if int32(rtt) < 0 {
		return 0
	}
	return time.Duration(float64(rtt) / 65536 * float64(time.Second))
}

// SenderReport is an SR packet.
type SenderReport struct {
	SSRC        uint32
	NTPTime     uint64
	RTPTime     uint32
	PacketCount uint32
	OctetCount  uint32
	Reports     []ReceptionReport
	// ProfileExtensions holds any bytes after the report blocks.
	ProfileExtensions []byte
}

// Marshal encodes the SR.
func (p *SenderReport) Marshal() ([]byte, error) {
	if len(p.Reports) > 31 {
		return nil, errors.New("rtcp: too many reception reports")
	}
	b := binary.BigEndian.AppendUint32(nil, p.SSRC)
	b = binary.BigEndian.AppendUint64(b, p.NTPTime)
	b = binary.BigEndian.AppendUint32(b, p.RTPTime)
	b = binary.BigEndian.AppendUint32(b, p.PacketCount)
	b = binary.BigEndian.AppendUint32(b, p.OctetCount)
	for i := range p.Reports {
		b = p.Reports[i].append(b)
	}
	b = append(b, p.ProfileExtensions...)
	return finish(uint8(len(p.Reports)), TypeSR, b), nil
}

// DestinationSSRC returns the reported sources.
func (p *SenderReport) DestinationSSRC() []uint32 {
	out := []uint32{p.SSRC}
	for _, r := range p.Reports {
		out = append(out, r.SSRC)
	}
	return out
}

func parseSR(h header, b []byte) (*SenderReport, error) {
	if len(b) < 24 {
		return nil, ErrShort
	}
	p := &SenderReport{SSRC: be32(b), NTPTime: binary.BigEndian.Uint64(b[4:]), RTPTime: be32(b[12:]),
		PacketCount: be32(b[16:]), OctetCount: be32(b[20:])}
	var err error
	if p.Reports, err = parseReports(b[24:], int(h.count)); err != nil {
		return nil, err
	}
	if rest := b[24+24*int(h.count):]; len(rest) > 0 {
		p.ProfileExtensions = append([]byte(nil), rest...)
	}
	return p, nil
}

// ReceiverReport is an RR packet.
type ReceiverReport struct {
	SSRC    uint32
	Reports []ReceptionReport
}

// Marshal encodes the RR.
func (p *ReceiverReport) Marshal() ([]byte, error) {
	if len(p.Reports) > 31 {
		return nil, errors.New("rtcp: too many reception reports")
	}
	b := binary.BigEndian.AppendUint32(nil, p.SSRC)
	for i := range p.Reports {
		b = p.Reports[i].append(b)
	}
	return finish(uint8(len(p.Reports)), TypeRR, b), nil
}

// DestinationSSRC returns the reported sources.
func (p *ReceiverReport) DestinationSSRC() []uint32 {
	var out []uint32
	for _, r := range p.Reports {
		out = append(out, r.SSRC)
	}
	return out
}

func parseRR(h header, b []byte) (*ReceiverReport, error) {
	if len(b) < 4 {
		return nil, ErrShort
	}
	p := &ReceiverReport{SSRC: be32(b)}
	var err error
	p.Reports, err = parseReports(b[4:], int(h.count))
	return p, err
}

// SDES item types.
const (
	SDESEnd   = 0
	SDESCNAME = 1
	SDESName  = 2
	SDESEmail = 3
	SDESTool  = 6
)

// SDESItem is one source description item.
type SDESItem struct {
	Type uint8
	Text string
}

// SDESChunk describes one source.
type SDESChunk struct {
	SSRC  uint32
	Items []SDESItem
}

// SourceDescription is an SDES packet.
type SourceDescription struct {
	Chunks []SDESChunk
}

// NewCNAME returns an SDES packet with one CNAME item.
func NewCNAME(ssrc uint32, cname string) *SourceDescription {
	return &SourceDescription{Chunks: []SDESChunk{{SSRC: ssrc, Items: []SDESItem{{SDESCNAME, cname}}}}}
}

// Marshal encodes the SDES packet.
func (p *SourceDescription) Marshal() ([]byte, error) {
	if len(p.Chunks) > 31 {
		return nil, errors.New("rtcp: too many SDES chunks")
	}
	var b []byte
	for _, c := range p.Chunks {
		b = binary.BigEndian.AppendUint32(b, c.SSRC)
		start := len(b)
		for _, it := range c.Items {
			if len(it.Text) > 255 || it.Type == SDESEnd {
				return nil, errors.New("rtcp: bad SDES item")
			}
			b = append(b, it.Type, byte(len(it.Text)))
			b = append(b, it.Text...)
		}
		b = append(b, 0)
		for (len(b)-start)%4 != 0 {
			b = append(b, 0)
		}
	}
	return finish(uint8(len(p.Chunks)), TypeSDES, b), nil
}

// DestinationSSRC returns the described sources.
func (p *SourceDescription) DestinationSSRC() []uint32 {
	var out []uint32
	for _, c := range p.Chunks {
		out = append(out, c.SSRC)
	}
	return out
}

// CNAME returns the CNAME of ssrc, if described.
func (p *SourceDescription) CNAME(ssrc uint32) (string, bool) {
	for _, c := range p.Chunks {
		if c.SSRC == ssrc {
			for _, it := range c.Items {
				if it.Type == SDESCNAME {
					return it.Text, true
				}
			}
		}
	}
	return "", false
}

func parseSDES(h header, b []byte) (*SourceDescription, error) {
	p := &SourceDescription{}
	for i := 0; i < int(h.count); i++ {
		if len(b) < 4 {
			return nil, ErrShort
		}
		c := SDESChunk{SSRC: be32(b)}
		q := b[4:]
		used := 4
		for {
			if len(q) < 1 {
				return nil, ErrShort
			}
			if q[0] == SDESEnd {
				used++
				break
			}
			if len(q) < 2 || len(q) < 2+int(q[1]) {
				return nil, ErrShort
			}
			c.Items = append(c.Items, SDESItem{q[0], string(q[2 : 2+int(q[1])])})
			used += 2 + int(q[1])
			q = q[2+int(q[1]):]
		}
		used = (used + 3) &^ 3
		if used > len(b) {
			return nil, ErrShort
		}
		b = b[used:]
		p.Chunks = append(p.Chunks, c)
	}
	return p, nil
}

// Goodbye is a BYE packet.
type Goodbye struct {
	Sources []uint32
	Reason  string
}

// Marshal encodes the BYE.
func (p *Goodbye) Marshal() ([]byte, error) {
	if len(p.Sources) > 31 || len(p.Reason) > 255 {
		return nil, errors.New("rtcp: BYE too large")
	}
	var b []byte
	for _, s := range p.Sources {
		b = binary.BigEndian.AppendUint32(b, s)
	}
	if p.Reason != "" {
		b = append(b, byte(len(p.Reason)))
		b = append(b, p.Reason...)
	}
	return finish(uint8(len(p.Sources)), TypeBYE, b), nil
}

// DestinationSSRC returns the departing sources.
func (p *Goodbye) DestinationSSRC() []uint32 { return p.Sources }

func parseBYE(h header, b []byte) (*Goodbye, error) {
	n := int(h.count)
	if len(b) < 4*n {
		return nil, ErrShort
	}
	p := &Goodbye{}
	for i := 0; i < n; i++ {
		p.Sources = append(p.Sources, be32(b[4*i:]))
	}
	if r := b[4*n:]; len(r) > 0 {
		if len(r) < 1+int(r[0]) {
			return nil, ErrShort
		}
		p.Reason = string(r[1 : 1+int(r[0])])
	}
	return p, nil
}

// NACKPair is a packet ID and a bitmask of the 16 following lost packets.
type NACKPair struct {
	PacketID    uint16
	LostPackets uint16
}

// TransportLayerNACK is a generic NACK (RFC 4585 section 6.2.1).
type TransportLayerNACK struct {
	SenderSSRC uint32
	MediaSSRC  uint32
	Nacks      []NACKPair
}

// NewNACK builds a NACK for the given lost sequence numbers.
func NewNACK(sender, media uint32, lost []uint16) *TransportLayerNACK {
	p := &TransportLayerNACK{SenderSSRC: sender, MediaSSRC: media}
	for _, s := range lost {
		if n := len(p.Nacks); n > 0 {
			d := s - p.Nacks[n-1].PacketID
			if d >= 1 && d <= 16 {
				p.Nacks[n-1].LostPackets |= 1 << (d - 1)
				continue
			}
		}
		p.Nacks = append(p.Nacks, NACKPair{PacketID: s})
	}
	return p
}

// Sequences returns every sequence number the NACK reports lost.
func (p *TransportLayerNACK) Sequences() []uint16 {
	var out []uint16
	for _, n := range p.Nacks {
		out = append(out, n.PacketID)
		for i := uint16(0); i < 16; i++ {
			if n.LostPackets&(1<<i) != 0 {
				out = append(out, n.PacketID+i+1)
			}
		}
	}
	return out
}

// Marshal encodes the NACK.
func (p *TransportLayerNACK) Marshal() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, p.SenderSSRC)
	b = binary.BigEndian.AppendUint32(b, p.MediaSSRC)
	for _, n := range p.Nacks {
		b = binary.BigEndian.AppendUint16(b, n.PacketID)
		b = binary.BigEndian.AppendUint16(b, n.LostPackets)
	}
	return finish(fmtNACK, TypeRTPFB, b), nil
}

// DestinationSSRC returns the media source.
func (p *TransportLayerNACK) DestinationSSRC() []uint32 { return []uint32{p.MediaSSRC} }

func parseNACK(b []byte) (*TransportLayerNACK, error) {
	if len(b) < 8 || (len(b)-8)%4 != 0 {
		return nil, ErrMalformed
	}
	p := &TransportLayerNACK{SenderSSRC: be32(b), MediaSSRC: be32(b[4:])}
	for q := b[8:]; len(q) >= 4; q = q[4:] {
		p.Nacks = append(p.Nacks, NACKPair{binary.BigEndian.Uint16(q), binary.BigEndian.Uint16(q[2:])})
	}
	return p, nil
}

// PictureLossIndication asks the sender for a key frame (RFC 4585 6.3.1).
type PictureLossIndication struct {
	SenderSSRC uint32
	MediaSSRC  uint32
}

// Marshal encodes the PLI.
func (p *PictureLossIndication) Marshal() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, p.SenderSSRC)
	b = binary.BigEndian.AppendUint32(b, p.MediaSSRC)
	return finish(fmtPLI, TypePSFB, b), nil
}

// DestinationSSRC returns the media source.
func (p *PictureLossIndication) DestinationSSRC() []uint32 { return []uint32{p.MediaSSRC} }

// FIREntry is one Full Intra Request entry.
type FIREntry struct {
	SSRC           uint32
	SequenceNumber uint8
}

// FullIntraRequest asks for a decoder refresh point (RFC 5104 4.3.1).
type FullIntraRequest struct {
	SenderSSRC uint32
	MediaSSRC  uint32
	FIR        []FIREntry
}

// Marshal encodes the FIR.
func (p *FullIntraRequest) Marshal() ([]byte, error) {
	b := binary.BigEndian.AppendUint32(nil, p.SenderSSRC)
	b = binary.BigEndian.AppendUint32(b, p.MediaSSRC)
	for _, e := range p.FIR {
		b = binary.BigEndian.AppendUint32(b, e.SSRC)
		b = append(b, e.SequenceNumber, 0, 0, 0)
	}
	return finish(fmtFIR, TypePSFB, b), nil
}

// DestinationSSRC returns the sources asked to refresh.
func (p *FullIntraRequest) DestinationSSRC() []uint32 {
	var out []uint32
	for _, e := range p.FIR {
		out = append(out, e.SSRC)
	}
	return out
}

func parseFIR(b []byte) (*FullIntraRequest, error) {
	if len(b) < 8 || (len(b)-8)%8 != 0 {
		return nil, ErrMalformed
	}
	p := &FullIntraRequest{SenderSSRC: be32(b), MediaSSRC: be32(b[4:])}
	for q := b[8:]; len(q) >= 8; q = q[8:] {
		p.FIR = append(p.FIR, FIREntry{be32(q), q[4]})
	}
	return p, nil
}

// REMB is the receiver estimated maximum bitrate message
// (draft-alvestrand-rmcat-remb).
type REMB struct {
	SenderSSRC uint32
	// Bitrate in bits per second.
	Bitrate uint64
	SSRCs   []uint32
}

// Marshal encodes the REMB.
func (p *REMB) Marshal() ([]byte, error) {
	if len(p.SSRCs) > 255 {
		return nil, errors.New("rtcp: too many REMB SSRCs")
	}
	exp, mant := 0, p.Bitrate
	for mant >= 1<<18 {
		mant >>= 1
		exp++
	}
	b := binary.BigEndian.AppendUint32(nil, p.SenderSSRC)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, "REMB"...)
	b = append(b, byte(len(p.SSRCs)), byte(exp<<2)|byte(mant>>16), byte(mant>>8), byte(mant))
	for _, s := range p.SSRCs {
		b = binary.BigEndian.AppendUint32(b, s)
	}
	return finish(fmtAFB, TypePSFB, b), nil
}

// DestinationSSRC returns the SSRCs the estimate applies to.
func (p *REMB) DestinationSSRC() []uint32 { return p.SSRCs }

func parseREMB(b []byte) (*REMB, error) {
	if len(b) < 16 {
		return nil, ErrShort
	}
	n := int(b[12])
	if len(b) < 16+4*n {
		return nil, ErrShort
	}
	exp := uint(b[13] >> 2)
	mant := uint64(b[13]&3)<<16 | uint64(b[14])<<8 | uint64(b[15])
	if exp > 46 {
		return nil, ErrMalformed
	}
	p := &REMB{SenderSSRC: be32(b), Bitrate: mant << exp}
	for i := 0; i < n; i++ {
		p.SSRCs = append(p.SSRCs, be32(b[16+4*i:]))
	}
	return p, nil
}

// RawPacket is an RTCP packet of a type this package does not decode.
type RawPacket struct {
	Data []byte
}

// Marshal returns the raw bytes.
func (p *RawPacket) Marshal() ([]byte, error) { return p.Data, nil }

// DestinationSSRC returns nil.
func (p *RawPacket) DestinationSSRC() []uint32 { return nil }

// Type returns the packet type byte.
func (p *RawPacket) Type() uint8 {
	if len(p.Data) < 2 {
		return 0
	}
	return p.Data[1]
}

// String returns the RawPacket as readable text.
func (p *RawPacket) String() string {
	return fmt.Sprintf("RTCP raw type %d (%d bytes)", p.Type(), len(p.Data))
}

// NTPTime converts t to the 64-bit NTP format used in sender reports.
func NTPTime(t time.Time) uint64 {
	const ntpEpochOffset = 2208988800
	s := uint64(t.Unix() + ntpEpochOffset)
	f := uint64(t.Nanosecond()) << 32 / 1e9
	return s<<32 | f
}

// TimeFromNTP converts a 64-bit NTP timestamp to a time.Time.
func TimeFromNTP(ntp uint64) time.Time {
	const ntpEpochOffset = 2208988800
	sec := int64(ntp>>32) - ntpEpochOffset
	nsec := int64((ntp & 0xffffffff) * 1e9 >> 32)
	return time.Unix(sec, nsec)
}
