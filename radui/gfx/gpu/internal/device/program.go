package device

import (
	"fmt"
	"image"
	"sync"
	"time"
)

// Language is what a [Device] takes the programs of apps in. They come from
// package shade, which says what a program finds where.
type Language uint8

const (
	NoPrograms Language = iota
	SPIRV
	HLSL
	MetalText
)

// Program draws all pixels of a target. An app has written it, and the driver
// makes it while the app runs. Its methods can be called from any goroutine.
type Program interface {
	// Done returns a channel that is closed when the driver has made the
	// program, or can't.
	Done() <-chan struct{}
	// Err returns why the program can't be used, once Done is closed.
	Err() error
	// Took returns how long the card took for a [Run], the last that was
	// timed, and how many pixels that one had. It is 0 and 0 at first.
	Took() (d time.Duration, pixels int)
	// Free gives the memory back once the frames that use the program are
	// done. It can't be used in new ones.
	Free()
}

// Run draws a target with a [Program]. What the target held is gone.
type Run struct {
	Program  Program
	Target   Texture // in the format that the program was made for
	Textures []Texture
	Repeat   uint32 // bit i: textures[i] goes on from the other side beyond its edges
	Block    int    // where the program's numbers begin in the paints, in bytes: see [Frame.Block]
	Size     int    // in bytes
}

// The most that a Run can have. All cards allow so much.
const (
	MaxTextures = 16
	MaxBlock    = 16 << 10
	blockAlign  = 256
)

// Block adds the numbers of a program to the paints and returns where they
// begin.
func (f *Frame) Block(words []uint32) int {
	if over := f.Paints.Len() % blockAlign; over != 0 {
		f.Paints.Append(blockAlign - over)
	}
	return 4 * Add(&f.Paints, words...)
}

// Run adds a run.
func (f *Frame) Run(r Run) { f.Ops = append(f.Ops, Op{Run: &r}) }

// Check finds the mistakes in a run, of a frame with so many bytes of paints.
// Look is as for [Frame.Check], and known reports whether the program is the
// device's and can be used for a format.
func (r *Run) Check(look func(Texture) (target bool, err error), known func(Program, Format) bool, paints int) error {
	target, err := look(r.Target)
	if err != nil {
		return err
	}
	if !target {
		return fmt.Errorf("device: a program draws on a texture that is no target")
	}
	if !known(r.Program, r.Target.Format()) {
		return fmt.Errorf("device: a program that is missing, not ready, freed, another device's or for another format")
	}
	if len(r.Textures) > MaxTextures || r.Size <= 0 || r.Size > MaxBlock || r.Size%16 != 0 || r.Block < 0 || r.Block%blockAlign != 0 || r.Block > paints-r.Size {
		return fmt.Errorf("device: a program with %d textures and %d bytes at %d", len(r.Textures), r.Size, r.Block)
	}
	for _, t := range r.Textures {
		if _, err := look(t); err != nil {
			return err
		}
		if t == r.Target {
			return fmt.Errorf("device: a program reads its own target")
		}
	}
	return nil
}

// Making is the part of a [Program] that all devices have in common.
type Making struct {
	done chan struct{}
	err  error

	mu     sync.Mutex
	took   time.Duration
	pixels int
	timing int // the pixels of the run that is being timed, or 0
	began  time.Time
}

func NewMaking() Making { return Making{done: make(chan struct{})} }

func (m *Making) Done() <-chan struct{} { return m.done }

func (m *Making) Err() error {
	if !m.Made() {
		return nil
	}
	return m.err
}

// Made reports whether Done is closed.
func (m *Making) Made() bool {
	select {
	case <-m.done:
		return true
	default:
		return false
	}
}

// Finish closes Done. It is called once.
func (m *Making) Finish(err error) {
	m.err = err
	close(m.done)
}

func (m *Making) Took() (time.Duration, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.took, m.pixels
}

// often enough to follow what an effect does, and seldom enough to cost
// nothing.
const timingPause = 100 * time.Millisecond

// Begin reports whether a run of the size is to be timed. If so, Timed is
// called later.
func (m *Making) Begin(size image.Point) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.timing != 0 || m.took != 0 && time.Since(m.began) < timingPause {
		return false
	}
	m.timing, m.began = size.X*size.Y, time.Now()
	return true
}

// Timed notes how long the run took. Zero says that this isn't known.
func (m *Making) Timed(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 {
		m.took, m.pixels = d, m.timing
	}
	m.timing = 0
}

// Ticks returns how long a run took by a clock of the card's, a tick of which
// has so many nanoseconds. What is over within a tick took one, since zero would
// say that nobody knows; and so does zero for a time that can't be.
func Ticks(n uint64, tick float64) time.Duration {
	t := float64(max(n, 1)) * tick
	if t > float64(time.Minute) {
		return 0
	}
	return max(time.Duration(t), 1)
}

// SetTook is for a program that another process has timed.
func (m *Making) SetTook(d time.Duration, pixels int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.took, m.pixels = d, pixels
}
