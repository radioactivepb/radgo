package player

import (
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
)

// SetNext has another Player go on when this one reaches its end, without a gap
// in the sound: for the songs of an album, or a film in several files. nil
// takes that back.
//
//	a.SetNext(b)
//	a.Watch(func() {
//		if a.State() == player.Ended {
//			// b plays. Close a, open what comes after b, and give it to b.
//		}
//	})
//
// next is paused, and starts where it stands. It takes over volume,
// muting, speed and device, now and when they change. The sound of next is read
// a little before it is heard, so call SetNext a second or more before the end.
// Until it is its turn, whatever else is done with next, such as Play, Seek or
// Close, takes it out again; and it isn't its turn while this Player loops.
//
// If one of the two has no sound or can't play it, or if next can't seek, next
// is started when this one has ended, which leaves a small gap.
func (p *Player) SetNext(next *Player) error {
	if next != nil {
		linking.Lock()
		for b := next; b != nil; b = b.follower() {
			if b == p {
				linking.Unlock()
				return errors.New("player: a Player can't come after itself")
			}
		}
		linking.Unlock()
		if next.State() == Ended {
			next.Seek(0)
		}
		next.leave()
	}
	linking.Lock()
	p.mu.Lock()
	old, closed := p.next, p.closed
	speed, volume, muted, device := p.speed, p.volume, p.muted, p.device
	p.mu.Unlock()
	if old != nil {
		p.unlink(old)
	}
	// Another goroutine may have done the same the other way around.
	for b := next; b != nil; b = b.follower() {
		closed = closed || b == p
	}
	if next == nil || closed {
		linking.Unlock()
		if closed {
			return ErrClosed
		}
		return nil
	}
	next.mu.Lock()
	closed = next.closed
	if !closed {
		next.prev = p
		next.device, next.muted = device, muted
		next.play, next.vacate = false, true
	}
	next.mu.Unlock()
	if !closed {
		p.mu.Lock()
		p.next = next
		p.mu.Unlock()
	}
	linking.Unlock()
	if closed {
		return ErrClosed
	}
	next.SetVolume(volume)
	next.SetSpeed(speed) // which pokes it
	return nil
}

// linking guards next, prev and entered of all Players. It is taken before mu.
var linking sync.Mutex

// follower returns the next Player, or nil.
func (p *Player) follower() *Player {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next
}

// leave takes p out from behind another Player.
func (p *Player) leave() {
	linking.Lock()
	defer linking.Unlock()
	p.mu.Lock()
	a := p.prev
	p.mu.Unlock()
	if a != nil {
		a.unlink(p)
	}
}

// unlink takes back that b is next. linking is held.
func (p *Player) unlink(b *Player) {
	b.mu.Lock()
	entered := b.entered
	b.prev = nil
	b.mu.Unlock()
	p.mu.Lock()
	p.next = nil
	p.cut = p.cut || entered // some of b's sound waits to be heard
	p.mu.Unlock()
	if entered {
		p.poke()
	}
}

// follow returns the sound that comes after that of p, when p's has been read:
// nil for none, or later if it needs a moment. It runs on the goroutine of the
// output.
func (p *Player) follow() (v *voice, later bool) {
	b := p.follower()
	if b == nil {
		return nil, false
	}
	at := b.clock.now()
	ready := true
	b.mu.Lock()
	s := b.screen
	b.mu.Unlock()
	if s != nil {
		ready = s.isReady()
	}
	linking.Lock()
	defer linking.Unlock()
	if p.follower() != b || p.Loop() {
		return nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.closed, !b.can, b.play, b.voice == nil:
		return nil, false
	case b.seek != nil, b.rebuild, b.vacate, b.entered, !ready:
		return nil, true
	}
	b.entered, b.from = true, at
	return b.voice, false
}

// freed is told that the output of the Player before p has dropped the sound of
// p that it had read.
func (p *Player) freed() {
	p.mu.Lock()
	p.entered = false
	if p.seek == nil {
		p.seek = &seekTo{t: p.from}
	}
	p.mu.Unlock()
	p.poke()
}

// leaveOutput closes the output that p has of its own, for it is to be heard on
// that of another Player. What waited there has to be read again.
func (p *Player) leaveOutput() {
	v := p.voice
	if v == nil || v.own() == nil {
		return
	}
	p.pause()
	v.close()
	v.mu.Lock()
	v.sink, v.err = nil, nil
	v.mu.Unlock()
	if p.can {
		p.reseek()
	}
}

// pass starts the next Player at the end of p, and reports whether there is one.
// joined says that it is heard already.
func (p *Player) pass() (joined, ok bool) {
	linking.Lock()
	defer linking.Unlock()
	b := p.follower()
	if b == nil {
		return false, false
	}
	p.mu.Lock()
	p.next = nil
	v := p.voice
	p.mu.Unlock()
	b.mu.Lock()
	b.prev = nil
	if b.entered && v != nil {
		joined = v.hand()
	}
	b.play = true
	if joined {
		b.entered, b.state = false, Playing
	}
	b.mu.Unlock()
	b.poke()
	b.changed()
	return joined, true
}

