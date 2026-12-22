//go:build unix && !darwin

package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

const systemMinLatency = 0

// openBackend opens a stream on the PulseAudio or PipeWire server.
func openBackend(ctx context.Context, c config, ev *events) (backend, error) {
	name := c.name
	if name == "" {
		name = programName()
	}
	b := &paStream{cfg: c, ev: ev, frame: 4 * c.chans}
	conn, err := paDial(ctx, name, func(p *paConn) {
		b.conn = p
		p.onEvent = b.event
		p.onEnd = ev.lost
	})
	if err != nil {
		return nil, err
	}
	b.conn = conn
	if c.device != "" {
		// PipeWire takes any name and then plays on the default device.
		devices, err := paDevices(ctx, conn)
		if err == nil && !slices.ContainsFunc(devices, func(d Device) bool { return d.ID == c.device }) {
			err = fmt.Errorf("%w: device %q", ErrNoDevice, c.device)
		}
		if err != nil {
			conn.close()
			return nil, err
		}
	}
	if err := b.create(ctx); err != nil {
		conn.close()
		if errors.Is(err, paError(paErrNoEntity)) {
			return nil, fmt.Errorf("%w: device %q", ErrNoDevice, c.device)
		}
		return nil, fmt.Errorf("sound: opening the stream: %w", err)
	}
	return b, nil
}

// paStream is a playback stream, on a connection of its own.
type paStream struct {
	cfg   config
	ev    *events
	conn  *paConn
	frame int // bytes

	buf []byte // of write

	mu      sync.Mutex
	channel uint32
	credit  int64 // bytes the server wants
	running bool
	epoch   int   // counts flushes, to tell old timings
	sent    int64 // frames written since the last flush
	base    int64 // of sent, before the last start
	idle    int64 // the server's byte count at the last flush, -1 if not known yet

	// The last timing: at time at, queue frames of the first atSent ones
	// were not heard. It counts down while ticking.
	timed   bool
	ticking bool
	at      time.Time
	queue   float64
	atSent  int64
	asked   time.Time // last request, zero if answered
	askedAt time.Time // last request
}

// create makes the stream, corked.
func (b *paStream) create(ctx context.Context) error {
	c := b.cfg
	var w paWriter
	w.sampleSpec(paSampleFloat32, byte(c.chans), uint32(c.rate))
	w.channelMap(paChannelMap(c.layout, c.chans))
	w.u32(paInvalid) // device index
	if c.device == "" {
		w.null()
	} else {
		w.str(c.device)
	}
	w.u32(paInvalid)                   // most bytes queued: the server's choice
	w.bools(true)                      // corked
	w.u32(uint32(c.latency * b.frame)) // bytes queued
	w.u32(uint32(b.frame))             // bytes to start after a gap: the Stream decides, so one frame
	w.u32(paInvalid)                   // smallest request: the server's choice
	w.u32(0)                           // not in step with another stream
	w.volume(c.chans)
	// No remapping, no remixing, the device's format, rate and channels,
	// no moving, variable rate: none of them.
	w.bools(false, false, false, false, false, false, false)
	// Not muted; the latency is to include the device's.
	w.bools(false, true)
	w.proplist("media.name", "Playback")
	w.bools(false, false)        // volume not set, so the user's stays; no early requests
	w.bools(false, false, false) // muting not set, suspending as usual
	w.bools(false)               // the volume is absolute
	w.bools(false)               // no passthrough
	w.u8(0)                      // no other formats

	// The answer is read on the reading goroutine: requests may follow it
	// at once.
	done := make(chan error, 1)
	_, err := b.conn.send(paCmdCreatePlayback, w.b, func(r *paReader, err error) {
		if err == nil {
			b.mu.Lock()
			b.channel = r.u32()
			r.u32() // index
			b.credit += int64(r.u32())
			b.mu.Unlock()
			err = r.err
		}
		done <- err
	})
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// event handles what the server sends by itself.
func (b *paStream) event(cmd uint32, r *paReader) {
	switch cmd {
	case paCmdRequest:
		r.u32() // the only channel
		n := r.u32()
		if r.err != nil {
			return
		}
		b.mu.Lock()
		// More than MaxLatency of the widest format is no real wish.
		b.credit = min(b.credit+int64(n), 1<<30)
		b.mu.Unlock()
		b.ev.wake()
	case paCmdUnderflow:
		// The servers also send this after a drain, a flush or the start,
		// sometimes late, when there is new sound already. The place in
		// the stream tells: a real one is not before the end of what the
		// server had when it was told to start.
		r.u32()
		if b.conn.version >= 23 {
			at := r.s64()
			b.mu.Lock()
			real := b.idle >= 0 && at > b.idle && at >= b.idle+b.base*int64(b.frame)
			b.mu.Unlock()
			if r.err != nil || !real {
				return
			}
		}
		b.ev.underrun()
	case paCmdStreamKilled:
		b.ev.lost(errors.New("the sound server ended the stream"))
	}
}

func (b *paStream) room() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return int(max(b.credit, 0) / int64(b.frame)), nil
}

