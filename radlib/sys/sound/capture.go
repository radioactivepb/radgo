package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// CaptureOptions configures CaptureProgram. The zero value is the
// defaults.
//
// Experimental: new in 1.4, and not yet used by a program.
type CaptureOptions struct {
	// Name is the name of the capturing program as the user reads it. The
	// silent device that takes the sound shows in the system's mixer as
	// "Captured by Name". Empty means the name of the executable.
	Name string

	// Format is the format wanted; the system converts what the program
	// plays. Of it SampleRate, Channels and Layout count. A SampleRate of
	// 0 means 48000 Hz, Channels of 0 mean two (or those of Layout), and a
	// Layout of 0 is taken as audio.DefaultLayout.
	Format audio.Format
}

// captureHold is how much sound a Capture keeps for a reader that is
// behind.
const captureHold = 2 * time.Second

// Capture is the sound of one program. It is an audio.Source: ReadFloat32
// gives what the program plays, as it plays it. Use one goroutine for
// ReadFloat32; Close and Dropped are safe to call from any goroutine at any
// time.
//
// A reader that falls more than two seconds behind loses the oldest
// sound; Dropped counts it.
//
// Experimental: new in 1.4, and not yet used by a program.
type Capture struct {
	format audio.Format
	buf    *captureBuffer
	stop   func() error
	once   sync.Once
	err    error // of stop
}

// CaptureProgram gives the caller the sound of the process with the ID
// pid, and of the processes that it started. It covers sound that plays
// now and sound that starts later. Other programs play on as before, and
// are not in it.
//
// CaptureProgram succeeds for a program that plays nothing yet. The
// Capture does not end when that program does; close it then. The sound of
// the capturing program is in it too when that is the process pid or was
// started by it; playing what was read would then feed itself.
//
// # Linux
//
// With PulseAudio or PipeWire the sound is taken away from the speakers.
// When the computer has no output left, for example because a headset was
// unplugged, the system sends all programs to where the sound is taken.
// ReadFloat32 gives silence then, until the others have an output again.
//
// Close gives the program its speakers back, and so does the system by
// itself when the capturing program ends in any way, also when it is
// killed. The error matches ErrNoDevice when there is no sound server.
//
// The program is found by the process ID that it tells the sound server,
// as programs that use the PulseAudio or PipeWire libraries do. A program
// in a sandbox of its own, such as a Flatpak, tells an ID from inside the
// sandbox and is not found. With PulseAudio the server must be on this
// computer and able to reach the capturing program's files.
//
// # Windows
//
// Windows 11, and late versions of Windows 10, give a copy of the sound:
// the program is still heard (see Capture.Heard).
//
// # macOS
//
// With macOS 14.2 or later the sound is taken away from the speakers, from
// its first moment on that is not silence. The program gets its speakers
// back from Close, and when the capturing program ends in any way. The
// services that macOS runs for an app belong to it, such as the one that
// plays the sound of Safari and of other apps with web pages in them.
//
// macOS asks the user for permission the first time. CaptureProgram waits
// for the answer, or until ctx ends. After a No the error matches
// fs.ErrPermission, as seen on macOS 15 and 26; should another version not
// tell, the Capture gives silence. The program is heard as before either
// way. The user finds the setting in System Settings, Privacy & Security,
// "Screen & System Audio Recording". An app needs the text that explains
// why it asks, NSAudioCaptureUsageDescription, in its Info.plist (app/pack's
// Plist option); without it there is no question and the answer is No. For
// a program in a terminal the terminal is asked about.
//
// The capture is of two channels; other Formats are made from those.
// Stereo keeps its level on an output with more channels; a program that
// plays on many of them at once can come louder than each was.
//
// Elsewhere, and on an older macOS, the error matches
// errors.ErrUnsupported. ctx is used while setting up only.
//
// Experimental: new in 1.4, and not yet used by a program.
func CaptureProgram(ctx context.Context, pid int, opt *CaptureOptions) (*Capture, error) {
	if opt == nil {
		opt = &CaptureOptions{}
	}
	f := opt.Format
	if f.SampleRate == 0 {
		f.SampleRate = 48000
	}
	if f.Channels == 0 {
		f.Channels = 2
		if f.Layout != 0 {
			f.Channels = f.Layout.Channels()
		}
	}
	c, err := newConfig(f, &Options{Name: opt.Name})
	if err != nil {
		return nil, err
	}
	if pid <= 0 {
		return nil, fmt.Errorf("sound: invalid process ID %d", pid)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sound: capturing a program: %w", err)
	}
	if c.name == "" {
		c.name = programName()
	}
	buf := newCaptureBuffer(c.chans, frames(captureHold, c.rate))
	stop, err := openCapture(ctx, pid, c, buf)
	if err != nil {
		return nil, err
	}
	return &Capture{
		format: audio.Format{SampleRate: c.rate, Channels: c.chans, Layout: c.layout, BitsPerSample: 32, Float: true},
		buf:    buf,
		stop:   stop,
	}, nil
}

