package player

import (
	"errors"
	"io"
	"runtime"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

const (
	maxWaiting = 4                      // decoded frames that wait for their time; twice as many halves of interlaced ones
	tooLate    = 500 * time.Millisecond // behind the clock, after which to leave out what is left up to a key frame
	nobody     = 100 * time.Millisecond // after its time a frame is dropped even if none was asked for
	maxBad     = 200                    // packets in a row that can't be decoded
)

// frameDecoder is what a screen needs of a *decode.Decoder.
type frameDecoder interface {
	Info() decode.Info
	Decode(media.Packet) ([]*video.Frame, error)
	Drain() ([]*video.Frame, error)
	Reset() error
	Close() error
}

type openDecoder func(media.Track, *decode.Options) (frameDecoder, error)

func systemDecoder(t media.Track, o *decode.Options) (frameDecoder, error) {
	d, err := decode.Open(t, o)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// screen decodes the picture ahead and picks the frame for a moment.
type screen struct {
	track   media.Track // written with work and mu held
	lane    *lane
	clock   *clock
	reopen  func(media.Track) (frameDecoder, error)
	changed func()
	restart func() // seeks to where the clock is, after the decoder was lost
	half    bool   // only one picture of each interlaced frame is shown

	work sync.Mutex // held while dec is used; taken before mu
	dec  frameDecoder
	info decode.Info // under mu

	mu      sync.Mutex
	queue   []*video.Frame
	cur     *video.Frame // the one that Frame returned last
	spare   *video.Frame // the newest one from before target
	target  time.Duration
	fresh   bool // the next frame is shown whatever its time is
	ready   bool // there is a frame since the last seek
	eof     bool // the queue has the last frames
	end     time.Duration
	err     error
	bad     int
	lost    int // times in a row that the decoder was lost
	shown   int64
	dropped int64
	skipped int64
	split   bool          // the last frame was made two
	before  time.Duration // its time

	wake chan struct{}
	stop chan struct{}
	done chan struct{}
}

func newScreen(t media.Track, l *lane, c *clock, dec frameDecoder) *screen {
	return &screen{
		track: t, lane: l, clock: c, dec: dec, info: dec.Info(), fresh: true,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
}

func (s *screen) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// close ends the goroutine and gives back the frames. The lane is halted or
// closed.
func (s *screen) close() {
	close(s.stop)
	<-s.done
	s.dec.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
	if s.cur != nil {
		s.cur.Release()
		s.cur = nil
	}
}

// drop gives back the frames that wait. mu is held.
func (s *screen) drop() {
	for i, f := range s.queue {
		f.Release()
		s.queue[i] = nil
	}
	s.queue = s.queue[:0]
	if s.spare != nil {
		s.spare.Release()
		s.spare = nil
	}
}

// reset prepares for the packets of another place: the frame at target is
// shown first. work is held.
func (s *screen) reset(target time.Duration) {
	if err := s.dec.Reset(); err != nil {
		s.replace()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
	s.target, s.end = target, 0
	s.fresh, s.ready, s.eof, s.err, s.bad = true, false, false, nil, 0
}

// replace opens the decoder again. work is held.
func (s *screen) replace() {
	s.dec.Close()
	dec, err := s.reopen(s.track)
	if err != nil {
		dec = noDecoder{err}
	}
	s.dec = dec
	s.mu.Lock()
	s.info = dec.Info()
	s.mu.Unlock()
}

// noDecoder stands for a decoder that couldn't be opened again.
type noDecoder struct{ err error }

func (noDecoder) Info() decode.Info                             { return decode.Info{} }
func (d noDecoder) Decode(media.Packet) ([]*video.Frame, error) { return nil, d.err }
func (d noDecoder) Drain() ([]*video.Frame, error)              { return nil, d.err }
func (d noDecoder) Reset() error                                { return d.err }
func (noDecoder) Close() error                                  { return nil }

func (s *screen) run() {
	defer close(s.done)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		wait := s.room()
		if wait != 0 {
			var late <-chan time.Time
			if wait > 0 {
				timer.Reset(wait)
				late = timer.C
			}
			select {
			case <-s.wake:
			case <-late:
			case <-s.stop:
				return
			}
			continue
		}
		s.work.Lock()
		err := s.step()
		s.work.Unlock()
		if err == errHalted {
			// Whoever halted the lane waits for work.
			select {
			case <-s.stop:
				return
			case <-s.wake:
			case <-time.After(time.Millisecond):
			}
		}
		select {
		case <-s.stop:
			return
		default:
			runtime.Gosched()
		}
	}
}

// room returns 0 if there is room for another frame, how long until there may
// be, or -1 if that isn't known. Frames that nobody asked for in time, as when
// the window is hidden, make room.
func (s *screen) room() time.Duration {
	now, runs, speed := s.clock.read()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eof && len(s.queue) == 0 {
		return -1
	}
	most := maxWaiting
	if s.split {
		most *= 2
	}
	if !s.eof && len(s.queue) < most {
		return 0
	}
	if len(s.queue) < 2 || !runs {
		return -1
	}
	for len(s.queue) > 1 && s.queue[1].Time+nobody <= now {
		s.queue[0].Release()
		s.queue = s.queue[:copy(s.queue, s.queue[1:])]
		s.dropped++
	}
	if !s.eof && len(s.queue) < most {
		return 0
	}
	if len(s.queue) < 2 {
		return -1
	}
	return max(time.Duration(float64(s.queue[1].Time+nobody-now)/speed), time.Millisecond)
}

// step decodes one packet. work is held.
func (s *screen) step() error {
	s.mu.Lock()
	eof := s.eof
	s.mu.Unlock()
	if eof {
		return nil
	}
	p, err := s.lane.ReadPacket()
	var te *matroska.TrackError
	var change *media.FormatChange
	var frames []*video.Frame
	switch {
	case errors.As(err, &change):
		frames, _ = s.dec.Drain()
		s.add(frames)
		s.mu.Lock()
		s.track = change.Track
		s.mu.Unlock()
		s.replace()
		return nil
	case err == errHalted:
		return err
	case errors.As(err, &te):
		return s.failed(err)
	case err != nil:
		frames, _ = s.dec.Drain()
		s.add(frames)
		if err == io.EOF {
			err = nil
		}
		s.finish(err)
		return nil
	}
	frames, err = s.dec.Decode(p)
	s.add(frames)
	if err != nil {
		return s.failed(err)
	}
	if len(frames) > 0 {
		s.catchUp(frames[len(frames)-1].Time)
	}
	return nil
}

func (s *screen) failed(err error) error {
	s.mu.Lock()
	s.bad++
	give := s.bad >= maxBad
	lost := errors.Is(err, decode.ErrLost)
	if lost {
		s.lost++
		give = s.lost > 3
	}
	s.mu.Unlock()
	switch {
	case give:
		s.finish(err)
	case lost:
		s.replace()
		s.lane.f.halt() // nothing more until the seek
		s.restart()
	}
	return nil
}

// finish says that no more frames come.
func (s *screen) finish(err error) {
	s.mu.Lock()
	if s.spare != nil { // the place asked for is past the last frame
		if s.ready {
			s.spare.Release()
		} else {
			s.queue = append(s.queue, s.spare)
		}
		s.spare = nil
	}
	s.eof, s.ready, s.err = true, true, err
	if n := len(s.queue); n > 0 {
		s.end = max(s.end, s.queue[n-1].Time+s.length(s.queue[n-1]))
	}
	s.mu.Unlock()
	s.changed()
}

// length returns how long f is shown.
func (s *screen) length(f *video.Frame) time.Duration {
	if f.Duration > 0 {
		return f.Duration
	}
	if r := s.track.FrameRate; r > 0 {
		return time.Duration(float64(time.Second) / r)
	}
	return time.Second / 25
}

func (s *screen) add(frames []*video.Frame) {
	if len(frames) == 0 {
		return
	}
	s.mu.Lock()
	first := !s.ready
	s.bad, s.lost = 0, 0
	for _, f := range s.halves(frames) {
		end := f.Time + s.length(f)
		s.end = max(s.end, end)
		if end <= s.target && !s.ready {
			if s.spare != nil {
				s.spare.Release()
			}
			s.spare = f
			continue
		}
		if s.spare != nil {
			// Where a file leaves frames out the one before stays on the
			// screen longer than it says.
			if f.Time > s.target {
				s.queue = append(s.queue, s.spare)
			} else {
				s.spare.Release()
			}
			s.spare = nil
		}
		s.queue = append(s.queue, f)
		s.ready = true
	}
	first = first && s.ready
	s.mu.Unlock()
	if first {
		s.changed()
	}
}

// halves makes two of each interlaced frame. mu is held.
func (s *screen) halves(frames []*video.Frame) []*video.Frame {
	out := make([]*video.Frame, 0, 2*len(frames))
	for _, f := range frames {
		// The container's word counts more than the codec's.
		if t := &s.track; t.DisplayWidth > 0 && t.DisplayHeight > 0 {
			f.RenderWidth, f.RenderHeight = t.DisplayWidth, t.DisplayHeight
		}
		out = append(out, f)
		since := f.Time - s.before
		s.before, s.split = f.Time, f.Interlaced && !s.half
		if !s.split {
			continue
		}
		if f.Duration <= 0 {
			// The rate that a file gives can be that of the halves, so what
			// has passed since the last frame counts more.
			if f.Duration = s.length(f); since >= 30*time.Millisecond && since <= 45*time.Millisecond {
				f.Duration = since
			}
		}
		if g := f.Split(); g != nil {
			out = append(out, g)
		}
	}
	return out
}

// catchUp goes on at a later key frame if decoding is too far behind. t is the
// time of the frame decoded last. work is held.
func (s *screen) catchUp(t time.Duration) {
	now, runs, _ := s.clock.read()
	if !runs || t+tooLate > now {
		return
	}
	n := s.lane.skip(now)
	if n == 0 {
		return
	}
	if s.dec.Reset() != nil {
		s.replace()
	}
	s.mu.Lock()
	s.skipped += int64(n)
	s.mu.Unlock()
}

// frame returns the frame for the moment, with a reference for the caller.
func (s *screen) frame() *video.Frame {
	now, runs, _ := s.clock.read()
	s.mu.Lock()
	defer s.mu.Unlock()
	moved := false
	if s.fresh && len(s.queue) > 0 {
		s.take()
		s.fresh, moved = false, true
	}
	for runs && len(s.queue) > 0 {
		// The display asks at about the same point of each frame, give or
		// take a little. Were that point just where one frame ends, some
		// would be shown twice and others never. So go one frame on a
		// little early, but pass a frame by only when it is surely over.
		slack := min(s.length(s.queue[0])/4, 4*time.Millisecond)
		if moved {
			slack = -slack
		}
		if s.queue[0].Time > now+slack {
			break
		}
		if moved {
			s.shown--
			s.dropped++
		}
		s.take()
		moved = true
	}
	if moved {
		s.poke()
	}
	if s.cur == nil {
		return nil
	}
	s.cur.Retain()
	return s.cur
}

// take makes the first frame that waits the current one. mu is held.
func (s *screen) take() {
	if s.cur != nil {
		s.cur.Release()
	}
	s.cur = s.queue[0]
	s.queue = s.queue[:copy(s.queue, s.queue[1:])]
	s.shown++
}

// again is how soon to look for a frame that isn't decoded yet.
const again = 10 * time.Millisecond

// next returns when to ask for a frame again, or false if none comes by itself.
func (s *screen) next() (time.Duration, bool) {
	now, runs, speed := s.clock.read()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.fresh && len(s.queue) > 0:
		return 0, true
	case !runs, s.eof && len(s.queue) == 0:
		return 0, false
	case len(s.queue) == 0:
		return again, true
	}
	return max(time.Duration(float64(s.queue[0].Time-now)/speed), 0), true
}

// advance moves on by one frame and returns its time.
func (s *screen) advance() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) == 0 {
		return 0, false
	}
	s.take()
	s.fresh = false
	s.poke()
	return s.cur.Time, true
}

// limit is the clock's: without sound, time stands still while the file is
// read too slowly.
func (s *screen) limit() (time.Duration, bool) {
	if !s.lane.starved() {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.end + tooLate/2, !s.eof
}

func (s *screen) isReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}

// over returns when the picture ends, once that is known.
func (s *screen) over() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.end, s.eof
}