func (b *paStream) write(p []float32) error {
	if cap(b.buf) < 4*len(p) {
		b.buf = make([]byte, 4*len(p))
	}
	buf := b.buf[:4*len(p)]
	for i, v := range p {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(v))
	}
	b.mu.Lock()
	b.credit -= int64(len(buf))
	b.sent += int64(len(p) / b.cfg.chans)
	ch := b.channel
	b.mu.Unlock()
	// Large packets are cut: 64 KiB is what the servers' own library
	// sends at most.
	for most := 65536 / b.frame * b.frame; len(buf) > 0; {
		n := min(len(buf), most)
		if err := b.conn.packet(ch, buf[:n]); err != nil {
			return err
		}
		buf = buf[n:]
	}
	b.askTiming(false)
	return nil
}

func (b *paStream) run(on bool) error {
	b.mu.Lock()
	now := time.Now()
	if b.timed {
		b.queue, b.at, b.atSent = b.estimate(now), now, b.sent
	}
	b.running = on
	b.ticking = b.timed && on
	if on {
		b.base = b.sent
	}
	b.mu.Unlock()
	var w paWriter
	w.u32(b.channel)
	w.bools(!on)
	if _, err := b.conn.send(paCmdCorkPlayback, w.b, nil); err != nil {
		return err
	}
	b.askTiming(true)
	return nil
}

func (b *paStream) flush() error {
	b.mu.Lock()
	b.epoch++
	b.sent, b.base, b.timed, b.ticking, b.idle = 0, 0, false, false, -1
	b.mu.Unlock()
	var w paWriter
	w.u32(b.channel)
	if _, err := b.conn.send(paCmdFlushPlayback, w.b, nil); err != nil {
		return err
	}
	b.askTiming(true) // for idle
	return nil
}

func (b *paStream) queued() int {
	b.askTiming(false)
	b.mu.Lock()
	defer b.mu.Unlock()
	return int(math.Ceil(b.estimate(time.Now())))
}

// estimate works out how many frames are not heard. b.mu is held.
func (b *paStream) estimate(now time.Time) float64 {
	if !b.timed {
		return float64(b.sent)
	}
	q := b.queue + float64(b.sent-b.atSent)
	if b.ticking {
		q -= now.Sub(b.at).Seconds() * float64(b.cfg.rate)
	}
	return min(max(q, 0), float64(b.sent))
}

// timingEvery is how often the server is asked for the timing.
const timingEvery = 100 * time.Millisecond