// Format describes the samples of ReadFloat32.
func (c *Capture) Format() audio.Format { return c.format }

// ReadFloat32 fills dst with interleaved samples and returns how many it
// wrote, always whole frames. It waits until there is at least one frame.
// While the program plays nothing it can wait for as long as that lasts,
// or give silence, as the system does.
//
// After Close the error matches ErrClosed, and a Close ends a wait. When
// the sound server goes away it matches ErrDeviceLost, after the sound
// that had arrived.
func (c *Capture) ReadFloat32(dst []float32) (int, error) {
	return c.buf.read(dst)
}

// Heard reports whether the program is still heard on this computer
// while it is captured. It is on Windows, which gives a copy of the sound
// and leaves the program's own playing. On Linux and macOS it is not.
func (c *Capture) Heard() bool { return captureHeard }

// Dropped returns how many frames were lost because they were not read
// in time.
func (c *Capture) Dropped() int64 { return c.buf.lostFrames() }

// Close gives the program its speakers back and ends the Capture. It may
// be called more than once.
func (c *Capture) Close() error {
	c.once.Do(func() {
		c.buf.fail(ErrClosed)
		c.err = c.stop()
	})
	return c.err
}

// captureBuffer holds the sound between the system, which hands it over
// as it comes, and the reader.
type captureBuffer struct {
	chans int

	mu    sync.Mutex
	cond  sync.Cond
	ring  []float32
	at, n int    // samples: where the oldest is, and how many are held
	quiet bool   // other programs are in the sound
	part  []byte // of a sample that arrived in two pieces
	frame []float32
	lost  int64
	err   error
}

func newCaptureBuffer(chans, frames int) *captureBuffer {
	b := &captureBuffer{chans: chans, ring: make([]float32, max(frames, 1)*chans)}
	b.cond.L = &b.mu
	return b
}

// write adds little-endian float32 samples. It never blocks for the
// reader.
func (b *captureBuffer) write(p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return
	}
	if len(b.part) > 0 {
		k := min(4-len(b.part), len(p))
		b.part = append(b.part, p[:k]...)
		p = p[k:]
		if len(b.part) < 4 {
			return
		}
		b.add(math.Float32frombits(binary.LittleEndian.Uint32(b.part)))
		b.part = b.part[:0]
	}
	for ; len(p) >= 4; p = p[4:] {
		b.add(math.Float32frombits(binary.LittleEndian.Uint32(p)))
	}
	b.part = append(b.part, p...)
	b.cond.Broadcast()
}

// writeFloats is write for samples that are not bytes.
func (b *captureBuffer) writeFloats(s []float32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil || len(s) == 0 {
		return
	}
	for _, v := range s {
		b.add(v)
	}
	b.cond.Broadcast()
}

// add takes one sample and puts whole frames into the ring, where they
// push out the oldest. b.mu is held.
func (b *captureBuffer) add(v float32) {
	if b.quiet {
		v = 0
	}
	b.frame = append(b.frame, v)
	if len(b.frame) < b.chans {
		return
	}
	if b.n == len(b.ring) {
		b.at = (b.at + b.chans) % len(b.ring)
		b.n -= b.chans
		b.lost++
	}
	// The ring is a whole number of frames, so a frame does not wrap.
	copy(b.ring[(b.at+b.n)%len(b.ring):], b.frame)
	b.n += b.chans
	b.frame = b.frame[:0]
}

// silence turns what comes from now on into silence, or ends that.
func (b *captureBuffer) silence(on bool) {
	b.mu.Lock()
	b.quiet = on
	b.mu.Unlock()
}

func (b *captureBuffer) read(dst []float32) (int, error) {
	want := len(dst) / b.chans * b.chans
	b.mu.Lock()
	defer b.mu.Unlock()
	for {
		// A closed Capture gives nothing more; a lost one what it has.
		if errors.Is(b.err, ErrClosed) {
			return 0, b.err
		}
		if b.n > 0 || b.err != nil {
			break
		}
		if want == 0 {
			break
		}
		b.cond.Wait()
	}
	if b.n == 0 && b.err != nil {
		return 0, b.err
	}
	if want == 0 {
		return 0, io.ErrShortBuffer
	}
	n := min(want, b.n)
	k := copy(dst[:n], b.ring[b.at:])
	copy(dst[k:n], b.ring)
	b.at = (b.at + n) % len(b.ring)
	b.n -= n
	return n, nil
}

// fail ends the sound with err. The first error stays, except that a
// Close wins over a loss.
func (b *captureBuffer) fail(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err == nil || errors.Is(err, ErrClosed) {
		b.err = err
	}
	b.cond.Broadcast()
}

func (b *captureBuffer) lostFrames() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lost
}
