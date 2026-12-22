package sound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// PlayOptions configures Play. The zero value is the defaults.
type PlayOptions struct {
	Options

	// Paused makes the Player start paused, for example to set the volume
	// before anything is heard, or to load a file that the user starts
	// later. It reads the source only after the first Resume.
	Paused bool

	// OnEnd, if not nil, is called each time the source has ended and
	// its last sample was heard (err is nil), or when playing failed.
	// It runs on the Player's own goroutine, without a lock: it may call
	// every method of the Player. Close does not call it, and does not
	// wait for one that runs.
	OnEnd func(err error)
}

// Player plays a Source. It reads the source from its own goroutine, a
// little ahead of what is heard. All methods are safe to call from any
// goroutine.
//
// A Player that reached the end stays open: SeekFrame plays from there again.
// Close it when it is no longer needed.
type Player struct {
	s     *Stream
	src   audio.Source
	onEnd func(error)

	srcMu sync.Mutex // held while the source is used

	mu     sync.Mutex
	intr   chan struct{} // closed and replaced when the queue is dropped
	change chan struct{} // closed and replaced when ended or closed change
	base   int64         // position of the source ...
	mark   int64         // ... when the Stream was at this one
	ended  bool
	endErr error
	closed bool
}

// Play opens an output and plays src on it. ctx only bounds the opening.
// The Player uses src from its goroutine until Close; for a seek or
// another change to it in between use SeekFrame or Do. An error of src that
// matches audio.ErrDamaged is passed over.
//
// Errors are those of Open.
func Play(ctx context.Context, src audio.Source, opt *PlayOptions) (*Player, error) {
	return playWith(ctx, src, opt, openSystem)
}

func playWith(ctx context.Context, src audio.Source, opt *PlayOptions, open openFunc) (*Player, error) {
	if opt == nil {
		opt = &PlayOptions{}
	}
	s, err := openWith(ctx, src.Format(), &opt.Options, open)
	if err != nil {
		return nil, err
	}
	s.paused = opt.Paused
	p := &Player{s: s, src: src, onEnd: opt.OnEnd, intr: make(chan struct{}), change: make(chan struct{})}
	go p.loop()
	return p, nil
}

const maxEmptyReads = 100

// loop reads and writes until the Player is closed.
func (p *Player) loop() {
	// 20 ms at a time.
	buf := make([]float32, max(1, p.s.cfg.rate/50)*p.s.cfg.chans)
	if p.s.waitResumed() != nil {
		return
	}
	empty := 0 // reads in a row that gave nothing, not even an error
	for {
		n, intr, err := p.read(buf)
		if n > 0 || err != nil {
			empty = 0
		} else if empty++; empty == maxEmptyReads {
			empty = 0
			err = fmt.Errorf("sound: reading the source: %w", io.ErrNoProgress)
		}
		if errors.Is(err, ErrClosed) {
			return
		}
		if err == nil {
			_, err = p.s.write(buf[:n], intr)
			if err == nil || errors.Is(err, errStopped) {
				continue
			}
			if errors.Is(err, ErrClosed) {
				return
			}
			if !p.end(intr, err) {
				return
			}
			continue
		}
		if errors.Is(err, audio.ErrDamaged) {
			continue
		}
		// The end, or an error after which the source gives no more:
		// what came before it is still heard.
		if e := p.s.drain(intr); errors.Is(e, errStopped) {
			continue
		} else if errors.Is(e, ErrClosed) {
			return
		} else if e != nil {
			err = e
		}
		if err == io.EOF {
			err = nil
		}
		if !p.end(intr, err) {
			return
		}
	}
}

// read reads from the source. intr belongs to the samples: it is closed
// when they are out of date.
func (p *Player) read(buf []float32) (n int, intr <-chan struct{}, err error) {
	p.srcMu.Lock()
	defer p.srcMu.Unlock()
	p.mu.Lock()
	intr = p.intr
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return 0, intr, ErrClosed
	}
	n, err = p.src.ReadFloat32(buf)
	if n > 0 {
		err = nil // a source that breaks the rule gives its error again
	}
	n = min(n, len(buf)) / p.s.cfg.chans * p.s.cfg.chans
	return max(n, 0), intr, err
}

