package player

import (
	"context"
	"io"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/sys/sound"
)

// output is what the Player needs of a *sound.Player.
type output interface {
	Do(func() error) error
	Pause() error
	Resume() error
	Position() int64
	SetVolume(float64)
	SetDevice(context.Context, string) error
	Underruns() int64
	Close() error
}

type openOutput func(ctx context.Context, src audio.Source, o *sound.PlayOptions) (output, error)

func systemOutput(ctx context.Context, src audio.Source, o *sound.PlayOptions) (output, error) {
	p, err := sound.Play(ctx, src, o)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// line is the sound of a track on the file's time: with silence before it, if
// it begins later than the file, and behind it until the picture ends. So
// frame n is always the moment n/rate, and there is sound for the picture to
// follow all the way.
type line struct {
	dec   audio.Decoder
	chans int
	start int64 // frames before the first of dec
	pos   int64
	drift drift
	over  bool         // dec has ended
	last  atomic.Int64 // the file's time when it did, in frames
	eof   atomic.Bool  // so has the line
	// end returns the frame at which the picture ends, or false while
	// that isn't known.
	end func() (int64, bool)
}

func (l *line) Format() audio.Format { return l.dec.Format() }

func (l *line) ReadFloat32(dst []float32) (int, error) {
	room := int64(len(dst) / l.chans)
	if room == 0 {
		return 0, io.ErrShortBuffer
	}
	if l.pos < l.start {
		return l.silence(dst, min(room, l.start-l.pos)), nil
	}
	if !l.over {
		if l.drift.gap > 0 {
			n := l.silence(dst, min(room, l.drift.gap))
			l.drift.gap -= int64(n / l.chans)
			return n, nil
		}
		n, err := l.dec.ReadFloat32(dst)
		if err == nil {
			l.drift.note(l.pos)
			l.pos += int64(n / l.chans)
			return n, nil
		}
		if err != io.EOF {
			return 0, err
		}
		l.over = true
		l.last.Store(l.time())
	}
	end, ok := l.end()
	if !ok {
		return l.silence(dst, min(room, int64(l.Format().SampleRate/50+1))), nil
	}
	if t := l.time(); t < end {
		return l.silence(dst, min(room, end-t)), nil
	}
	l.eof.Store(true)
	return 0, io.EOF
}

// time returns the moment of the file, in frames, that the next frame is of.
func (l *line) time() int64 { return l.pos + l.drift.shift }

func (l *line) silence(dst []float32, frames int64) int {
	n := int(frames) * l.chans
	clear(dst[:n])
	l.pos += frames
	return n
}

func (l *line) seek(frame int64) error {
	frame = max(frame, 0)
	if err := l.dec.SeekFrame(max(frame-l.start, 0)); err != nil {
		return err
	}
	l.pos, l.over = frame, false
	l.drift.reset()
	l.last.Store(0)
	l.eof.Store(false)
	return nil
}

// drift finds out how far the times that the file gives its sound are from
// what counting the frames says. Recordings are off: the clock of a camera's
// sound isn't that of its picture, and after hours the two are seconds apart.
// The picture has to follow the times of the file.
type drift struct {
	lane *lane // nil without a picture
	rate int64

	shift int64 // frames that the file's time is ahead of the count
	gap   int64 // frames of silence that are missing in what the decoder gives

	count int     // packets that were taken
	n     int     // that were noted since the last seek
	mean  float64 // how far a packet's time lies ahead of the frame that it is read for
	base  float64 // what mean is without a drift
	based bool
	off   int // packets in a row that are far from mean
}

const (
	driftFew  = 16  // packets that base and mean need
	driftMany = 32  // that mean forgets in
	driftFar  = 0.1 // seconds which aren't a drift but a jump
	driftSure = 3   // packets that have to agree about one
	driftGap  = 600 // seconds of silence at most
	driftBack = 10  // seconds that the time may go back
)

func (d *drift) reset() {
	d.shift, d.gap, d.n, d.mean, d.off = 0, 0, 0, 0, 0
	if d.lane != nil {
		d.count, _ = d.lane.last()
	}
}

// note is told the count at which samples were read. Most decoders fill a gap
// with silence themselves; they take no packet meanwhile, so that isn't seen
// here.
func (d *drift) note(pos int64) {
	if d.lane == nil {
		return
	}
	count, pts := d.lane.last()
	if count == d.count {
		return
	}
	d.count = count
	at := float64(media.FromDuration(media.ToDuration(pts, max(d.lane.track.Timescale, 1)), d.rate) - pos)
	about := d.mean
	if d.n == 0 && d.based {
		about = d.base
	}
	if far := at - about; (d.n > 0 || d.based) && math.Abs(far) > driftFar*float64(d.rate) {
		if d.off++; d.off < driftSure {
			return
		}
		if !d.based {
			d.base, d.based = d.mean, true
		}
		switch secs := far / float64(d.rate); {
		case secs > driftGap || secs < -driftBack:
			d.base += far // nonsense: go on as before
		case far > 0:
			d.gap, d.off = int64(far), 0
			return
		}
		// Else sound that is there twice: the time stands still meanwhile.
		d.mean, d.n = at, driftMany
	}
	d.off = 0
	d.n++
	d.mean += (at - d.mean) / float64(min(d.n, driftMany))
	if d.n < driftFew {
		return
	}
	if !d.based {
		d.base, d.based = d.mean, true
	}
	d.shift = int64(d.mean - d.base)
}

// stamps is the end of the chain. It notes which frame of the file each frame
// that goes to the device belongs to, for the speed can change on the way.
type stamps struct {
	audio.Source
	chans int
	tempo *dsp.Tempo
	line  *line

	mu   sync.Mutex
	out  int64 // frames that went through
	base int64 // the frame of the file at which it began
	ring []stamp
}

type stamp struct{ out, in int64 }

// maxStamps is enough for the longest queue of a device, at 20 ms a read.
const maxStamps = 256

func (s *stamps) ReadFloat32(dst []float32) (int, error) {
	n, err := s.Source.ReadFloat32(dst)
	if n > 0 {
		s.mu.Lock()
		s.out += int64(n / s.chans)
		if len(s.ring) == maxStamps {
			s.ring = slices.Delete(s.ring, 0, maxStamps/2)
		}
		s.ring = append(s.ring, stamp{s.out, s.base + s.tempo.SourceFrames() + s.line.drift.shift})
		s.mu.Unlock()
	}
	return n, err
}

func (s *stamps) reset(base int64) {
	if r, ok := s.Source.(interface{ Reset() }); ok {
		r.Reset()
	}
	s.tempo.Reset() // if a filter of the app doesn't pass it on
	s.mu.Lock()
	s.base, s.out = base, 0
	s.ring = append(s.ring[:0], stamp{0, base})
	s.mu.Unlock()
}

// at returns the frame of the file that is heard with frame out.
func (s *stamps) at(out int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, _ := slices.BinarySearchFunc(s.ring, out, func(m stamp, o int64) int { return int(min(max(m.out-o, -1), 1)) })
	if i == len(s.ring) {
		return s.ring[i-1].in
	}
	if i == 0 {
		return s.ring[0].in
	}
	a, b := s.ring[i-1], s.ring[i]
	return a.in + int64(float64(b.in-a.in)*float64(out-a.out)/float64(b.out-a.out))
}

// voice is the sound of a Player.
type voice struct {
	track  media.Track
	lane   *lane // nil for a file with sound only
	line   *line
	tempo  *dsp.Tempo
	stamps *stamps
	rate   int64

	follow func() (*voice, bool) // what comes behind it, as Player.follow
	freed  func()                // as Player.freed

	mu      sync.Mutex
	gaps    int64 // of the output before it was this one's
	sink    *sink // nil until it is played first
	ended   bool
	err     error // why there is no output any more
	changed func()
}

// newVoice builds what lies between the decoder and the device.
func newVoice(t media.Track, l *lane, dec audio.Decoder, o *Options, speed float64, end func() (time.Duration, bool), changed func()) (*voice, error) {
	f := dec.Format()
	v := &voice{track: t, lane: l, rate: int64(f.SampleRate), changed: changed}
	v.line = &line{dec: dec, chans: f.Channels, end: func() (int64, bool) {
		t, ok := end()
		return media.FromDuration(t, v.rate), ok
	}}
	if l != nil {
		v.line.start = max(media.FromDuration(media.ToDuration(l.begin(), max(t.Timescale, 1)), v.rate), 0)
	}
	var err error
	if v.tempo, err = dsp.NewTempo(v.line, &dsp.TempoOptions{Speed: speed}); err != nil {
		return nil, err
	}
	var src audio.Source = v.tempo
	if o.Filter != nil {
		if src = o.Filter(src); src == nil {
			src = v.tempo
		}
	}
	if n := src.Format().Channels; n > 2 {
		if have := deviceChannels(o.Device); have > 0 && have < n {
			if src, err = dsp.NewRemix(src, audio.DefaultLayout(max(have, 1)), nil); err != nil {
				return nil, err
			}
		}
	}
	if src, err = dsp.NewGain(src, nil); err != nil {
		return nil, err
	}
	v.stamps = &stamps{Source: src, chans: src.Format().Channels, tempo: v.tempo, line: v.line}
	v.stamps.reset(0)
	return v, nil
}

// deviceChannels returns how many channels a device has, or 0. Not every
// system mixes 5.1 down by itself.
func deviceChannels(id string) int {
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	ds, _ := sound.Devices(ctx)
	for _, d := range ds {
		if d.ID == id || id == "" && d.Default {
			return d.Channels
		}
	}
	return 0
}

const openTimeout = 5 * time.Second

// open opens the device, once.
func (v *voice) open(open openOutput, o *Options, volume float64) error {
	v.mu.Lock()
	have, err := v.sink != nil, v.err
	v.mu.Unlock()
	if have || err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	s := &sink{format: v.stamps.Format(), parts: []part{{v: v}}}
	out, err := open(ctx, s, &sound.PlayOptions{
		Options: sound.Options{Name: o.Name, Device: o.Device, Latency: o.Latency},
		Paused:  true,
		OnEnd:   s.onEnd,
	})
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		v.err = err
		return err
	}
	out.SetVolume(volume)
	s.out = out
	v.sink = s
	return nil
}

