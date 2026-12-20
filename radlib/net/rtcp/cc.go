package rtcp

import (
	"math"
	"sync"
	"time"
)

// BandwidthEstimator is a send-side congestion controller in the style of
// Google Congestion Control (draft-ietf-rmcat-gcc): a delay-based
// estimator that watches the trend of one-way delay variation in
// transport-wide feedback, combined with a loss-based estimator. It is a
// compact version of the algorithm, enough to keep a call from flooding
// a link and to ramp up when the path allows.
//
// Tell it about every packet sent with a transport-wide sequence number,
// feed it every TransportCC packet received, and read TargetBitrate to
// configure encoders. It is safe for concurrent use. The target is the
// lower of the delay-based and loss-based rates, clamped to [min, max].
type BandwidthEstimator struct {
	mu       sync.Mutex
	min, max float64
	delay    float64 // delay-based rate
	loss     float64 // loss-based rate
	sent     map[uint16]sentPacket
	unwrap   seqUnwrap

	// delay-based detector state
	lastGroupSend    time.Time
	lastGroupArrival time.Time
	groupSend        time.Time
	groupArrival     time.Time
	groupSize        int
	haveGroup        bool
	accDelay         float64
	smoothDelay      float64
	samples          [][2]float64 // (arrival ms, smoothed delay ms)
	deltas           int
	threshold        float64
	lastThreshUpdate time.Time
	overusing        time.Duration
	lastUpdate       time.Time
	state            int // -1 underuse, 0 normal, 1 overuse
	firstArrival     time.Time

	acked []ackedSample
}

type sentPacket struct {
	at   time.Time
	size int
}

type ackedSample struct {
	at   time.Time
	size int
}

// NewBandwidthEstimator starts at initial bits per second and stays
// within [min, max].
func NewBandwidthEstimator(initial, min, max int) *BandwidthEstimator {
	return &BandwidthEstimator{
		min: float64(min), max: float64(max), delay: float64(initial), loss: float64(initial),
		sent: map[uint16]sentPacket{}, threshold: 12.5,
	}
}

// OnSent records a packet of size bytes sent with transport-wide sequence
// number seq.
func (e *BandwidthEstimator) OnSent(seq uint16, size int, at time.Time) {
	e.mu.Lock()
	e.sent[seq] = sentPacket{at, size}
	if len(e.sent) > 1<<15 {
		// Forget the oldest half; feedback for them will never come.
		for s := range e.sent {
			if int16(seq-s) > 1<<14 {
				delete(e.sent, s)
			}
		}
	}
	e.mu.Unlock()
}

// TargetBitrate returns the current estimate in bits per second.
func (e *BandwidthEstimator) TargetBitrate() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return int(e.clamp(math.Min(e.delay, e.loss)))
}

func (e *BandwidthEstimator) clamp(r float64) float64 { return math.Max(e.min, math.Min(e.max, r)) }

// OnFeedback processes one transport-wide feedback packet.
func (e *BandwidthEstimator) OnFeedback(fb *TransportCC, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ref := time.Unix(0, int64(fb.ReferenceTime)*int64(refUnit))
	lost, total := 0, 0
	for _, p := range fb.Packets {
		sp, ok := e.sent[p.Sequence]
		if !ok {
			continue
		}
		total++
		if !p.Received {
			lost++
			continue
		}
		delete(e.sent, p.Sequence)
		arrival := ref.Add(p.Arrival)
		e.acked = append(e.acked, ackedSample{now, sp.size})
		e.packet(sp.at, arrival, sp.size)
	}
	// Keep a 1 s window of acknowledged bytes.
	cut := 0
	for cut < len(e.acked) && now.Sub(e.acked[cut].at) > time.Second {
		cut++
	}
	e.acked = e.acked[cut:]
	e.updateRates(now, lost, total)
}

// ackedRate returns the acknowledged throughput in bits per second.
func (e *BandwidthEstimator) ackedRate() float64 {
	if len(e.acked) < 2 {
		return 0
	}
	bytes := 0
	for _, a := range e.acked {
		bytes += a.size
	}
	span := e.acked[len(e.acked)-1].at.Sub(e.acked[0].at).Seconds()
	return float64(bytes*8) / math.Max(span, 0.25)
}

