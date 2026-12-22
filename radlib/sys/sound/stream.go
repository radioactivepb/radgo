package sound

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Stream is an open output that the program writes samples to. Use one
// goroutine for Write and Drain; the other methods are safe to call from
// any goroutine at any time, also while Write or Drain waits.
//
// Sound starts when half of the latency is queued, or at Drain, whichever
// comes first, and so it does after a gap. So a sound shorter than that
// needs a Drain to be heard.
type Stream struct {
	cfg    config // device changes, under mu
	format audio.Format
	open   openFunc

	wmu     sync.Mutex // held by write and drain
	scratch []float32

	mu        sync.Mutex
	b         backend // nil after a loss, until the next write opens a new one
	ev        *events
	opened    time.Time // when b was
	size      int       // of b's room when empty, -1 if not known yet
	sent      int       // frames b got since then
	tries     int       // of reopen since a device last worked
	picks     int       // calls of SetDevice
	picked    int       // the call that chose cfg.device
	underruns int64     // of earlier backends
	err       error     // sticky
	closed    chan struct{}
	isClosed  bool
	intr      chan struct{} // closed and replaced when a drain must look again
	paused    bool
	primed    bool // enough is queued to start, or a drain asked to
	running   bool // what b was told
	written   int64
	pending   int64     // of written, since the last flush or finished drain
	fresh     int64     // of pending, queued while not primed
	full      time.Time // since when there is no room while not primed, or zero
	flushes   int64
	lastPos   int64
	gain      float32
	target    float32
}

// Open opens an output for samples of format f, of which SampleRate,
// Channels and Layout count; the system converts them to what the device
// runs at. A Layout of 0 is taken as audio.DefaultLayout. Open waits for
// the sound system at most until ctx ends; ctx has no effect later.
//
// The error matches ErrNoDevice when there is nothing to play on and
// errors.ErrUnsupported for a format that cannot be played.
func Open(ctx context.Context, f audio.Format, opt *Options) (*Stream, error) {
	return openWith(ctx, f, opt, openSystem)
}

// openSystem opens the system's backend, which may need more latency than
// asked for. The start rule keeps to what was asked.
func openSystem(ctx context.Context, c config, ev *events) (backend, error) {
	c.latency = max(c.latency, frames(systemMinLatency, c.rate))
	return openBackend(ctx, c, ev)
}

func openWith(ctx context.Context, f audio.Format, opt *Options, open openFunc) (*Stream, error) {
	c, err := newConfig(f, opt)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sound: opening the output: %w", err)
	}
	s := &Stream{cfg: c, format: f, open: open, closed: make(chan struct{}), intr: make(chan struct{}),
		ev: newEvents(), gain: 1, target: 1}
	s.b, err = open(ctx, c, s.ev)
	if err != nil {
		return nil, err
	}
	s.install(s.b, s.ev)
	// 10 ms at a time: enough to be cheap, little enough that a volume
	// ramp and an interrupted write are quick.
	s.scratch = make([]float32, max(1, c.rate/100)*c.chans)
	return s, nil
}

// Format returns the format given to Open.
func (s *Stream) Format() audio.Format { return s.format }

// Write queues interleaved samples, full scale -1 to 1, and waits while
// the queue is full. It returns the number of samples queued, less than
// len(p) only with an error. A NaN plays as 0 and values past full scale
// are cut there. len(p) must be a multiple of the channel count.
//
// While the Stream is paused Write waits once the queue is full. Close
// ends the wait with ErrClosed.
//
// If the device goes away, Write opens the new default device, or the
// one named in Options.Device again, and goes on there; what was queued is
// lost. When that fails for some seconds the error matches ErrDeviceLost
// and the Stream can only be closed. A paused Stream first waits for
// Resume, so a device that is away during a pause does no harm.
func (s *Stream) Write(p []float32) (n int, err error) {
	if len(p)%s.cfg.chans != 0 {
		return 0, fmt.Errorf("sound: %d samples are not whole frames of %d channels", len(p), s.cfg.chans)
	}
	return s.write(p, nil)
}