// output returns the output if it is v's, or nil.
func (v *voice) output() output {
	if s := v.own(); s != nil {
		return s.out
	}
	return nil
}

func (v *voice) own() *sink {
	v.mu.Lock()
	s := v.sink
	v.mu.Unlock()
	if s == nil || s.owner() != v {
		return nil
	}
	return s
}

// revive forgets a device that is gone, for another one to be opened.
func (v *voice) revive(t time.Duration) error {
	v.close()
	v.mu.Lock()
	v.sink, v.err = nil, nil
	v.mu.Unlock()
	return v.seek(t)
}

// heard returns the moment that is heard now, or false if nothing is.
func (v *voice) heard() (time.Duration, bool) {
	v.mu.Lock()
	s, err := v.sink, v.err
	v.mu.Unlock()
	if s == nil || err != nil {
		return 0, false
	}
	return media.ToDuration(v.stamps.at(v.played()), v.rate), true
}

// played returns how many frames of v were heard since the last seek.
func (v *voice) played() int64 {
	v.mu.Lock()
	s := v.sink
	v.mu.Unlock()
	if s == nil {
		return 0
	}
	at, next := s.begin(v)
	n := s.out.Position() - at
	if next >= 0 {
		n = min(n, next-at)
	}
	return max(n, 0)
}

// seek moves the sound to t.
func (v *voice) seek(t time.Duration) error {
	move := func() error {
		n := media.FromDuration(t, v.rate)
		if err := v.line.seek(n); err != nil {
			return err
		}
		v.stamps.reset(max(n, 0))
		v.mu.Lock()
		v.ended = false
		v.mu.Unlock()
		return nil
	}
	if s := v.own(); s != nil {
		return s.flush(move)
	}
	return move()
}

func (v *voice) close() {
	if s := v.own(); s != nil {
		s.close()
	}
}