// end records the end and waits until the queue is dropped (true) or the
// Player closed (false).
func (p *Player) end(intr <-chan struct{}, err error) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	select {
	case <-intr: // a Do came first
		p.mu.Unlock()
		return true
	default:
	}
	p.ended, p.endErr = true, err
	p.changed()
	p.mu.Unlock()
	if p.onEnd != nil {
		p.onEnd(err)
	}
	select {
	case <-intr:
		return true
	case <-p.s.closed:
		return false
	}
}

// changed wakes the Waits. p.mu is held.
func (p *Player) changed() {
	close(p.change)
	p.change = make(chan struct{})
}

// Do runs f while the Player does not use the source, then drops the
// sound that is queued and goes on with what the source gives now. Use
// it to seek a decoder that is behind filters:
//
//	p.Do(func() error {
//		if err := dec.SeekFrame(n); err != nil {
//			return err
//		}
//		tempo.Reset() // the last filter, which resets those before it
//		return nil
//	})
//
// If f returns an error, Do returns it, drops nothing and goes on.
// Afterwards Position counts from 0 again. Do first waits for a read of
// the source that is under way. f must not call methods of the Player.
func (p *Player) Do(f func() error) error { return p.do(f, 0) }

func (p *Player) do(f func() error, pos int64) error {
	p.srcMu.Lock()
	defer p.srcMu.Unlock()
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if err := f(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrClosed
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if p.s.err != nil {
		return p.s.err // it stays at its end
	}
	// First the channel, then the flush: see Stream.queue.
	close(p.intr)
	p.intr = make(chan struct{})
	if err := p.s.flush(); err != nil {
		return err
	}
	p.base, p.mark = pos, p.s.position()
	if p.ended {
		p.ended, p.endErr = false, nil
		p.changed()
	}
	return nil
}

// SeekFrame moves to a frame of the source, which must be an audio.Decoder;
// otherwise, and when its input cannot seek, the error matches
// audio.ErrNotSeekable and the sound goes on. A Player that is paused
// stays so.
func (p *Player) SeekFrame(frame int64) error {
	d, ok := p.src.(audio.Decoder)
	if !ok {
		return fmt.Errorf("sound: the source is not a decoder: %w", audio.ErrNotSeekable)
	}
	return p.do(func() error { return d.SeekFrame(frame) }, frame)
}

// Position returns the frame of the source that is heard now. After SeekFrame
// it counts from the frame given there, after Do from 0. Behind a
// filter that changes the speed these are frames of the filter's output.
// Turn it into a time with media.ToDuration.
func (p *Player) Position() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.base + p.s.Position() - p.mark
}

// SetDevice moves the sound to another device, as Stream.SetDevice does.
func (p *Player) SetDevice(ctx context.Context, id string) error { return p.s.SetDevice(ctx, id) }

// Pause stops the sound at once.
func (p *Player) Pause() error { return p.s.Pause() }

// Resume goes on after Pause.
func (p *Player) Resume() error { return p.s.Resume() }

// Paused reports whether the Player is paused.
func (p *Player) Paused() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.paused
}

// SetVolume sets the volume from 0 to 1, as Stream.SetVolume does.
func (p *Player) SetVolume(v float64) { p.s.SetVolume(v) }

// Underruns returns how often the sound had a gap because the source did
// not give samples in time.
func (p *Player) Underruns() int64 { return p.s.Underruns() }

// Wait waits until the source has ended and was heard to its last
// sample, and returns nil, or the error that ended the playing. It
// returns at once if that has happened and no SeekFrame or Do came after it.
// If the Player is closed the error is ErrClosed; if ctx ends first it
// wraps ctx.Err() and the sound plays on.
func (p *Player) Wait(ctx context.Context) error {
	for {
		p.mu.Lock()
		closed, ended, err, change := p.closed, p.ended, p.endErr, p.change
		p.mu.Unlock()
		switch {
		case ended:
			return err
		case closed:
			return ErrClosed
		}
		select {
		case <-change:
		case <-ctx.Done():
			return fmt.Errorf("sound: waiting for the end: %w", ctx.Err())
		}
	}
}

// Close stops the sound at once and frees the output. When it returns the
// source is not used any more, so it first waits for a read of the source
// that is under way. It does not close the source's file. Further calls
// return nil.
func (p *Player) Close() error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.changed()
	}
	p.mu.Unlock()
	p.s.Close()
	p.srcMu.Lock()
	defer p.srcMu.Unlock()
	return nil
}
