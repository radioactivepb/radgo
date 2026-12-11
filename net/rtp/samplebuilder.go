package rtp

import (
	"time"
)

// Sample is one reassembled media frame.
type Sample struct {
	// Data is the frame, as produced by the Depacketizer.
	Data []byte
	// Timestamp is the RTP timestamp of the frame.
	Timestamp uint32
	// Duration is the time since the previous sample's timestamp (zero for
	// the first sample).
	Duration time.Duration
	// Dropped counts packets skipped (lost or unusable) since the
	// previous sample. Video decoders should ask for a key frame when it
	// is not zero.
	Dropped int
	// Packets are the packets the sample was built from.
	Packets []*Packet
}

// SampleBuilder reorders RTP packets of one stream and assembles them into
// frames. Packets are held until a frame is complete; a gap that persists
// for longer than maxDelay (measured in RTP time against the newest
// packet) is given up on, and the incomplete frame is dropped.
//
// Push takes ownership of the packet: do not reuse its buffers.
type SampleBuilder struct {
	depack    Depacketizer
	clockRate uint32
	maxDelay  uint32 // in RTP ticks

	buf      [1 << 10]*Packet
	head     uint16 // next sequence number to emit
	newest   uint16
	started  bool
	emitted  bool
	dropped  int
	prevTS   uint32
	havePrev bool
}

// NewSampleBuilder returns a builder for a stream with the given clock
// rate (for example 90000 for video, 48000 for Opus). A zero or negative
// maxDelay means 200 ms.
func NewSampleBuilder(d Depacketizer, clockRate uint32, maxDelay time.Duration) *SampleBuilder {
	if maxDelay <= 0 {
		maxDelay = 200 * time.Millisecond
	}
	return &SampleBuilder{depack: d, clockRate: clockRate, maxDelay: uint32(maxDelay.Seconds() * float64(clockRate))}
}

func (s *SampleBuilder) at(seq uint16) *Packet { return s.buf[seq%uint16(len(s.buf))] }

func (s *SampleBuilder) set(seq uint16, p *Packet) { s.buf[seq%uint16(len(s.buf))] = p }

// Push adds a packet.
func (s *SampleBuilder) Push(p *Packet) {
	seq := p.SequenceNumber
	if !s.started {
		s.started = true
		s.head, s.newest = seq, seq
	}
	if SeqLess(seq, s.head) {
		// Before anything is emitted, a reordered early packet moves the
		// start back; afterwards it is too late.
		if s.emitted || SeqDiff(seq, s.newest) >= len(s.buf)-16 {
			return
		}
		s.head = seq
	}
	if d := SeqDiff(s.head, seq); d >= len(s.buf) {
		// Far ahead: everything before it is lost.
		for s.head != seq-uint16(len(s.buf)-1) {
			if s.at(s.head) != nil {
				s.set(s.head, nil)
			}
			s.dropped++
			s.head++
		}
	}
	s.set(seq, p)
	if SeqLess(s.newest, seq) {
		s.newest = seq
	}
}