// errStopped is what write and drain return when their stop is closed.
var errStopped = errors.New("sound: stopped")

func (s *Stream) write(p []float32, stop <-chan struct{}) (n int, err error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for len(p) > 0 {
		k, wake, again, err := s.queue(p, stop)
		n += k
		p = p[k:]
		if errors.Is(err, errLost) {
			err = s.reopen(stop, err)
			if err == nil {
				continue
			}
		}
		if err != nil {
			return n, err
		}
		if k > 0 {
			continue
		}
		select {
		case <-wake:
		case <-again:
		case <-s.closed:
			return n, ErrClosed
		case <-stop:
			return n, errStopped
		}
	}
	return n, nil
}

// fullAfter is how long a queue must have no room, with less in it than
// the start needs, to count as smaller than that. Right after a flush a
// sound server can still have to say that there is room again.
const fullAfter = 100 * time.Millisecond

// errLost marks the loss of a backend inside this file.
var errLost = errors.New("sound: backend lost")

// queue hands as much of p as fits, up to the scratch buffer, to the
// device. With k == 0 and no error the caller waits for wake or again.
func (s *Stream) queue(p []float32, stop <-chan struct{}) (k int, wake <-chan struct{}, again <-chan time.Time, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isClosed {
		return 0, nil, nil, ErrClosed
	}
	// Looked at under the lock: after a Player closed stop and flushed,
	// nothing old gets in behind the flush.
	select {
	case <-stop:
		return 0, nil, nil, errStopped
	default:
	}
	if s.err != nil {
		return 0, nil, nil, s.err
	}
	if err := s.checkLost(); err != nil {
		return 0, nil, nil, err
	}
	room, err := s.b.room()
	if err != nil {
		return 0, nil, nil, s.lose(err)
	}
	if s.size < 0 {
		s.size, s.sent = room, 0
	} else {
		s.prove(room)
	}
	half := int64(s.cfg.latency+1) / 2
	if s.ev.dry.Swap(false) && s.primed {
		// After a gap the sound waits for half the latency again.
		// Without that the first bit written would play at once and end
		// before the next, a second gap.
		// What the device's queue still holds counts, its delay behind
		// that does not.
		s.fresh, s.full, s.primed = int64(max(0, s.size-room)), time.Time{}, false
		if err := s.updateRun(); err != nil {
			return 0, nil, nil, err
		}
	}
	k = min(len(p), room*s.cfg.chans, len(s.scratch))
	if k > 0 {
		buf := s.scratch[:k]
		s.applyGain(buf, p)
		if err := s.b.write(buf); err != nil {
			return 0, nil, nil, s.lose(err)
		}
		s.written += int64(k / s.cfg.chans)
		s.pending += int64(k / s.cfg.chans)
		s.fresh += int64(k / s.cfg.chans)
		s.sent += k / s.cfg.chans
	}
	if !s.primed && s.pending > 0 {
		switch {
		case s.fresh >= half:
			s.primed = true
		case k > 0:
			s.full = time.Time{}
		case s.full.IsZero():
			s.full = time.Now()
			again = time.After(fullAfter)
		case time.Since(s.full) >= fullAfter:
			s.primed = true
		default:
			again = time.After(fullAfter - time.Since(s.full))
		}
	}
	if s.primed {
		s.ev.quiet.Store(false)
		if err := s.updateRun(); err != nil {
			return k, nil, nil, err
		}
	}
	return k, s.ev.wakeCh, again, nil
}

// prove lets the tries start over when the device has taken sound, which
// room shows. The lock is held.
func (s *Stream) prove(room int) {
	if s.size >= 0 && room+s.sent > s.size && time.Since(s.opened) > provenAfter {
		s.tries = 0
	}
}

// updateRun tells the backend to run or pause as the state asks.
// The lock is held.
func (s *Stream) updateRun() error {
	want := s.primed && !s.paused
	if s.b == nil || want == s.running {
		return nil
	}
	if err := s.b.run(want); err != nil {
		return s.lose(err)
	}
	s.running = want
	return nil
}

