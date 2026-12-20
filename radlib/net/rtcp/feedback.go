package rtcp

import (
	"sort"
	"sync"
	"time"
)

// ReceiverStats tracks one received RTP stream and produces the reception
// report block for it (RFC 3550 appendix A.3 and A.8). It is safe for
// concurrent use.
type ReceiverStats struct {
	mu        sync.Mutex
	ssrc      uint32
	clockRate float64

	started    bool
	baseSeq    uint32
	maxSeq     uint16
	cycles     uint32
	received   uint32
	expPrior   uint32
	recvPrior  uint32
	jitter     float64
	lastTrans  float64
	haveTrans  bool
	lastSR     uint32
	lastSRTime time.Time
}

// NewReceiverStats returns statistics for the stream ssrc with the given
// RTP clock rate.
func NewReceiverStats(ssrc uint32, clockRate uint32) *ReceiverStats {
	return &ReceiverStats{ssrc: ssrc, clockRate: float64(clockRate)}
}

// Received records a packet.
func (s *ReceiverStats) Received(seq uint16, rtpTime uint32, arrival time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.started = true
		s.baseSeq = uint32(seq)
		s.maxSeq = seq
	} else if d := uint16(seq - s.maxSeq); d < 0x8000 {
		if seq < s.maxSeq {
			s.cycles += 1 << 16
		}
		s.maxSeq = seq
	}
	s.received++
	// Interarrival jitter in RTP units.
	arr := float64(arrival.UnixNano()) / 1e9 * s.clockRate
	transit := arr - float64(rtpTime)
	if s.haveTrans {
		d := transit - s.lastTrans
		if d < 0 {
			d = -d
		}
		s.jitter += (d - s.jitter) / 16
	}
	s.lastTrans, s.haveTrans = transit, true
}

// SenderReport records an SR from the stream's sender, so that the next
// report carries LSR and DLSR for round-trip time measurement.
func (s *ReceiverStats) SenderReport(sr *SenderReport, arrival time.Time) {
	s.mu.Lock()
	s.lastSR = uint32(sr.NTPTime >> 16)
	s.lastSRTime = arrival
	s.mu.Unlock()
}

// Report returns the reception report block as of now and starts a new
// reporting interval. ok is false before any packet arrived.
func (s *ReceiverStats) Report(now time.Time) (r ReceptionReport, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return r, false
	}
	ext := s.cycles + uint32(s.maxSeq)
	expected := ext - s.baseSeq + 1
	lost := int64(expected) - int64(s.received)
	expInt := expected - s.expPrior
	recvInt := s.received - s.recvPrior
	s.expPrior, s.recvPrior = expected, s.received
	var frac uint8
	if lostInt := int64(expInt) - int64(recvInt); expInt > 0 && lostInt > 0 {
		frac = uint8(lostInt << 8 / int64(expInt))
	}
	r = ReceptionReport{SSRC: s.ssrc, FractionLost: frac, TotalLost: int32(max(min(lost, 0x7fffff), -0x800000)),
		LastSequence: ext, Jitter: uint32(s.jitter), LastSenderReport: s.lastSR}
	if s.lastSR != 0 {
		r.Delay = uint32(now.Sub(s.lastSRTime).Seconds() * 65536)
	}
	return r, true
}

// NACKGenerator finds missing packets in a received stream and decides
// which to request again (RFC 4585 generic NACK). Each missing packet is
// requested up to MaxRetries times, no more often than every RetryInterval.
// A zero or negative field means its default. A jump of more than 1000
// sequence numbers ahead of the newest packet is taken as a stream restart:
// the missing list is cleared instead of requesting the gap. It is safe for
// concurrent use; the zero value is ready to use.
type NACKGenerator struct {
	// MaxRetries per packet (default 10).
	MaxRetries int
	// RetryInterval between requests for the same packet (default 100 ms,
	// set it near the round-trip time).
	RetryInterval time.Duration
	// MaxAge gives up on packets this far behind the newest (default 1000
	// sequence numbers).
	MaxAge int

	mu      sync.Mutex
	started bool
	newest  uint16
	missing map[uint16]*nackState
}

type nackState struct {
	tries int
	last  time.Time
}

// Received records a packet, noting any gap before it.
func (g *NACKGenerator) Received(seq uint16) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.missing == nil {
		g.missing = map[uint16]*nackState{}
	}
	if !g.started {
		g.started, g.newest = true, seq
		return
	}
	d := int(int16(seq - g.newest))
	switch {
	case d > 0:
		if d > 1000 {
			// A jump this large is a restart, not loss.
			clear(g.missing)
		} else {
			for s := g.newest + 1; s != seq; s++ {
				g.missing[s] = &nackState{}
			}
		}
		g.newest = seq
	default:
		delete(g.missing, seq) // a retransmission or reordered packet
	}
}

// Missing returns the sequence numbers to request now, oldest first. It
// counts each returned number as one request and drops packets that are
// older than MaxAge or have used up MaxRetries.
func (g *NACKGenerator) Missing(now time.Time) []uint16 {
	g.mu.Lock()
	defer g.mu.Unlock()
	maxRetries, interval, maxAge := g.MaxRetries, g.RetryInterval, g.MaxAge
	if maxRetries <= 0 {
		maxRetries = 10
	}
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	if maxAge <= 0 {
		maxAge = 1000
	}
	var out []uint16
	for s, st := range g.missing {
		if int(int16(g.newest-s)) > maxAge || st.tries >= maxRetries {
			delete(g.missing, s)
			continue
		}
		if now.Sub(st.last) >= interval {
			st.tries++
			st.last = now
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return int16(out[i]-g.newest) < int16(out[j]-g.newest) })
	return out
}