// Pop returns the next complete sample, or nil if none is ready.
func (s *SampleBuilder) Pop() *Sample {
	for s.started {
		first := s.at(s.head)
		if first == nil || first.SequenceNumber != s.head {
			if !s.tooOld(s.head) {
				return nil
			}
			s.skip()
			continue
		}
		if !s.depack.IsPartitionHead(first.Payload) {
			// Not the start of a frame: the head of this frame was lost.
			s.skip()
			continue
		}
		// Scan for the tail of the frame.
		seq := s.head
		complete := false
		for i := 0; i < len(s.buf); i++ {
			p := s.at(seq)
			if p == nil || p.SequenceNumber != seq {
				break
			}
			if p.Timestamp != first.Timestamp {
				// A new frame began without a tail: treat the previous
				// packet as the end (marker lost).
				complete = true
				seq--
				break
			}
			if s.depack.IsPartitionTail(p.Marker, p.Payload) {
				complete = true
				break
			}
			seq++
		}
		if !complete {
			if !s.tooOld(seq) {
				return nil
			}
			// Give up on this frame, and on any packets of it that are
			// still to come: skip to the next frame's first held packet.
			ts := first.Timestamp
			for s.head != s.newest+1 {
				p := s.at(s.head)
				if p != nil && p.SequenceNumber == s.head && p.Timestamp != ts {
					break
				}
				s.skip()
			}
			continue
		}
		smp := &Sample{Timestamp: first.Timestamp, Dropped: s.dropped}
		for q := s.head; ; q++ {
			p := s.at(q)
			smp.Packets = append(smp.Packets, p)
			if d, err := s.depack.Depacketize(p.Payload); err == nil {
				smp.Data = append(smp.Data, d...)
			}
			s.set(q, nil)
			if q == seq {
				break
			}
		}
		s.head = seq + 1
		s.emitted = true
		s.dropped = 0
		if s.havePrev {
			smp.Duration = time.Duration(float64(first.Timestamp-s.prevTS) / float64(s.clockRate) * float64(time.Second))
		}
		s.prevTS, s.havePrev = first.Timestamp, true
		if len(smp.Data) == 0 {
			s.dropped += len(smp.Packets)
			continue
		}
		return smp
	}
	return nil
}

func (s *SampleBuilder) skip() {
	if s.at(s.head) != nil {
		s.set(s.head, nil)
	}
	s.dropped++
	s.head++
}

// tooOld reports whether waiting longer for packets at or after seq is
// pointless: the newest packet is more than maxDelay ahead in RTP time of
// the oldest held packet, or the buffer is nearly full.
func (s *SampleBuilder) tooOld(seq uint16) bool {
	if SeqDiff(s.head, s.newest) >= len(s.buf)-16 {
		return true
	}
	newest := s.at(s.newest)
	if newest == nil {
		return false
	}
	// Oldest held packet from head onwards.
	for q := s.head; q != s.newest+1; q++ {
		if p := s.at(q); p != nil && p.SequenceNumber == q {
			return newest.Timestamp-p.Timestamp > s.maxDelay
		}
	}
	return false
}

// JitterBuffer smooths network jitter for real-time playout. Packets are
// released in order once they have waited the target delay, which adapts
// to the measured interarrival jitter (RFC 3550 section A.8) between
// MinDelay and MaxDelay. Missing packets are skipped when their playout
// time passes. A zero or negative MinDelay or MaxDelay means the default
// (DefaultJitterMinDelay, DefaultJitterMaxDelay); if MinDelay is above
// MaxDelay, MaxDelay wins.
//
// It suits audio, where a late frame is better skipped than waited for;
// use SampleBuilder for video.
type JitterBuffer struct {
	clockRate float64
	// MinDelay is the lowest target delay. Zero or negative means
	// DefaultJitterMinDelay.
	MinDelay time.Duration
	// MaxDelay is the highest target delay. Zero or negative means
	// DefaultJitterMaxDelay.
	MaxDelay time.Duration

	pkts      map[uint16]*jbEntry
	unwrap    Unwrapper
	next      int64 // next extended seq to release
	started   bool
	jitter    float64 // in seconds
	lastTrans float64
	haveTrans bool
	base      time.Time // arrival time mapping: base + ts/clock
	baseTS    int64
	tsUnwrap  tsUnwrapper
	Lost      int
}

type jbEntry struct {
	p   *Packet
	ext int64
}

type tsUnwrapper struct {
	last    int64
	started bool
}

func (u *tsUnwrapper) unwrap(ts uint32) int64 {
	if !u.started {
		u.started = true
		u.last = int64(ts)
		return u.last
	}
	u.last += int64(int32(ts - uint32(u.last)))
	return u.last
}

