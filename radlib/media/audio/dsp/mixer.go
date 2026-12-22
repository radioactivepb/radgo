package dsp

import (
	"errors"
	"fmt"
	"io"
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
// Read a Mixer from one goroutine at a time. Add and Finish, and all
// methods of Input, are safe to call from any goroutine meanwhile. They
// do not wait for a read.
type Mixer struct {
	f audio.Format

	mu       sync.Mutex
	inputs   []*Input // as Add left them; the reader takes out what ended
	finished bool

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
	return &Mixer{f: f}, nil
}

// Input is a source in a Mixer.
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

// Add adds src to the mix with a gain in dB, which works as for
// Gain.SetGain: 0 leaves it as it is. The mixer reads src from the
// goroutine that reads the mixer; do not use it for anything else until
// Input.Done is closed.
//
// The error is ErrFormat if src does not have the sample rate, channels
// and layout of the mixer (a layout of 0 fits all; see Resampler and
// Remix), or ErrFinished.
func (m *Mixer) Add(src audio.Source, gain float64) (*Input, error) {
	f := src.Format()
	if f.SampleRate != m.f.SampleRate || f.Channels != m.f.Channels ||
		f.Layout != m.f.Layout && f.Layout != 0 && m.f.Layout != 0 {
		return nil, fmt.Errorf("%w: input with %d Hz, %d channels, layout %#x; the mixer has %d Hz, %d channels, layout %#x",
			ErrFormat, f.SampleRate, f.Channels, uint32(f.Layout), m.f.SampleRate, m.f.Channels, uint32(m.f.Layout))
	}
	p := &Input{
		mix:  m,
		in:   newInput(src, f.Channels),
		buf:  make([]float32, block*f.Channels),
		done: make(chan struct{}),
	}
	p.level.init(gain, f.SampleRate)
	m.mu.Lock()
	defer m.mu.Unlock()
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

// Reset drops the few samples that the mixer may hold of its inputs. Call
// it after sources of inputs were moved. Inputs that ended stay out, and a
// finished mixer stays finished. Like a read it belongs to the goroutine
// that reads.
func (m *Mixer) Reset() {
	m.mu.Lock()
	m.run = append(m.run[:0], m.inputs...)
	m.mu.Unlock()
	for _, p := range m.run {
		p.in.reset()
		p.level.reset()
		p.start, p.end, p.taken = 0, 0, 0
	}
	clear(m.run)
}

// SetGain sets the gain of the input in dB, as Gain.SetGain does.
func (p *Input) SetGain(db float64) { p.level.set(db) }

// Gain returns the gain in dB that was set last.
func (p *Input) Gain() float64 { return p.level.get() }

// Remove takes the input out of the mix, with a fade of 20 ms. The mixer
// may still read the source until Done is closed.
func (p *Input) Remove() { p.remove.Store(true) }

// Done returns a channel that is closed when the input has left the mix
// and the mixer will not read its source again. That happens during a
// read of the mixer, never without one.
func (p *Input) Done() <-chan struct{} { return p.done }

// Err returns nil while the input plays. After that it returns io.EOF if
// the source ended, ErrRemoved after Remove, or the error of the source.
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

// ReadFloat32 implements audio.Source.
func (m *Mixer) ReadFloat32(dst []float32) (int, error) {
	ch := m.f.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	if m.eof {
		return 0, io.EOF
	}
	m.mu.Lock()
	m.run = append(m.run[:0], m.inputs...)
	finished := m.finished
	m.mu.Unlock()
	defer func() { clear(m.run) }() // keeps no source alive

	// Every input gets a full buffer, or its damage or its end in sight.
	n := min(len(dst)/ch, block)
	live := 0
	for _, p := range m.run {
		if p.fill(n) {
			m.run[live] = p
			live++
		} else {
			m.drop(p)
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

// drop takes an input that is over out of the list.
func (m *Mixer) drop(p *Input) {
	m.mu.Lock()
	for i, q := range m.inputs {
		if p == q {
			n := copy(m.inputs[i:], m.inputs[i+1:])
			m.inputs[i+n] = nil
			m.inputs = m.inputs[:i+n]
			break
		}
	}
	m.mu.Unlock()
	close(p.done)
}

// fill reads until n frames wait, or as many as there are before a damage
// or the end. It returns false when the input is over.
func (p *Input) fill(n int) bool {
	ch := p.in.ch
	if !p.fading && p.remove.Load() {
		p.fading = true
		if p.taken > 0 && !p.level.silent() {
			p.left = p.level.steps
		}
	}
	if p.fading {
		if p.left == 0 {
			p.err = ErrRemoved
			return false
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
		p.err = p.in.end
		return false
	}
	return true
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