// sink is what an output plays: the sound of a Player, and behind it that of
// the next ones, frame by frame.
type sink struct {
	format audio.Format
	out    output // set before anything is read

	mu     sync.Mutex
	parts  []part // the first one is the owner's
	frames int64  // that were read since the output was flushed
	waited int64  // of them, in a row, for a next one that isn't ready
}

type part struct {
	v  *voice
	at int64 // the first frame
}

// maxWait is how long there is silence for a next one that isn't ready.
const maxWait = 5 // seconds

func (s *sink) Format() audio.Format { return s.format }

func (s *sink) ReadFloat32(dst []float32) (int, error) {
	for {
		s.mu.Lock()
		v := s.parts[len(s.parts)-1].v
		s.mu.Unlock()
		n, err := v.stamps.ReadFloat32(dst)
		if err == io.EOF && v.follow != nil {
			next, later := v.follow()
			switch {
			case next != nil:
				if err := next.enter(s); err != nil {
					next.freed()
					return 0, io.EOF
				}
				s.mu.Lock()
				s.parts, s.waited = append(s.parts, part{next, s.frames}), 0
				s.mu.Unlock()
				v.changed()
				continue
			case later && s.waited < maxWait*int64(s.format.SampleRate):
				n = min(len(dst)/s.format.Channels, s.format.SampleRate/100+1) * s.format.Channels
				clear(dst[:n])
				s.waited += int64(n / s.format.Channels)
				err = nil
			}
		}
		if err == nil {
			s.mu.Lock()
			s.frames += int64(n / s.format.Channels)
			s.mu.Unlock()
		}
		return n, err
	}
}

// begin returns the frame at which v begins, and that at which the one behind
// it does, or -1.
func (s *sink) begin(v *voice) (at, next int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.parts {
		if p.v == v {
			if i+1 < len(s.parts) {
				return p.at, s.parts[i+1].at
			}
			return p.at, -1
		}
	}
	return 0, -1
}

func (s *sink) owner() *voice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.parts[0].v
}

// flush runs move, which may be nil, while nothing is read, and drops what is
// queued and all but the owner.
func (s *sink) flush(move func() error) error {
	var rest []part
	err := s.out.Do(func() error {
		if move != nil {
			if err := move(); err != nil {
				return err
			}
		}
		s.mu.Lock()
		rest = slices.Clone(s.parts[1:])
		s.parts = s.parts[:1]
		s.parts[0].at, s.frames, s.waited = 0, 0, 0
		s.mu.Unlock()
		return nil
	})
	free(rest)
	return err
}

func (s *sink) close() {
	s.out.Close()
	s.mu.Lock()
	rest := slices.Clone(s.parts[1:])
	s.parts = s.parts[:1]
	s.mu.Unlock()
	free(rest)
}

func free(ps []part) {
	for _, p := range ps {
		p.v.mu.Lock()
		p.v.sink = nil
		p.v.ended = false
		p.v.mu.Unlock()
		p.v.freed()
	}
}

// onEnd is the output's.
func (s *sink) onEnd(err error) {
	if errors.Is(err, errHalted) {
		return // a seek follows
	}
	s.mu.Lock()
	v := s.parts[0].v
	if err == nil {
		v = s.parts[len(s.parts)-1].v
	}
	s.mu.Unlock()
	v.mu.Lock()
	v.ended = err == nil && v.line.eof.Load() // else a seek came in between
	v.err = err
	v.mu.Unlock()
	v.changed()
}

// enter readies v to be read by the sink of another voice.
func (v *voice) enter(s *sink) error {
	src := v.stamps.Source
	if f := src.Format(); f.Channels != s.format.Channels || f.Layout != s.format.Layout {
		m, err := dsp.NewRemix(src, s.format.Layout, nil)
		if err != nil {
			return err
		}
		if m.Format().Channels != s.format.Channels {
			return dsp.ErrFormat
		}
		src = m
	}
	if src.Format().SampleRate != s.format.SampleRate {
		r, err := dsp.NewResampler(src, s.format.SampleRate, nil)
		if err != nil {
			return err
		}
		src = r
	}
	v.stamps.Source, v.stamps.chans = src, s.format.Channels
	v.mu.Lock()
	v.sink, v.err = s, nil
	v.mu.Unlock()
	return nil
}

// hand gives the output to the voice behind v, if there is one.
func (v *voice) hand() bool {
	v.mu.Lock()
	s := v.sink
	v.mu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	ok := len(s.parts) > 1 && s.parts[0].v == v
	if ok {
		s.parts = slices.Delete(s.parts, 0, 1)
		s.parts[0].v.gaps = s.out.Underruns()
	}
	s.mu.Unlock()
	if ok {
		v.mu.Lock()
		v.sink = nil
		v.mu.Unlock()
	}
	return ok
}

// joint returns how long, by the wall clock, until the voice behind v is heard,
// or false if there is none.
func (v *voice) joint() (time.Duration, bool) {
	v.mu.Lock()
	s := v.sink
	v.mu.Unlock()
	if s == nil {
		return 0, false
	}
	_, next := s.begin(v)
	if next < 0 {
		return 0, false
	}
	return time.Duration(float64(next-s.out.Position()) / float64(s.format.SampleRate) * float64(time.Second)), true
}