// RetransmitBuffer keeps recently sent packets so that NACKed ones can be
// sent again. Packets are stored by sequence number in a ring, so a newer
// packet whose number maps to the same slot replaces an older one. It is
// safe for concurrent use.
type RetransmitBuffer struct {
	mu   sync.Mutex
	pkts [][]byte
	seqs []uint16
	ok   []bool
}

// NewRetransmitBuffer keeps the last size packets (rounded up to a power
// of two; 512 is typical for video).
func NewRetransmitBuffer(size int) *RetransmitBuffer {
	n := 1
	for n < size {
		n <<= 1
	}
	return &RetransmitBuffer{pkts: make([][]byte, n), seqs: make([]uint16, n), ok: make([]bool, n)}
}

// Add stores a copy of an outgoing RTP packet.
func (b *RetransmitBuffer) Add(seq uint16, pkt []byte) {
	b.mu.Lock()
	i := int(seq) & (len(b.pkts) - 1)
	b.pkts[i] = append(b.pkts[i][:0], pkt...)
	b.seqs[i] = seq
	b.ok[i] = true
	b.mu.Unlock()
}

// Get returns a copy of the stored packet with sequence number seq.
func (b *RetransmitBuffer) Get(seq uint16) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := int(seq) & (len(b.pkts) - 1)
	if !b.ok[i] || b.seqs[i] != seq {
		return nil, false
	}
	return append([]byte(nil), b.pkts[i]...), true
}

// TWCCRecorder collects arrival times of transport-wide sequence numbers
// (the transport-cc RTP header extension) and builds feedback packets,
// which should be sent about every 100 ms.
type TWCCRecorder struct {
	mu       sync.Mutex
	sender   uint32
	media    uint32
	arrivals map[int64]time.Time
	unwrap   seqUnwrap
	next     int64 // first sequence not yet reported
	started  bool
	fbCount  uint8
}

type seqUnwrap struct {
	last    int64
	started bool
}

func (u *seqUnwrap) unwrap(s uint16) int64 {
	if !u.started {
		u.started, u.last = true, int64(s)
		return u.last
	}
	u.last += int64(int16(s - uint16(u.last)))
	return u.last
}

// NewTWCCRecorder returns a recorder that signs feedback with senderSSRC
// and addresses it to mediaSSRC.
func NewTWCCRecorder(senderSSRC, mediaSSRC uint32) *TWCCRecorder {
	return &TWCCRecorder{sender: senderSSRC, media: mediaSSRC, arrivals: map[int64]time.Time{}}
}

// Record notes the arrival of transport-wide sequence number seq.
func (r *TWCCRecorder) Record(seq uint16, arrival time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.unwrap.unwrap(seq)
	if !r.started {
		r.started, r.next = true, e
	}
	if e < r.next || len(r.arrivals) > 1<<14 {
		return
	}
	r.arrivals[e] = arrival
}

// maxTWCCGap is the longest run of missing sequence numbers Feedback
// reports; a longer run is skipped and the next packet starts at the next
// arrival.
const maxTWCCGap = 256

// Feedback returns feedback packets covering everything recorded since the
// last call, or nil when there is nothing new. A run of more than 256
// missing sequence numbers is not reported.
func (r *TWCCRecorder) Feedback() []*TransportCC {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.arrivals) == 0 {
		return nil
	}
	keys := make([]int64, 0, len(r.arrivals))
	for k := range r.arrivals {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	var out []*TransportCC
	start := r.next
	last := keys[len(keys)-1]
	ki := 0 // keys[ki] is the first recorded number not below start (or end)
	for start <= last {
		for keys[ki] < start {
			ki++
		}
		// The sender picks the sequence numbers: a long run of missing
		// ones is skipped rather than reported entry by entry, so feedback
		// stays proportional to what was received (#362).
		if keys[ki]-start > maxTWCCGap {
			start = keys[ki]
		}
		// One packet covers at most a few hundred sequence numbers and a
		// delta range that fits int16 * 250 µs.
		first := r.arrivals[keys[ki]]
		ref := first.UnixNano() / int64(refUnit)
		refTime := time.Unix(0, ref*int64(refUnit))
		fb := &TransportCC{SenderSSRC: r.sender, MediaSSRC: r.media, ReferenceTime: int32(ref & 0xffffff), FeedbackCount: r.fbCount}
		r.fbCount++
		end := start
		for ; end <= last && end-start < 512; end++ {
			for keys[ki] < end {
				ki++
			}
			t, ok := r.arrivals[end]
			if ok {
				d := t.Sub(refTime)
				if d < -8*time.Second || d > 8*time.Second {
					break
				}
				fb.Packets = append(fb.Packets, TWCCPacket{Sequence: uint16(end), Received: true, Arrival: d})
			} else {
				if keys[ki]-end > maxTWCCGap {
					break
				}
				fb.Packets = append(fb.Packets, TWCCPacket{Sequence: uint16(end)})
			}
			delete(r.arrivals, end)
		}
		out = append(out, fb)
		start = end
	}
	r.next = last + 1
	return out
}
