package dsp

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Errors of a Mixer and its inputs.
var (
	// ErrFinished is returned by Mixer.Add after Mixer.Finish.
	ErrFinished = errors.New("dsp: mixer is finished")
	// ErrRemoved is what Input.Err returns after Input.Remove.
	ErrRemoved = errors.New("dsp: input was removed")
	// ErrClosed is returned by Mixer.ReadFloat32 and Mixer.Add after
	// Mixer.Close, and by Input.Err for the inputs that Close took out.
	ErrClosed = errors.New("dsp: mixer is closed")
)

// Mixer is an audio.Source that adds up any number of others, its inputs,
// which come and go while it is read.
//
// An input starts with the next read after Add, and leaves the mix at its
// end. While there is no input, the mixer gives silence, without end, so
// that it can stay connected to a sound device. Call Finish when no more
// inputs will come: the mixer then ends with io.EOF after its last one.
// Without Finish a loop that reads until io.EOF never stops.
//
// The mixer adds and does not scale, so an input sounds the same however
// many others there are, and the sum can go over full scale: two inputs
// at full scale give up to 2. Put a Gain behind the mixer, whose limiter
// takes care of that, or lower the gains of the inputs (-6 dB for each
// doubling of their number is always enough).
//
// An input that fails is removed like one that ends, and the others play
// on; Input.Err has the error. Damage in an input (audio.ErrDamaged) is
// returned by the mixer at the right place.
//
// A read waits for every input, so an input that blocks holds up all.
//
// An input begins at the start of a read and the reads are as long as the
// caller makes them. So adding the next track when Input.Done of the last
// one closes leaves a gap between them: it is good for effects and for a
// crossfade, not for an album that plays through.
//
// Inputs come and go while the mixer is read. When nothing reads it, such
// as behind a sound.Player that is paused or closed, an input that is
// heard cannot fade out, so it stays until the reads go on; see
// Input.Remove. Close releases all inputs in any case.
//
// Make a Mixer with NewMixer; a zero Mixer only returns errors. Read it
// from one goroutine at a time. Add, Finish and Close, and all methods of
// Input, are safe to call from any goroutine meanwhile. Of these only
// Close waits for a read.
type Mixer struct {
	f audio.Format

	mu       sync.Mutex
	inputs   []*Input // those in the mix or waiting to start
	finished bool
	closed   bool
	// reading says that a read is under way. Until it ends, only the
	// reader uses what is in the inputs, and only it takes them out.
	reading bool
	idle    sync.Cond // reading became false

	// Only for the reader.
	run []*Input // copy of inputs for this read
	eof bool
}

// NewMixer returns a Mixer without inputs that gives, and wants from its
// inputs, samples of format f. SampleRate, Channels and Layout count; a
// Layout of 0 takes inputs with any layout. BitsPerSample and Float are
// only passed on by Format. The errors are ErrFormat and ErrTooLarge.
func NewMixer(f audio.Format) (*Mixer, error) {
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if err := checkSize(block, f.Channels); err != nil {
		return nil, err
	}
	m := &Mixer{f: f}
	m.idle.L = &m.mu
	return m, nil
}

// InputOptions are the options of Mixer.Add. A nil *InputOptions means the
// zero value.
type InputOptions struct {
	// Gain is the gain at the start in dB, as for Gain.SetGain. Zero
	// leaves the volume as it is.
	Gain float64
}

// Input is a source in a Mixer. Mixer.Add makes it. All its methods are
// safe to call from any goroutine.
type Input struct {
	mix   *Mixer
	in    input
	level level
	buf   []float32
	start int // the samples of buf that wait are start to end
	end   int
	taken int64 // frames given to the mix

	remove atomic.Bool
	fading bool // remove was seen
	left   int  // frames of the fade out

	done chan struct{}
	err  error // valid once done is closed
}