// checkLost returns an error wrapping errLost when there is no working
// backend. The lock is held.
func (s *Stream) checkLost() error {
	if s.b == nil {
		return errLost
	}
	if err := s.ev.err(); err != nil {
		return s.lose(err)
	}
	return nil
}

// lose gives up the backend because of err. What it had queued is gone
// and counts as played. The lock is held.
func (s *Stream) lose(err error) error {
	s.drop()
	return fmt.Errorf("%w: %w", errLost, err)
}

// drop closes the backend, if there is one. The lock is held.
func (s *Stream) drop() {
	s.running, s.primed, s.pending, s.fresh, s.full = false, false, 0, 0, time.Time{}
	s.interrupt() // first: a drain of the backend ends with it
	if s.b != nil {
		s.b.close()
		s.b = nil
		s.underruns += s.ev.underruns.Load()
		s.ev.wake() // a write that waits for room
	}
}

// interrupt makes a waiting drain look at the state again. The lock is
// held.
func (s *Stream) interrupt() {
	close(s.intr)
	s.intr = make(chan struct{})
}

// reopenWaits are the waits between the tries to open a new device. A
// restarting sound server needs a second or two, a new default device
// less.
var reopenWaits = []time.Duration{0, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond,
	800 * time.Millisecond, 1500 * time.Millisecond, 2 * time.Second}

// provenAfter is how long a device must have played for the tries to
// start over. One that opens and fails at its first use, again and
// again, so ends in ErrDeviceLost.
const provenAfter = time.Second

// openWait is how long one try may take. A sound system that hangs for
// that long gets one more.
const openWait = 5 * time.Second

// errStuck is the loss of a device that is there and takes no sound, which
// takes a backend some seconds to say. It gets fewer tries.
var errStuck = errors.New("the device takes no sound")

// reopen opens the device again after a loss, unless SetDevice does, or
// sets the sticky error. The write lock is held.
func (s *Stream) reopen(stop <-chan struct{}, err error) error {
	last := len(reopenWaits)
	if errors.Is(err, errStuck) {
		s.mu.Lock()
		s.tries = max(s.tries, last-2)
		s.mu.Unlock()
	}
	for {
		s.mu.Lock()
		if s.isClosed {
			s.mu.Unlock()
			return ErrClosed
		}
		if s.b != nil {
			s.mu.Unlock()
			return nil
		}
		if s.err != nil {
			s.mu.Unlock()
			return s.err
		}
		intr := s.intr // closed by SetDevice, Pause, Resume and Flush
		if s.paused {
			s.tries = 0 // the user takes a while, a device may too
			s.mu.Unlock()
			select {
			case <-intr:
			case <-s.closed:
			case <-stop:
				return errStopped
			}
			continue
		}
		if s.tries >= last {
			s.err = fmt.Errorf("%w (%w)", ErrDeviceLost, err)
			s.mu.Unlock()
			return s.err
		}
		cfg, wait := s.cfg, reopenWaits[s.tries]
		s.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), wait+openWait)
		go func() {
			select {
			case <-intr:
			case <-s.closed:
			case <-stop:
			case <-ctx.Done():
			}
			cancel()
		}()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
		ev := newEvents()
		var b backend
		e := ctx.Err()
		if e == nil {
			b, e = s.open(ctx, cfg, ev)
		}
		timeout := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()

		select {
		case <-stop:
			if e == nil {
				b.close()
			}
			return errStopped
		default:
		}
		tooLate := false
		s.mu.Lock()
		switch {
		case e == nil && s.b == nil && !s.isClosed && cfg == s.cfg:
			s.tries++ // it must prove itself first
			s.install(b, ev)
		case e == nil:
			tooLate = true
		case s.intr == intr: // not interrupted, so a try that counts
			err = e
			if s.tries++; timeout {
				s.tries = max(s.tries, last-1)
			}
		}
		s.mu.Unlock()
		if tooLate {
			b.close()
		}
	}
}