// askTiming asks the server where it is, if the last answer is old, or
// at once.
func (b *paStream) askTiming(now bool) {
	b.mu.Lock()
	t := time.Now()
	if !now && (!b.running || !b.asked.IsZero() || t.Sub(b.askedAt) < timingEvery) {
		b.mu.Unlock()
		return
	}
	b.asked, b.askedAt = t, t
	epoch, sent, ch := b.epoch, b.sent, b.channel
	b.mu.Unlock()
	var w paWriter
	w.u32(ch)
	w.timeval(0, 0)
	b.conn.send(paCmdGetLatency, w.b, func(r *paReader, err error) {
		if err != nil {
			return
		}
		sink := r.usec() // the delay of the device and what is on its way to it
		r.usec()
		playing := r.boolean()
		r.timeval()
		r.timeval()
		wi, ri := r.s64(), r.s64()
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.askedAt == t {
			b.asked = time.Time{}
		}
		if r.err != nil || b.epoch != epoch {
			return
		}
		if b.idle < 0 {
			b.idle = wi - sent*int64(b.frame)
		}
		if b.askedAt != t {
			return
		}
		got := time.Now()
		b.queue = float64(wi-ri)/float64(b.frame) + float64(min(sink, 60e6))*1e-6*float64(b.cfg.rate)
		b.at = t.Add(got.Sub(t) / 2) // the server looked at some time in between
		b.atSent = sent
		b.timed = true
		b.ticking = playing && b.running
	})
}

func (b *paStream) drain(stop <-chan struct{}) error {
	b.mu.Lock()
	ch := b.channel
	b.mu.Unlock()
	var w paWriter
	w.u32(ch)
	done := make(chan error, 1)
	tag, err := b.conn.send(paCmdDrainPlayback, w.b, func(_ *paReader, err error) { done <- err })
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		if err != nil {
			return err
		}
		// PipeWire plays the last piece filled up with silence and counts
		// that as read, so it would take what is written next for late and
		// drop as much of it. A flush sets that right.
		return b.flush()
	case <-stop:
		b.conn.forget(tag)
		return errStopped
	}
}

// close ends the connection; the server drops the stream with it.
func (b *paStream) close() {
	b.ev.quiet.Store(true)
	b.conn.close()
}

func paDevices(ctx context.Context, p *paConn) ([]Device, error) {
	r, err := p.call(ctx, paCmdGetServerInfo, nil)
	if err != nil {
		return nil, fmt.Errorf("sound: listing devices: %w", err)
	}
	r.str() // server name, version, user and host
	r.str()
	r.str()
	r.str()
	r.sampleSpec()
	def := r.str()
	if r.err != nil {
		return nil, fmt.Errorf("sound: listing devices: %w", r.err)
	}
	r, err = p.call(ctx, paCmdGetSinkInfoList, nil)
	if err != nil {
		return nil, fmt.Errorf("sound: listing devices: %w", err)
	}
	var out []Device
	for len(r.b) > 0 {
		s := r.sink(p.version)
		if r.err != nil {
			return nil, fmt.Errorf("sound: listing devices: %w", r.err)
		}
		out = append(out, Device{ID: s.name, Name: s.desc, Default: s.name == def,
			SampleRate: int(s.rate), Channels: int(s.chans)})
	}
	return out, nil
}

func listDevices(ctx context.Context) ([]Device, error) {
	p, err := paDial(ctx, programName(), nil)
	if err != nil {
		return nil, err
	}
	defer p.close()
	return paDevices(ctx, p)
}

func watchDevices(ctx context.Context, onChange func([]Device)) error {
	changed := make(chan struct{}, 1)
	ended := make(chan error, 1)
	p, err := paDial(ctx, programName(), func(p *paConn) {
		p.onEvent = func(cmd uint32, _ *paReader) {
			if cmd == paCmdSubscribeEvent {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		}
		p.onEnd = func(err error) { ended <- err }
	})
	if err != nil {
		return err
	}
	defer p.close()
	var w paWriter
	w.u32(paSubscribeSink | paSubscribeSrv)
	if _, err := p.call(ctx, paCmdSubscribe, w.b); err != nil {
		return fmt.Errorf("sound: watching devices: %w", err)
	}
	for {
		d, err := paDevices(ctx, p)
		if err != nil {
			return err
		}
		onChange(d)
		select {
		case <-changed:
			// A new device comes with a burst of events, and the volume
			// keys make many: look once when it has calmed down a little.
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
			}
			select {
			case <-changed:
			default:
			}
		case err := <-ended:
			return fmt.Errorf("sound: watching devices: connection to the sound server lost: %w", err)
		case <-ctx.Done():
			return fmt.Errorf("sound: watching devices: %w", ctx.Err())
		}
	}
}