// Defaults for JitterBuffer.MinDelay and MaxDelay, used when the field is
// zero or negative.
const (
	DefaultJitterMinDelay = 20 * time.Millisecond
	DefaultJitterMaxDelay = 400 * time.Millisecond
)

// NewJitterBuffer returns a jitter buffer for a stream with the given RTP
// clock rate.
func NewJitterBuffer(clockRate uint32) *JitterBuffer {
	return &JitterBuffer{clockRate: float64(clockRate), MinDelay: DefaultJitterMinDelay,
		MaxDelay: DefaultJitterMaxDelay, pkts: map[uint16]*jbEntry{}}
}

// Delay returns the current target delay.
func (j *JitterBuffer) Delay() time.Duration {
	lo, hi := j.MinDelay, j.MaxDelay
	if lo <= 0 {
		lo = DefaultJitterMinDelay
	}
	if hi <= 0 {
		hi = DefaultJitterMaxDelay
	}
	d := time.Duration((0.01 + 3*j.jitter) * float64(time.Second))
	return min(max(d, lo), hi)
}

// Jitter returns the interarrival jitter estimate.
func (j *JitterBuffer) Jitter() time.Duration { return time.Duration(j.jitter * float64(time.Second)) }

// Push adds a packet that arrived at the given time.
func (j *JitterBuffer) Push(p *Packet, arrival time.Time) {
	ext := j.unwrap.Unwrap(p.SequenceNumber)
	ts := j.tsUnwrap.unwrap(p.Timestamp)
	if !j.started {
		j.started = true
		j.next = ext
		j.base = arrival
		j.baseTS = ts
	}
	if ext < j.next {
		return
	}
	// Interarrival jitter (RFC 3550 A.8), in seconds.
	transit := arrival.Sub(j.base).Seconds() - float64(ts-j.baseTS)/j.clockRate
	if j.haveTrans {
		d := transit - j.lastTrans
		if d < 0 {
			d = -d
		}
		j.jitter += (d - j.jitter) / 16
	}
	j.lastTrans, j.haveTrans = transit, true
	// Keep the mapping at the earliest (least delayed) arrival.
	if transit < 0 {
		j.base = j.base.Add(time.Duration(transit * float64(time.Second)))
		j.lastTrans = 0
	}
	if len(j.pkts) < 4096 {
		j.pkts[p.SequenceNumber] = &jbEntry{p, ext}
	}
}

// Pop returns the next packet whose playout time has come, or nil. Call
// it from the playout loop.
func (j *JitterBuffer) Pop(now time.Time) *Packet {
	if !j.started {
		return nil
	}
	for len(j.pkts) > 0 {
		e := j.pkts[uint16(j.next)]
		if e != nil && e.ext == j.next {
			ts := j.tsOf(e.p)
			due := j.base.Add(time.Duration(float64(ts-j.baseTS)/j.clockRate*float64(time.Second)) + j.Delay())
			if now.Before(due) {
				return nil
			}
			delete(j.pkts, uint16(j.next))
			j.next++
			return e.p
		}
		// Missing: skip it once a later packet is due.
		var earliest *jbEntry
		for _, x := range j.pkts {
			if x.ext > j.next && (earliest == nil || x.ext < earliest.ext) {
				earliest = x
			}
		}
		if earliest == nil {
			return nil
		}
		ts := j.tsOf(earliest.p)
		due := j.base.Add(time.Duration(float64(ts-j.baseTS)/j.clockRate*float64(time.Second)) + j.Delay())
		if now.Before(due) {
			return nil
		}
		j.Lost += int(earliest.ext - j.next)
		j.next = earliest.ext
	}
	return nil
}

// tsOf extends a packet timestamp relative to the newest seen.
func (j *JitterBuffer) tsOf(p *Packet) int64 {
	return j.tsUnwrap.last + int64(int32(p.Timestamp-uint32(j.tsUnwrap.last)))
}

// Len returns the number of buffered packets.
func (j *JitterBuffer) Len() int { return len(j.pkts) }