// Add adds src to the mix. Nil options mean 0 dB. The mixer reads src from
// the goroutine that reads the mixer; do not use it for anything else
// until Input.Done is closed.
//
// The error is ErrFormat if src does not have the sample rate, channels
// and layout of the mixer (a layout of 0 fits all; see Resampler and
// Remix), ErrFinished after Finish, or ErrClosed after Close.
func (m *Mixer) Add(src audio.Source, opt *InputOptions) (*Input, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if f.SampleRate != m.f.SampleRate || f.Channels != m.f.Channels ||
		f.Layout != m.f.Layout && f.Layout != 0 && m.f.Layout != 0 {
		return nil, fmt.Errorf("%w: input with %d Hz, %d channels, layout %#x; the mixer has %d Hz, %d channels, layout %#x",
			ErrFormat, f.SampleRate, f.Channels, uint32(f.Layout), m.f.SampleRate, m.f.Channels, uint32(m.f.Layout))
	}
	var o InputOptions
	if opt != nil {
		o = *opt
	}
	p := &Input{
		mix:  m,
		in:   newInput(src, f.Channels),
		buf:  make([]float32, block*f.Channels),
		done: make(chan struct{}),
	}
	p.level.init(o.Gain, f.SampleRate)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	if m.finished {
		return nil, ErrFinished
	}
	m.inputs = append(m.inputs, p)
	return p, nil
}

// Finish says that no more inputs will be added. The mixer returns io.EOF
// once those it has have ended.
func (m *Mixer) Finish() {
	m.mu.Lock()
	m.finished = true
	m.mu.Unlock()
}

// Close takes all inputs out of the mix at once, without a fade, so every
// Input.Done is closed when it returns and no source is used any more. It
// first waits for a read that is under way, so do not call it from the
// ReadFloat32 of an input. The sources are not closed. Reads after it
// return ErrClosed. Further calls do nothing. The error is always nil.
func (m *Mixer) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for m.reading {
		m.idle.Wait()
	}
	for _, p := range m.inputs {
		p.finish(ErrClosed)
	}
	m.inputs = nil
	return nil
}

// Reset drops the few samples that the mixer may hold of its inputs. Call
// it after sources of inputs were moved. Unlike the Reset of a filter with
// one source it does not call Reset of the inputs, because it cannot know
// which of them were moved: call that of their last filters yourself.
//
// Inputs that ended stay out, those that are fading out after Remove
// leave, and a finished mixer stays finished. Like a read, Reset belongs
// to the goroutine that reads.
func (m *Mixer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.inputs {
		p.in.forget()
		p.level.reset()
		p.start, p.end, p.taken = 0, 0, 0
	}
	m.sweep()
}

// SetGain sets the gain of the input in dB, as Gain.SetGain does.
func (p *Input) SetGain(db float64) { p.level.set(db) }

// Gain returns the gain in dB that was set last.
func (p *Input) Gain() float64 { return p.level.get() }

// Remove takes the input out of the mix. If it is heard, that is with a
// fade of 20 ms in the next reads of the mixer, and the mixer still reads
// the source until Done is closed. If it is not, because it has not
// started or its gain is math.Inf(-1), it leaves at once, or at the end of
// a read that is under way. Remove itself does not wait.
func (p *Input) Remove() {
	p.remove.Store(true)
	p.mix.mu.Lock()
	defer p.mix.mu.Unlock()
	if !p.mix.reading { // else the end of the read does it
		p.mix.sweep()
	}
}

// Done returns a channel that is closed when the input has left the mix
// and the mixer will not read its source again.
//
// An input that is heard leaves only in a read of the mixer. While nothing
// reads it, as when a sound.Player is paused, waiting for Done after
// Remove takes until the reads go on, and forever when the player is
// closed. Wait for something else besides Done, or call Mixer.Close when
// the mixer is not needed any more.
func (p *Input) Done() <-chan struct{} { return p.done }

// Err returns nil while the input plays. After that it returns io.EOF if
// the source ended, ErrRemoved after Remove, ErrClosed after Mixer.Close,
// or the error of the source.
func (p *Input) Err() error {
	select {
	case <-p.done:
		return p.err
	default:
		return nil
	}
}

// Format returns the format given to NewMixer.
func (m *Mixer) Format() audio.Format { return m.f }