// install makes b the backend. The lock is held, except in openWith.
func (s *Stream) install(b backend, ev *events) {
	s.b, s.ev, s.opened, s.size = b, ev, time.Now(), -1
}

// waitResumed waits until the Stream is not paused.
func (s *Stream) waitResumed() error {
	for {
		s.mu.Lock()
		paused, closed, intr := s.paused, s.isClosed, s.intr
		s.mu.Unlock()
		if closed {
			return ErrClosed
		}
		if !paused {
			return nil
		}
		select {
		case <-intr:
		case <-s.closed:
		}
	}
}

// SetDevice moves the sound to another device: a Device.ID, or "" for the
// default one, as in Options.Device. At most a latency of the sound is
// lost. If the device cannot be opened the error is one of those of Open
// and the sound goes on where it is. Of several calls at a time the one
// that began last counts, unless it fails.
func (s *Stream) SetDevice(ctx context.Context, id string) error {
	if strings.ContainsRune(id, 0) {
		return errors.New("sound: NUL in the device ID")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("sound: opening the output: %w", err)
	}
	s.mu.Lock()
	cfg, closed, err := s.cfg, s.isClosed, s.err
	s.picks++
	pick := s.picks
	s.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if err != nil {
		return err
	}
	cfg.device = id
	ev := newEvents()
	b, err := s.open(ctx, cfg, ev)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.isClosed:
		b.close()
		return ErrClosed
	case s.err != nil:
		b.close()
		return s.err
	case s.picked > pick:
		b.close()
		return nil
	}
	s.drop()
	s.cfg.device, s.picked, s.tries = id, pick, 0
	s.install(b, ev)
	return nil
}

// applyGain copies src to dst with the volume, which moves to its target
// over 10 ms so that a change makes no click. The lock is held.
func (s *Stream) applyGain(dst, src []float32) {
	if s.pending == 0 {
		s.gain = s.target // nothing is playing that a jump could disturb
	}
	step := 100 / float32(s.cfg.rate)
	ch := s.cfg.chans
	for i := 0; i < len(dst); i += ch {
		if s.gain < s.target {
			s.gain = min(s.gain+step, s.target)
		} else if s.gain > s.target {
			s.gain = max(s.gain-step, s.target)
		}
		for c, v := range src[i : i+ch] {
			if v != v {
				v = 0
			}
			dst[i+c] = min(max(v, -1), 1) * s.gain
		}
	}
}

// Drain waits until everything written has been heard. While the Stream
// is paused it goes on waiting; Flush ends it, and so does a loss of the
// device, which the next Write deals with. A Write afterwards starts the
// sound anew. If ctx ends first the sound plays on and the error wraps
// ctx.Err().
func (s *Stream) Drain(ctx context.Context) error {
	if err := s.drain(ctx.Done()); !errors.Is(err, errStopped) {
		return err
	}
	return fmt.Errorf("sound: draining: %w", ctx.Err())
}

func (s *Stream) drain(stop <-chan struct{}) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	flushes := s.flushes
	for {
		if s.isClosed {
			return ErrClosed
		}
		if s.err != nil {
			return s.err
		}
		if s.checkLost() != nil {
			return nil
		}
		if s.pending == 0 || s.flushes != flushes {
			return nil
		}
		s.primed = true
		s.ev.quiet.Store(true)
		if err := s.updateRun(); err != nil {
			continue // checkLost has the answer
		}
		intr, ev := s.intr, s.ev
		if s.paused {
			s.mu.Unlock()
			select {
			case <-intr:
			case <-s.closed:
			case <-ev.lostCh:
			case <-stop:
				s.mu.Lock()
				return errStopped
			}
			s.mu.Lock()
			continue
		}
		// One channel for the backend that closes when any of the
		// reasons to stop does.
		end := make(chan struct{})
		done := make(chan struct{})
		go func() {
			select {
			case <-intr:
			case <-s.closed:
			case <-ev.lostCh:
			case <-stop:
			case <-done:
			}
			close(end)
		}()
		b := s.b
		s.mu.Unlock()
		err := b.drain(end)
		close(done)
		<-end
		s.mu.Lock()
		if errors.Is(err, errStopped) {
			select {
			case <-stop:
				s.ev.quiet.Store(false)
				return errStopped
			default:
			}
		}
		if intr != s.intr || s.isClosed || ev.err() != nil {
			continue
		}
		if err != nil {
			s.lose(err)
			continue
		}
		if time.Since(s.opened) > provenAfter {
			s.tries = 0 // all of it was heard
		}
		s.pending, s.fresh, s.full, s.primed = 0, 0, time.Time{}, false
		s.updateRun()
		return nil
	}
}

