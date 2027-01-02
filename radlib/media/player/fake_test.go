//go:build go1.25

package player

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/sys/sound"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

const rate = 1000 // of the fake sound; frame n has the sample n+1

// film is a made-up file: a video track 1 whose packets hold the number of
// their frame, and a sound track 2 of 16-bit samples that count up.
type film struct {
	fps, gop   int
	frames     int // of video; 0 for no such track
	sound      int // frames of sound; 0 for no such track
	soundStart int
	apart      int // how many packets the sound lies behind the picture in the file
	size       int // of a video packet
	noSeek     bool
	noPos      bool   // nothing says where packets lie
	texts      []text // subtitles, in track 3
	forced     bool   // they are
	shows      []show // Blu-ray subtitles, in track 5
	// when returns the time of a frame, in milliseconds, instead of fps, and
	// soundWhen that of a frame of sound: for files whose times aren't even.
	when, soundWhen func(i int) int
}

// show is a picture of one colour at x, y in a frame of 1920 by 1080, or none
// for a width of 0.
type show struct {
	from, x, y, w, h int
}

// segments returns the PGS segments of a show.
func (s show) segments() [][]byte {
	seg := func(typ byte, b ...byte) []byte {
		return append([]byte{typ, byte(len(b) >> 8), byte(len(b))}, b...)
	}
	two := func(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
	if s.w == 0 {
		return [][]byte{seg(0x16, 7, 128, 4, 56, 0x10, 0, 1, 0, 0, 0, 0), seg(0x80)}
	}
	comp := append([]byte{7, 128, 4, 56, 0x10, 0, 1, 0x80, 0, 0, 1, 0, 1, 0, 0}, append(two(s.x), two(s.y)...)...)
	var rle []byte
	for range s.h {
		rle = append(rle, 0, 0xc0|byte(s.w>>8), byte(s.w), 1, 0, 0)
	}
	n := len(rle) + 4
	obj := append([]byte{0, 1, 0, 0xc0, byte(n >> 16), byte(n >> 8), byte(n)}, append(append(two(s.w), two(s.h)...), rle...)...)
	return [][]byte{seg(0x16, comp...), seg(0x14, 0, 0, 1, 235, 128, 128, 255), seg(0x15, obj...), seg(0x80)}
}

type text struct {
	from, to int // milliseconds
	s        string
}

func (m film) demuxer() media.Demuxer {
	d := &filmReader{m: m}
	if m.frames > 0 {
		d.tracks = append(d.tracks, media.Track{ID: 1, Kind: media.KindVideo, Codec: "numbers", Timescale: 1000, Duration: int64(m.frames * 1000 / m.fps), Width: 16, Height: 16})
	}
	if m.sound > 0 {
		d.tracks = append(d.tracks, media.Track{ID: 2, Kind: media.KindAudio, Codec: media.CodecPCM, Timescale: rate, Duration: int64(m.sound), SampleRate: rate, Channels: 1, PCM: media.PCMFormat{BitsPerSample: 16}})
	}
	type timed struct {
		p  media.Packet
		at int
	}
	var ps []timed
	when := m.when
	if when == nil {
		when = func(i int) int { return i * 1000 / m.fps }
	}
	for i := range m.frames {
		data := make([]byte, max(m.size, 4))
		binary.LittleEndian.PutUint32(data, uint32(i))
		at := when(i)
		ps = append(ps, timed{media.Packet{Track: 1, PTS: int64(at), DTS: int64(at), Duration: int64(when(i+1) - at), Key: i%m.gop == 0, Data: data}, at})
	}
	const block = 20
	for i := 0; i < m.sound; i += block {
		n := min(block, m.sound-i)
		data := make([]byte, 2*n)
		for k := range n {
			binary.LittleEndian.PutUint16(data[2*k:], uint16(i+k+1))
		}
		at := i + m.soundStart
		if m.soundWhen != nil {
			at = m.soundWhen(i)
		}
		ps = append(ps, timed{media.Packet{Track: 2, PTS: int64(at), DTS: int64(at), Duration: int64(n), Key: true, Data: data}, at + m.apart})
	}
	if m.texts != nil {
		d.tracks = append(d.tracks, media.Track{ID: 3, Kind: media.KindSubtitle, Codec: media.CodecText, Timescale: 1000, Forced: m.forced},
			media.Track{ID: 4, Kind: media.KindSubtitle, Codec: "pictures", Timescale: 1000})
	}
	for _, x := range m.texts {
		ps = append(ps, timed{media.Packet{Track: 3, PTS: int64(x.from), DTS: int64(x.from), Duration: int64(x.to - x.from), Key: true, Data: []byte(x.s)}, x.from})
	}
	if m.shows != nil {
		d.tracks = append(d.tracks, media.Track{ID: 5, Kind: media.KindSubtitle, Codec: media.CodecPGS, Timescale: 1000})
	}
	for _, s := range m.shows {
		ps = append(ps, timed{media.Packet{Track: 5, PTS: int64(s.from), DTS: int64(s.from), Key: true, Data: slices.Concat(s.segments()...)}, s.from})
	}
	slices.SortStableFunc(ps, func(a, b timed) int { return a.at - b.at })
	pos := int64(100)
	for _, p := range ps {
		p.p.Pos = pos
		if m.noPos {
			p.p.Pos = -1
		}
		pos += int64(len(p.p.Data))
		d.packets = append(d.packets, p.p)
	}
	if m.noSeek {
		return struct{ media.Demuxer }{d}
	}
	return d
}

type filmReader struct {
	m       film
	tracks  []media.Track
	packets []media.Packet
	next    int
	stall   func() // called before each read
	fail    error  // in place of the end
	seeks   int
}

func (d *filmReader) Chapters() []media.Chapter {
	return []media.Chapter{{Title: "One", End: 5 * time.Second}, {Title: "Two", Start: 5 * time.Second}}
}

func (d *filmReader) Tracks() []media.Track { return d.tracks }

func (d *filmReader) ReadPacket() (media.Packet, error) {
	if d.stall != nil {
		d.stall()
	}
	if d.next == len(d.packets) {
		if d.fail != nil {
			return media.Packet{}, d.fail
		}
		return media.Packet{}, io.EOF
	}
	d.next++
	return d.packets[d.next-1], nil
}

func (d *filmReader) Seek(track int, t time.Duration) error {
	d.seeks++
	found := -1
	for i, p := range d.packets {
		if p.Track == track && p.Key && (found < 0 || p.PTS <= t.Milliseconds()) {
			found = i
		}
	}
	d.next = max(found, 0)
	return nil
}

// numbers decodes the film's picture.
type numbers struct {
	mu     sync.Mutex
	cost   time.Duration // of a packet
	held   []*video.Frame
	depth  int  // frames that it keeps back
	tv     bool // frames are interlaced, and don't say how long they are
	key    bool
	fail   error // of the next packet
	resets int
	opened int
	out    int // frames that were not released
	wrong  error
}

func (d *numbers) open(t media.Track, _ *decode.Options) (frameDecoder, error) {
	if t.Codec != "numbers" && t.Codec != media.CodecMPEG2 { // the latter with captions
		return nil, decode.ErrUnsupported
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opened++
	d.key = true
	return d, nil
}

func (d *numbers) Info() decode.Info { return decode.Info{Name: "numbers"} }

func (d *numbers) Decode(p media.Packet) ([]*video.Frame, error) {
	time.Sleep(d.cost)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.fail; err != nil {
		d.fail = nil
		return nil, err
	}
	if d.key && !p.Key {
		d.wrong = errors.New("the decoder didn't begin at a key frame")
	}
	d.key = false
	f, err := video.NewFrame(video.Gray, 16, 16)
	if err != nil {
		return nil, err
	}
	copy(f.Planes[0], p.Data[:4])
	f.Time, f.Duration = time.Duration(p.PTS)*time.Millisecond, time.Duration(p.Duration)*time.Millisecond
	if d.tv {
		f.Interlaced, f.TopFirst, f.Duration = true, true, 0
	}
	d.out++
	f.OnRelease = func(*video.Frame) {
		d.mu.Lock()
		d.out--
		d.mu.Unlock()
	}
	d.held = append(d.held, f)
	if len(d.held) <= d.depth {
		return nil, nil
	}
	f = d.held[0]
	d.held = d.held[1:]
	return []*video.Frame{f}, nil
}

func (d *numbers) Drain() ([]*video.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	h := d.held
	d.held, d.key = nil, true
	return h, nil
}

func (d *numbers) Reset() error {
	h, _ := d.Drain()
	for _, f := range h {
		f.Release()
	}
	d.mu.Lock()
	d.resets++
	d.mu.Unlock()
	return nil
}

func (d *numbers) Close() error { return d.Reset() }

func number(f *video.Frame) int { return int(binary.LittleEndian.Uint32(f.Planes[0])) }

// speaker is an output that takes 10 ms of sound at a time from a queue of
// 100 ms, by the clock of the bubble.
type speaker struct {
	src   audio.Source
	o     *sound.PlayOptions
	srcMu sync.Mutex

	mu      sync.Mutex
	queue   []float32
	run     bool
	pos     int64
	gaps    int64
	volume  float64
	ended   bool
	told    bool
	heard   []heard
	closed  bool
	dead    error
	fail    error // of the source
	stopped chan struct{}
	pace    float64 // how much faster than the wall clock the device runs; 0 is 1
	forget  bool    // heard isn't kept, only its last one
}

// heard is a sample and when it was played.
type heard struct {
	at time.Time
	n  int // the number of the sound frame, or 0 for silence
}

func openSpeaker(s **speaker) openOutput {
	return func(_ context.Context, src audio.Source, o *sound.PlayOptions) (output, error) {
		x := &speaker{src: src, o: o, run: !o.Paused, stopped: make(chan struct{})}
		*s = x
		go x.loop()
		return x, nil
	}
}

func (s *speaker) loop() {
	defer close(s.stopped)
	f := s.src.Format()
	ten := f.SampleRate / 100 * f.Channels // samples in 10 ms
	buf := make([]float32, ten)
	for {
		s.mu.Lock()
		pace := s.pace
		s.mu.Unlock()
		if pace == 0 {
			pace = 1
		}
		time.Sleep(time.Duration(float64(10*time.Millisecond) / pace))
		s.srcMu.Lock()
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			s.srcMu.Unlock()
			return
		}
		run := s.run
		if err := s.dead; err != nil && !s.told {
			s.told = true
			s.mu.Unlock()
			s.srcMu.Unlock()
			s.o.OnEnd(err)
			continue
		}
		s.mu.Unlock()
		if run {
			for !s.ended && s.queued() < 10*ten {
				n, err := s.src.ReadFloat32(buf)
				if err != nil && !errors.Is(err, audio.ErrDamaged) {
					if err != io.EOF {
						s.fail = err
					}
					s.ended = !errors.Is(err, errHalted)
					break
				}
				s.mu.Lock()
				s.queue = append(s.queue, buf[:n]...)
				s.mu.Unlock()
			}
		}
		s.mu.Lock()
		end := false
		if s.run {
			n := min(ten, len(s.queue))
			if s.forget {
				s.heard = s.heard[:0]
			}
			for i, v := range s.queue[:n] {
				s.heard = append(s.heard, heard{time.Now().Add(time.Duration(i) * 10 * time.Millisecond / time.Duration(ten)), int(v*32768 + 0.5)})
			}
			s.queue = s.queue[n:]
			s.pos += int64(n / f.Channels)
			if n < ten && !s.ended {
				s.gaps++
			}
			end = s.ended && len(s.queue) == 0 && !s.told
			s.told = s.told || end
		}
		s.mu.Unlock()
		s.srcMu.Unlock()
		if end {
			s.o.OnEnd(s.fail)
		}
	}
}

func (s *speaker) queued() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

func (s *speaker) Do(f func() error) error {
	s.srcMu.Lock()
	defer s.srcMu.Unlock()
	if err := f(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue, s.pos, s.ended, s.told, s.fail = nil, 0, false, false, nil
	return nil
}

func (s *speaker) set(run bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.run = run
	return nil
}
func (s *speaker) Pause() error  { return s.set(false) }
func (s *speaker) Resume() error { return s.set(true) }
func (s *speaker) Position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pos
}
func (s *speaker) SetVolume(v float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.volume = v
}
func (s *speaker) SetDevice(context.Context, string) error { return nil }
func (s *speaker) Underruns() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gaps
}
func (s *speaker) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	<-s.stopped
	return nil
}

func (s *speaker) all() []heard {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.heard)
}

// silentPlayer is newPlayer, but looks for no devices of the computer.
func silentPlayer(o *Options) *Player {
	p := newPlayer(o)
	p.devices = func(ctx context.Context, _ func([]sound.Device)) error {
		<-ctx.Done()
		return ctx.Err()
	}
	return p
}