// ReadFloat32 implements audio.Source. After Close the error is ErrClosed.
func (m *Mixer) ReadFloat32(dst []float32) (int, error) {
	ch := m.f.Channels
	if ch < 1 {
		return 0, ErrFormat // a zero Mixer
	}
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	m.mu.Lock()
	if m.closed || m.eof {
		defer m.mu.Unlock()
		if m.closed {
			return 0, ErrClosed
		}
		return 0, io.EOF
	}
	m.reading = true
	m.run = append(m.run[:0], m.inputs...)
	finished := m.finished
	m.mu.Unlock()
	defer m.readDone()

	// Every input gets a full buffer, or its damage or its end in sight.
	n := min(len(dst)/ch, block)
	live := 0
	for _, p := range m.run {
		if err := p.fill(n); err != nil {
			m.drop(p, err)
		} else {
			m.run[live] = p
			live++
		}
	}
	clear(m.run[live:])
	m.run = m.run[:live]
	for _, p := range m.run {
		if err := p.in.due(p.taken); err != nil {
			return 0, err
		}
	}
	if live == 0 && finished {
		m.eof = true
		return 0, io.EOF
	}
	longest := 0
	for _, p := range m.run {
		if len(p.in.marks) > 0 { // stop at the damage
			n = min(n, (p.end-p.start)/ch)
		}
		longest = max(longest, p.waiting())
	}
	if finished { // stop at the end of the last input
		n = min(n, longest)
	}

	dst = dst[:n*ch]
	clear(dst)
	for _, p := range m.run {
		p.add(dst)
	}
	for i, v := range dst {
		dst[i] = max(-maxSample, min(maxSample, v))
	}
	return n * ch, nil
}

// readDone ends a read.
func (m *Mixer) readDone() {
	clear(m.run) // keeps no source alive
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reading = false
	// A Remove during the read left its input to this place. Without it
	// an input would stay when no other read comes.
	m.sweep()
	m.idle.Broadcast()
}

// sweep takes out the inputs that were removed and are not heard. mu is
// held and no read is under way.
func (m *Mixer) sweep() {
	m.inputs = slices.DeleteFunc(m.inputs, func(p *Input) bool {
		if !p.remove.Load() || p.heard() {
			return false
		}
		p.finish(ErrRemoved)
		return true
	})
}

// drop takes out an input that is over, during a read.
func (m *Mixer) drop(p *Input, why error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.Index(m.inputs, p)
	m.inputs = slices.Delete(m.inputs, i, i+1)
	p.finish(why)
}

// finish tells the world that the input is out.
func (p *Input) finish(why error) {
	p.err = why
	close(p.done)
}

// heard says whether the mix would click if the input were gone from the
// next read on.
func (p *Input) heard() bool {
	return p.taken > 0 && !p.level.silent() && !(p.fading && p.left == 0)
}

// fill reads until n frames wait, or as many as there are before a damage
// or the end. An error says that the input is over, and why.
func (p *Input) fill(n int) error {
	ch := p.in.ch
	if !p.fading && p.remove.Load() {
		if p.heard() {
			p.left = p.level.steps
		}
		p.fading = true
	}
	if p.fading {
		if p.left == 0 {
			return ErrRemoved
		}
		n = min(n, p.left)
	}
	if p.start == p.end {
		p.start, p.end = 0, 0
	}
	for p.end-p.start < n*ch && p.in.end == nil && len(p.in.marks) == 0 {
		if p.start+n*ch > len(p.buf) {
			p.end = copy(p.buf, p.buf[p.start:p.end])
			p.start = 0
		}
		p.end += p.in.read(p.buf[p.end:p.start+n*ch]) * ch
	}
	if p.start == p.end && p.in.end != nil && len(p.in.marks) == 0 {
		return p.in.end
	}
	return nil
}

// waiting returns how many frames add can give.
func (p *Input) waiting() int {
	n := (p.end - p.start) / p.in.ch
	if p.fading {
		n = min(n, p.left)
	}
	return n
}

// add adds the next samples to dst, fewer if the input ends or fades out
// before.
func (p *Input) add(dst []float32) {
	ch := p.in.ch
	n := min(len(dst), p.waiting()*ch)
	s := p.buf[p.start : p.start+n]
	p.level.apply(s, ch)
	if p.fading {
		for i := range s {
			s[i] *= float32(p.left-i/ch) / float32(p.level.steps)
		}
		p.left -= n / ch
	}
	for i, v := range s {
		dst[i] += v
	}
	p.start += n
	p.taken += int64(n / ch)
}