// packet feeds one acknowledged packet into the delay detector. Packets
// sent within 5 ms form a group, as in GCC's inter-arrival module.
func (e *BandwidthEstimator) packet(send, arrival time.Time, size int) {
	if e.firstArrival.IsZero() {
		e.firstArrival = arrival
	}
	if !e.haveGroup {
		e.groupSend, e.groupArrival, e.groupSize, e.haveGroup = send, arrival, size, true
		return
	}
	if send.Sub(e.groupSend) < 5*time.Millisecond && send.Sub(e.groupSend) >= 0 {
		if arrival.After(e.groupArrival) {
			e.groupArrival = arrival
		}
		e.groupSize += size
		return
	}
	if !e.lastGroupSend.IsZero() {
		d := e.groupArrival.Sub(e.lastGroupArrival).Seconds() - e.groupSend.Sub(e.lastGroupSend).Seconds()
		e.trend(d*1000, e.groupArrival)
	}
	e.lastGroupSend, e.lastGroupArrival = e.groupSend, e.groupArrival
	e.groupSend, e.groupArrival, e.groupSize = send, arrival, size
}

// trend updates the trendline filter with a delay variation in ms.
func (e *BandwidthEstimator) trend(dms float64, at time.Time) {
	e.deltas++
	e.accDelay += dms
	e.smoothDelay = 0.9*e.smoothDelay + 0.1*e.accDelay
	x := at.Sub(e.firstArrival).Seconds() * 1000
	e.samples = append(e.samples, [2]float64{x, e.smoothDelay})
	if len(e.samples) > 20 {
		e.samples = e.samples[1:]
	}
	if len(e.samples) < 20 {
		return
	}
	var mx, my float64
	for _, s := range e.samples {
		mx += s[0]
		my += s[1]
	}
	mx /= float64(len(e.samples))
	my /= float64(len(e.samples))
	var num, den float64
	for _, s := range e.samples {
		num += (s[0] - mx) * (s[1] - my)
		den += (s[0] - mx) * (s[0] - mx)
	}
	if den == 0 {
		return
	}
	slope := num / den
	modified := math.Min(float64(e.deltas), 60) * slope * 4
	// Adaptive threshold (GCC section 5.4).
	if !e.lastThreshUpdate.IsZero() {
		dt := math.Min(at.Sub(e.lastThreshUpdate).Seconds()*1000, 100)
		k := 0.039
		if math.Abs(modified) > e.threshold {
			k = 0.0087
		}
		if math.Abs(modified) < e.threshold+15 {
			e.threshold += k * (math.Abs(modified) - e.threshold) * dt
			e.threshold = math.Max(6, math.Min(600, e.threshold))
		}
	}
	e.lastThreshUpdate = at
	switch {
	case modified > e.threshold:
		e.state = 1
	case modified < -e.threshold:
		e.state = -1
	default:
		e.state = 0
	}
}

func (e *BandwidthEstimator) updateRates(now time.Time, lost, total int) {
	dt := 0.1
	if !e.lastUpdate.IsZero() {
		dt = math.Min(now.Sub(e.lastUpdate).Seconds(), 1)
	}
	e.lastUpdate = now
	acked := e.ackedRate()
	switch e.state {
	case 1:
		if acked > 0 {
			e.delay = math.Min(e.delay, 0.85*acked)
		} else {
			e.delay *= 0.85
		}
	case 0:
		e.delay *= math.Pow(1.08, dt)
		if acked > 0 {
			e.delay = math.Min(e.delay, 1.5*acked+10000)
		}
	}
	e.delay = e.clamp(e.delay)
	if total > 0 {
		frac := float64(lost) / float64(total)
		switch {
		case frac > 0.10:
			e.loss *= 1 - 0.5*frac
		case frac < 0.02:
			e.loss *= math.Pow(1.08, dt)
		}
		e.loss = e.clamp(e.loss)
	}
}