// Flush drops the sound that is queued and not heard yet, for a seek or a
// stop. The dropped frames count as played for Position. Sound starts
// again when enough new samples are written.
func (s *Stream) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flush()
}

func (s *Stream) flush() error {
	if s.isClosed {
		return ErrClosed
	}
	if s.err != nil {
		return s.err
	}
	s.flushes++
	if s.b != nil {
		if room, err := s.b.room(); err == nil {
			s.prove(room)
		}
	}
	s.size = -1
	s.primed, s.pending, s.fresh, s.full = false, 0, 0, time.Time{}
	s.ev.quiet.Store(true)
	if s.b != nil && s.updateRun() == nil {
		if err := s.b.flush(); err != nil {
			s.lose(err) // the next write opens a new one
		}
	}
	s.interrupt()
	s.ev.wake()
	return nil
}

// Pause stops the sound at once and keeps what is queued. Pausing a
// paused Stream does nothing.
func (s *Stream) Pause() error { return s.setPaused(true) }

// Resume goes on after Pause.
func (s *Stream) Resume() error { return s.setPaused(false) }

func (s *Stream) setPaused(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isClosed {
		return ErrClosed
	}
	if s.err != nil {
		return s.err
	}
	if s.paused != on {
		s.paused = on
		s.updateRun() // a loss shows at the next write
		s.interrupt()
	}
	return nil
}

// SetVolume sets the volume of this Stream: 0 is silence, 1 leaves the
// samples as they are, and the loudness follows the amplitude. Values
// outside are moved to the nearer end. The change is made to the samples
// written from now on, so it is heard after the latency. The volume that
// the system's mixer shows for the program is a different one and stays
// the user's.
func (s *Stream) SetVolume(v float64) {
	if !(v > 0) {
		v = 0
	}
	s.mu.Lock()
	s.target = float32(min(v, 1))
	s.mu.Unlock()
}

// Queued returns how many frames are written and not heard yet, an
// estimate that includes the delay of the device where the system knows
// it.
func (s *Stream) Queued() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int(s.queuedFrames())
}

func (s *Stream) queuedFrames() int64 {
	if s.b == nil || s.isClosed || s.pending == 0 {
		return 0
	}
	return min(max(int64(s.b.queued()), 0), s.pending)
}

// Position returns how many frames have been heard since Open: those
// written less those queued. It is an estimate, as a rule right to a few
// hundredths of a second, and never goes back. Turn it into a time with
// media.ToDuration.
func (s *Stream) Position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.position()
}

func (s *Stream) position() int64 {
	if s.isClosed {
		return s.lastPos // what was heard until then
	}
	s.lastPos = max(s.lastPos, s.written-s.queuedFrames())
	return s.lastPos
}

// Underruns returns how often the sound had a gap because Write did not
// come in time. When it grows, use more Latency.
func (s *Stream) Underruns() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b == nil {
		return s.underruns
	}
	return s.underruns + s.ev.underruns.Load()
}

// Close stops the sound at once and frees the output. Call Drain first to
// hear the end. Further calls return nil.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isClosed {
		return nil
	}
	s.position()
	s.isClosed = true
	close(s.closed)
	s.drop()
	return nil
}
