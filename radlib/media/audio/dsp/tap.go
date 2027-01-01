package dsp

import (
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// MaxTapHistory is the longest History of a Tap.
const MaxTapHistory = 30 * time.Second

// TapOptions are the options of NewTap. A nil *TapOptions means the zero
// value.
type TapOptions struct {
	// History is how much sound the Tap keeps. It must cover how far the
	// reading runs ahead of what is heard, which is the latency of the
	// output and of the device (a few seconds for some wireless
	// speakers), plus the longest window that is asked for. Zero means
	// 1 second, and more than MaxTapHistory counts as that. About 0.4 MB
	// for each second of 48 kHz stereo.
	History time.Duration
}

// Tap is an audio.Source that passes the samples of another on unchanged
// and keeps the latest of them, so that a level meter or a visualizer can
// look at the sound that is heard now.
//
// What is read from a source is heard a little later. So the Tap counts
// the frames that go through it, and Window gives those before a given
// one. Put the Tap last in the chain, give it to sound.Play of sys/sound,
// and ask for the window before Player.Position:
//
//	n := tap.Window(buf, player.Position())
//
// Both count from 0 at the start, and again from 0 after Player.Do if it
// calls Reset of the Tap, as it must after a seek.
//
// Make a Tap with NewTap. Use it from one goroutine at a time, except for
// Window and Frames, which are safe to call from any.
type Tap struct {
	in input
	f  audio.Format

	mu    sync.Mutex
	ring  []float32
	size  int64 // of ring, in frames
	count int64 // frames that went through
}

// NewTap returns a Tap that reads src. The errors are ErrFormat and
// ErrTooLarge.
func NewTap(src audio.Source, opt *TapOptions) (*Tap, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	history := time.Second
	if opt != nil && opt.History > 0 {
		history = min(opt.History, MaxTapHistory)
	}
	size := max(int(history.Seconds()*float64(f.SampleRate)), 1)
	if err := checkSize(size, f.Channels); err != nil {
		return nil, err
	}
	return &Tap{
		in:   newInput(src, f.Channels),
		f:    f,
		ring: make([]float32, size*f.Channels),
		size: int64(size),
	}, nil
}

// Format returns the format of the source.
func (t *Tap) Format() audio.Format { return t.f }

// Frames returns how many frames went through since the start or the last
// Reset. It is safe to call from any goroutine.
func (t *Tap) Frames() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.count
}

// Window fills dst with the interleaved frames that end just before the
// frame end, so that the last of dst is the newest of them: with end from
// Player.Position, the sound that has just been heard. Frames that the Tap
// does not have, from before the start, not read yet, or older than its
// History, are silence. It returns how many frames it had.
//
// len(dst) should be a multiple of the channel count; what is left over is
// silence too. Window is safe to call from any goroutine.
func (t *Tap) Window(dst []float32, end int64) int {
	clear(dst)
	ch := int64(t.in.ch)
	want := int64(len(dst)) / ch
	dst = dst[:want*ch]
	t.mu.Lock()
	defer t.mu.Unlock()
	start := end - want
	from := max(start, t.count-t.size, 0)
	to := min(end, t.count)
	if from >= to {
		return 0
	}
	for at := from; at < to; {
		i := at % t.size
		n := min(to-at, t.size-i)
		copy(dst[(at-start)*ch:], t.ring[i*ch:(i+n)*ch])
		at += n
	}
	return int(to - from)
}

// Reset forgets all samples and errors, counts from 0 again, and calls
// Reset of the source if it has that method.
func (t *Tap) Reset() {
	t.in.reset()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.count = 0
}

// ReadFloat32 implements audio.Source.
func (t *Tap) ReadFloat32(dst []float32) (int, error) {
	n, err := t.in.pass(dst)
	if n > 0 {
		t.keep(dst[:n])
	}
	return n, err
}

func (t *Tap) keep(s []float32) {
	ch := int64(t.in.ch)
	t.mu.Lock()
	defer t.mu.Unlock()
	n := int64(len(s)) / ch
	if n > t.size { // only the newest fit
		s = s[(n-t.size)*ch:]
		t.count += n - t.size
		n = t.size
	}
	i := t.count % t.size
	k := copy(t.ring[i*ch:], s)
	copy(t.ring, s[k:])
	t.count += n
}
