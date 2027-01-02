package player

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/sys/sound"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

var (
	// ErrUnsupported is wrapped by the errors for files, tracks and codecs
	// that can't be played here. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("player: not supported")
	// ErrNotSeekable is returned where a seek is needed and the input can't
	// seek. It is audio.ErrNotSeekable.
	ErrNotSeekable = audio.ErrNotSeekable
	// ErrClosed is returned by Wait once the Player is closed.
	ErrClosed = errors.New("player: closed")

	// The sound decoders know a demuxer that can't seek by these words.
	errNoSeek = fmt.Errorf("%w: Seek needs an io.ReadSeeker", ErrNotSeekable)
)

// The slowest and the fastest speed.
const (
	MinSpeed = dsp.MinSpeed
	MaxSpeed = dsp.MaxSpeed
)

// Off as the ID of a track stands for none.
const Off = -1

// Options are for Open. The zero value is what most programs want.
type Options struct {
	// Name is the program's name for the system's volume mixer, Device
	// the ID of the device to play on, and Latency how much sound is
	// queued, as in sound.Options.
	Name    string
	Device  string
	Latency time.Duration

	// Video is the ID of the video track to show and Audio that of the
	// sound track to play: 0 for the file's default one, Off for none. If
	// there is no decoder for the default sound, such as DTS, 0 takes
	// another sound track.
	Video, Audio int
	// Subtitle is the ID of the subtitle track to show at the start: 0 for
	// one that the file wants shown always, if it has any, Off for none.
	Subtitle int

	// ReadAhead is how much of the file is read ahead; 0 is the same as 2
	// seconds. A slow source, such as one on the network, needs more. No
	// more than some 48 MiB are held.
	ReadAhead time.Duration

	// Closer, if not nil, is closed by Close, which waits for a read of the
	// file that is under way: that read should end then. If opening fails
	// it stays open.
	Closer io.Closer

	// Decode is passed on to decode.Open. Nil is KeepOnCard alone, with which
	// a frame can be drawn on the graphics card that has decoded it, without a
	// copy; who sets other options should mostly set that one too.
	Decode *decode.Options

	// HalfRate shows one picture of each frame of interlaced video, as of
	// television and DVDs, and not both after each other: half the work for
	// drawing, and movement is less smooth.
	HalfRate bool

	// Filter, if not nil, puts filters of media/audio/dsp, such as an
	// Equalizer or a Tap, behind src, and returns the last one. The Player
	// calls it for each sound track that it opens. A filter must pass
	// Reset on, as those of dsp do. See SoundFrame for a Tap.
	Filter func(src audio.Source) audio.Source
}

// State is what a Player does.
type State uint8

const (
	Paused State = iota
	Playing
	Ended  // the end was reached; Play begins again
	Failed // Err says why; a Seek may help
)

// String returns the state's name.
func (s State) String() string {
	switch s {
	case Paused:
		return "paused"
	case Playing:
		return "playing"
	case Ended:
		return "ended"
	case Failed:
		return "failed"
	}
	return fmt.Sprintf("State(%d)", uint8(s))
}

// Player plays one file. Make it with OpenFile, Open or New, and close it when
// it is no longer needed.
type Player struct {
	opt      Options
	closer   io.Closer
	tracks   []media.Track // of the file
	texts    *texts
	can      bool   // seek
	stream   stream // the file, if it is one
	live     bool   // and has no end that is known
	chapters []media.Chapter
	title    string
	again    func() (media.Demuxer, error)
	fonts    func() []subtitle.Font // once; nil without any
	output   openOutput
	decoder  openDecoder
	devices  watchDevices
	unwatch  context.CancelFunc // ends the wait for a device; of control

	// Its lock is taken before mu: don't call it with mu held.
	clock *clock

	// These belong to the goroutine of control, which changes them under mu.
	feed   *feed // nil for a file with sound only
	second *feed // for the sound, if it lies far from the picture
	screen *screen
	voice  *voice

	mu        sync.Mutex
	play      bool    // what the user wants
	seek      *seekTo // not begun yet
	seeking   *seekTo // begun, and no frame yet
	rebuild   bool    // other tracks are wanted
	split     bool    // so is a second feed
	resync    bool    // the picture was stepped away from the sound
	video     int     // IDs of the tracks, or Off
	audio     int
	subtitle  int
	all       []media.Track // with those of AddLoaded
	loop      bool
	speed     float64
	volume    float64
	muted     bool
	state     State
	waiting   bool
	err       error
	videoErr  error
	audioErr  error
	duration  time.Duration
	device    string
	closed    bool
	next      *Player       // see SetNext
	prev      *Player       // whose next this one is
	entered   bool          // the output of prev reads the sound of this one
	from      time.Duration // where it began
	vacate    bool          // close the own output
	cut       bool          // drop what the output has of the next one
	recalling bool          // remember runs

	recalls chan time.Duration // where to
	helpers sync.WaitGroup

	kick     chan struct{}
	stopped  chan struct{} // closed when control has ended
	watchers map[int]func()
	watchID  int
	news     chan struct{}
	change   chan struct{} // closed and replaced with each change
}

type seekTo struct {
	t   time.Duration
	key bool // the key frame will do
}

// OpenFile opens the file with a name. The Player starts paused, at the start.
func OpenFile(name string, o *Options) (*Player, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	p, err := open(f, f, o)
	if err != nil {
		f.Close()
		return nil, err
	}
	return p, nil
}

// Open opens a file that is read from r. If r is an io.Seeker the Player can
// seek, and if it is an io.ReaderAt too, files whose picture and sound lie far
// apart can be played. The Player uses r until Close, which doesn't close it.
func Open(r io.Reader, o *Options) (*Player, error) { return open(r, nil, o) }

func open(r io.Reader, c io.Closer, o *Options) (*Player, error) {
	var head []byte
	p := newPlayer(o)
	p.closer = c
	rs, ok := r.(io.ReadSeeker)
	base := int64(0)
	if ok {
		at, err := rs.Seek(0, io.SeekCurrent)
		ok, base = err == nil, at
	}
	if ok {
		head = make([]byte, headSize)
		k, err := io.ReadFull(rs, head)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, err
		}
		head = head[:k]
		if _, err := rs.Seek(base, io.SeekStart); err != nil {
			return nil, err
		}
		if ra, ok := r.(io.ReaderAt); ok {
			p.again = func() (media.Demuxer, error) {
				return openContainer(head, io.NewSectionReader(ra, base, math.MaxInt64-base))
			}
		}
	} else {
		b := bufio.NewReaderSize(r, 1<<16)
		var err error
		if head, err = b.Peek(headSize); err != nil && err != io.EOF {
			return nil, err
		}
		head = slices.Clone(head)
		r = b
	}
	if len(head) == 0 {
		return nil, fmt.Errorf("%w: the file is empty", ErrUnsupported)
	}
	p.can = ok
	d, err := openContainer(head, r)
	if err != nil {
		return nil, err
	}
	if d != nil {
		return p.start(d)
	}
	dec, err := openSoundFile(head, r)
	if err != nil {
		return nil, err
	}
	return p.startSound(dec)
}

// New returns a Player for what a demuxer gives, such as one of the program's
// own. It can seek if d is a media.Seeker. d is used until Close.
func New(d media.Demuxer, o *Options) (*Player, error) {
	p := newPlayer(o)
	_, p.can = d.(media.Seeker)
	return p.start(d)
}

func newPlayer(o *Options) *Player {
	p := &Player{
		output: systemOutput, decoder: systemDecoder, devices: sound.WatchDevices,
		speed: 1, volume: 1,
		kick: make(chan struct{}, 1), recalls: make(chan time.Duration, 1), stopped: make(chan struct{}),
		news: make(chan struct{}, 1), change: make(chan struct{}),
		watchers: map[int]func(){},
	}
	if o != nil {
		p.opt = *o
	}
	p.device = p.opt.Device
	p.clock = &clock{speed: 1, wall: time.Now, sound: func() (time.Duration, bool) {
		p.mu.Lock()
		v := p.voice
		p.mu.Unlock()
		if v == nil {
			return 0, false
		}
		return v.heard()
	}, limit: func() (time.Duration, bool) {
		p.mu.Lock()
		s := p.screen
		p.mu.Unlock()
		if s == nil {
			return 0, false
		}
		return s.limit()
	}}
	return p
}

// start opens the tracks of a container and begins to run.
func (p *Player) start(d media.Demuxer) (*Player, error) {
	p.tracks = slices.Clone(d.Tracks())
	p.all, p.texts = p.tracks, newTexts(p.tracks)
	if c, ok := d.(interface{ Chapters() []media.Chapter }); ok {
		p.chapters = c.Chapters()
	}
	if c, ok := d.(interface{ Title() string }); ok {
		p.title = c.Title()
	}
	if c, ok := d.(interface{ Duration() time.Duration }); ok {
		p.duration = max(c.Duration(), 0)
	}
	p.attachedFonts(d)
	p.subtitle = p.opt.Subtitle
	if t := p.find(p.subtitle); p.subtitle != Off && (t == nil || t.Kind != media.KindSubtitle || p.texts.check(t.ID) != nil) {
		p.subtitle = Off
		for _, t := range p.tracks {
			if t.Kind == media.KindSubtitle && t.Forced && p.texts.check(t.ID) == nil {
				p.subtitle = t.ID
				break
			}
		}
	}
	p.video = p.choose(media.KindVideo, p.opt.Video)
	p.audio = p.choose(media.KindAudio, p.opt.Audio)
	begin := time.Duration(0)
	if s, ok := d.(stream); ok {
		p.stream, p.live, begin = s, p.duration == 0, s.Begin()
		p.clock.set(begin)
	}
	p.feed = p.newFeed(d)
	p.feed.captions = &capturing{
		decode: func(pkt media.Packet) { p.captioned(p.texts.decode(pkt, byFeed)) },
		moved:  func() { p.texts.restart(byFeed) },
		turned: p.texts.turn,
		ended:  func() { p.captioned(p.texts.flush(byFeed)) },
	}
	p.build(true, begin)
	if p.screen == nil && p.voice == nil {
		p.feed.close()
		err := errors.Join(p.videoErr, p.audioErr)
		if err == nil {
			err = errors.New("no picture and no sound")
		}
		if !errors.Is(err, ErrUnsupported) {
			err = fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		return nil, err
	}
	if l := p.lane(media.KindAudio); l != nil && l.moved {
		p.seek = &seekTo{}
	}
	p.seeking = &seekTo{t: begin}
	go p.control()
	go p.tell()
	return p, nil
}

func (p *Player) startSound(dec audio.Decoder) (*Player, error) {
	f := dec.Format()
	t := media.Track{ID: 1, Kind: media.KindAudio, SampleRate: f.SampleRate, Channels: f.Channels, Timescale: int64(f.SampleRate), Default: true}
	if n := dec.Length(); n > 0 {
		t.Duration = n
		p.duration = media.ToDuration(n, t.Timescale)
	}
	p.tracks, p.video, p.audio, p.subtitle = []media.Track{t}, Off, 1, Off
	p.all, p.texts = p.tracks, newTexts(nil)
	v, err := newVoice(t, nil, dec, &p.opt, 1, noPicture, p.poke)
	if err != nil {
		return nil, err
	}
	v.follow, v.freed = p.follow, p.freed
	p.voice = v
	go p.control()
	go p.tell()
	return p, nil
}

func noPicture() (time.Duration, bool) { return 0, true }

func (p *Player) newFeed(d media.Demuxer) *feed {
	f := newFeed(d)
	if p.opt.ReadAhead > 0 {
		f.ahead = p.opt.ReadAhead
	}
	for _, t := range p.tracks {
		if t.Kind == media.KindSubtitle && !p.texts.isSource(t.ID) {
			f.texts = append(f.texts, t.ID)
		}
	}
	f.text = p.text
	f.apart = func(l *lane) {
		p.mu.Lock()
		ok := p.again != nil && p.second == nil && p.can
		if ok {
			p.split, p.rebuild = true, true
		}
		p.mu.Unlock()
		if ok {
			f.halt() // build may be waiting for a packet
		} else {
			l.fail(errApart)
		}
		p.poke()
	}
	return f
}

// choose returns the ID of a track of a kind: the one asked for, or the first
// of the file's default ones that may be played. Sound that has no decoder is
// chosen only when there is no other, so that the error can name it.
func (p *Player) choose(k media.Kind, id int) int {
	best := Off
	for i := range p.tracks {
		t := &p.tracks[i]
		switch {
		case t.Kind != k:
		case id == t.ID:
			return id
		case id != 0:
		case best == Off, rank(t) > rank(p.find(best)):
			best = t.ID
		}
	}
	return best
}

func rank(t *media.Track) (n int) {
	if t.Kind != media.KindAudio || soundTracks[t.Codec] != nil {
		n = 2
	}
	if t.Default {
		n++
	}
	return n
}

func (p *Player) find(id int) *media.Track {
	for i := range p.tracks {
		if p.tracks[i].ID == id {
			return &p.tracks[i]
		}
	}
	return nil
}

func (p *Player) lane(k media.Kind) *lane {
	switch {
	case k == media.KindVideo && p.screen != nil:
		return p.screen.lane
	case k == media.KindAudio && p.voice != nil:
		return p.voice.lane
	}
	return nil
}

// build opens the tracks that are wanted. first says that the file is at its
// start; otherwise a seek has to follow. at is where it is going to play.
func (p *Player) build(first bool, at time.Duration) {
	p.mu.Lock()
	video, sound, speed := p.find(p.video), p.find(p.audio), p.speed
	split := p.split && p.second == nil
	p.videoErr, p.audioErr = nil, nil
	p.mu.Unlock()
	if split {
		if d, err := p.again(); err == nil && d != nil {
			f := p.newFeed(d)
			p.mu.Lock()
			p.second = f
			p.mu.Unlock()
		}
	}
	var s *screen
	var v *voice
	var verr, aerr error
	decoding := p.opt.Decode
	if decoding == nil {
		decoding = &decode.Options{KeepOnCard: true}
	}
	var goals [2]*goal
	start := -time.Hour // before all packets
	if p.stream != nil {
		start = at // where a sound begins doesn't matter there
	}
	var vl, al *lane
	p.texts.watch(video)
	if video != nil {
		dec, err := p.decoder(*video, decoding)
		if err != nil {
			verr = fmt.Errorf("%w: %w", ErrUnsupported, err)
		} else {
			vl = p.feed.add(*video)
			goals[0] = &goal{l: vl, t: start}
			s = newScreen(*video, vl, p.clock, dec)
			s.reopen = func(t media.Track) (frameDecoder, error) { return p.decoder(t, decoding) }
			s.changed, s.restart = p.poke, p.reseek
			s.half, s.target = p.opt.HalfRate, at
		}
	}
	af := p.feed
	if p.second != nil {
		af = p.second
	}
	if sound != nil {
		al = af.add(*sound)
		goals[1] = &goal{l: al, t: start}
	}
	if !first {
		for _, f := range []*feed{p.feed, p.second} {
			var gs []*goal
			for _, g := range goals {
				if g != nil && g.l.f == f {
					gs = append(gs, g)
				}
			}
			if len(gs) == 0 {
				continue
			}
			if err := f.seek(gs...); err != nil {
				for _, g := range gs {
					g.l.fail(err)
				}
			}
		}
	}
	p.feed.resume()
	if p.second != nil {
		p.second.resume()
	}
	if sound != nil {
		al.seek = func(t time.Duration) error { return af.seek(&goal{l: al, t: t}) }
		var dec audio.Decoder
		var tu *turn
		var err error
		if p.stream != nil {
			tu, err = newTurn(al, at)
			dec = tu
		} else {
			dec, err = openSoundTrack(al, *sound)
		}
		if err == nil {
			end := noPicture
			if s != nil {
				end = s.over
			}
			v, err = newVoice(*sound, al, dec, &p.opt, speed, end, p.poke)
			if err == nil {
				v.follow, v.freed = p.follow, p.freed
			}
			if s != nil && err == nil {
				v.line.drift = drift{lane: al, rate: v.rate}
			}
			if tu != nil && err == nil {
				v.line.start, v.line.pos = 0, tu.pos
				v.stamps.reset(tu.pos)
				tu.turned = func() { // it has gone by the file's time
					v.line.drift.reset()
					v.line.drift.based = false
				}
			}
		}
		if err != nil {
			af.remove(al)
			aerr = err
		}
	}
	d := time.Duration(0)
	for _, t := range []*media.Track{video, sound} {
		if t != nil && t.Timescale > 0 {
			d = max(d, media.ToDuration(t.Duration, t.Timescale))
		}
	}
	p.mu.Lock()
	p.screen, p.voice, p.videoErr, p.audioErr = s, v, verr, aerr
	p.duration = max(p.duration, d)
	p.mu.Unlock()
	if s != nil {
		go s.run()
	}
}

// reseek asks for a seek to where the Player is.
func (p *Player) reseek() {
	t := p.Position()
	p.mu.Lock()
	if p.seek == nil {
		p.seek = &seekTo{t: t}
	}
	p.mu.Unlock()
	p.poke()
}

// tear closes what build has opened.
func (p *Player) tear() {
	p.halt()
	p.mu.Lock()
	s, v := p.screen, p.voice
	p.screen, p.voice = nil, nil
	p.mu.Unlock()
	if v != nil {
		v.close()
		if v.lane != nil {
			v.lane.f.remove(v.lane)
		}
	}
	if s != nil {
		s.close()
		s.lane.f.remove(s.lane)
	}
}

func (p *Player) halt() {
	for _, f := range []*feed{p.feed, p.second} {
		if f != nil {
			f.halt()
		}
	}
}

func (p *Player) poke() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// control is the goroutine that does what the methods ask for.
func (p *Player) control() {
	defer close(p.stopped)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		p.mu.Lock()
		closed, rebuild, to := p.closed, p.rebuild, p.seek
		entered, cut := p.entered, p.cut
		vacate := p.vacate
		p.cut = false
		p.mu.Unlock()
		if entered {
			<-p.kick // the Player before this one has its sound
			continue
		}
		if vacate && !closed {
			p.leaveOutput()
			p.mu.Lock()
			p.vacate = false
			p.mu.Unlock()
			continue
		}
		if cut && !closed {
			p.trim()
			continue
		}
		if closed {
			p.unwait()
			p.clock.stop()
			p.tear()
			for _, f := range []*feed{p.feed, p.second} {
				if f != nil {
					f.close()
				}
			}
			return
		}
		if rebuild {
			at := p.Position()
			p.clock.stop()
			p.tear()
			p.clock.set(at) // before the new tracks tell their own
			p.mu.Lock()
			p.rebuild = false
			if p.seek == nil {
				p.seek = &seekTo{t: at}
			}
			at = p.seek.t
			p.mu.Unlock()
			p.build(false, p.within(at))
			continue
		}
		if to != nil {
			p.place(to)
			continue
		}
		wait := p.settle()
		if wait > 0 {
			timer.Reset(wait)
			select {
			case <-p.kick:
				timer.Stop()
			case <-timer.C:
			}
		} else if wait < 0 {
			<-p.kick
		}
	}
}

// place moves picture and sound.
func (p *Player) place(to *seekTo) {
	p.pause()
	s, v := p.screen, p.voice
	t := p.within(to.t)
	p.halt()
	if s != nil {
		s.work.Lock()
	}
	// While the decoder is held, nobody changes what is seeked.
	err := func() error {
		var vg *goal
		if s != nil {
			vg = &goal{l: s.lane, t: t}
			if to.key {
				if err := s.lane.f.seek(vg); err != nil {
					return err
				}
				if vg.key != math.MaxInt64 {
					t = max(media.ToDuration(vg.pts, max(s.track.Timescale, 1)), 0)
				}
			}
			s.reset(t)
		}
		together := false // the sound's seek moves the picture too
		if v != nil {
			if l := v.lane; l != nil {
				together = s != nil && s.lane.f == l.f
				l.seek = func(at time.Duration) error {
					ag := &goal{l: l, t: at}
					if together {
						return l.f.seek(vg, ag)
					}
					return l.f.seek(ag)
				}
			}
			if err := v.seek(t); err != nil {
				return err
			}
		}
		if s != nil && !together {
			return s.lane.f.seek(vg)
		}
		return nil
	}()
	if s != nil {
		s.work.Unlock()
		s.poke()
	}
	p.clock.set(t)
	p.texts.jump()
	p.mu.Lock()
	if p.seek == to {
		p.seek = nil
	}
	p.resync = false
	p.err = err
	if err != nil {
		p.state, p.play = Failed, false
	} else {
		p.seeking = &seekTo{t: t}
		if p.state != Playing {
			p.state = Paused
		}
		if !to.key && p.seek == nil {
			p.recall(t)
		}
	}
	p.mu.Unlock()
	p.changed()
}

func (p *Player) pause() {
	if v := p.voice; v != nil {
		if out := v.output(); out != nil {
			out.Pause()
		}
	}
	p.clock.stop()
}

// settle starts, stops and ends the playing as it is wanted, and returns when
// to look again: -1 for when something has changed, 0 for at once.
func (p *Player) settle() time.Duration {
	s, v := p.screen, p.voice
	ready := s == nil || s.isReady()
	here := p.clock.now() // before mu is taken: the clock's lock comes first
	behind := time.Duration(0)
	if p.live {
		// After a long pause the server doesn't have what comes next.
		if from, _ := p.stream.Window(); here+p.feed.ahead+lag < from {
			behind = from
		}
	}
	p.mu.Lock()
	play := p.play
	if p.seek != nil {
		p.mu.Unlock()
		return 0
	}
	arrived := ready && p.seeking != nil
	if ready {
		p.seeking = nil
	}
	if play && behind > 0 && ready {
		p.seek = &seekTo{t: behind}
		p.mu.Unlock()
		return 0
	}
	if play && p.resync && ready {
		p.seek = &seekTo{t: here}
		p.mu.Unlock()
		return 0
	}
	volume, device := p.volume, p.device
	failed := p.state == Failed
	if p.muted {
		volume = 0
	}
	p.mu.Unlock()
	if arrived {
		p.changed()
	}
	if !play {
		p.pause()
		p.status(p.idle(), false, nil)
		return -1
	}
	if !ready {
		p.pause()
		p.status(Playing, true, nil)
		return -1
	}
	if v != nil {
		o := p.opt
		o.Device = device
		if s == nil && failed {
			// Play was called again after the device was gone.
			if err := v.revive(here); err != nil {
				p.status(Failed, false, err)
				return p.gaveUp()
			}
		}
		err := v.open(p.output, &o, volume)
		if err != nil && s == nil {
			// Sound that nobody hears doesn't go on by itself.
			p.pause()
			p.mu.Lock()
			p.audioErr = err
			p.mu.Unlock()
			p.status(Failed, false, err)
			return p.gaveUp()
		}
		if err != nil {
			// The picture goes on by the computer's clock.
			at := p.clock.now()
			p.mu.Lock()
			p.voice, p.audioErr = nil, err
			p.mu.Unlock()
			v.close()
			if v.lane != nil {
				v.lane.f.remove(v.lane)
			}
			p.clock.set(at)
			p.await()
			p.changed()
			return 0
		}
		p.unwait()
		p.mu.Lock()
		p.audioErr = nil
		p.mu.Unlock()
		v.output().SetVolume(volume) // it may have changed meanwhile
	}
	wait, over, err := p.over()
	if over {
		at := p.last()
		joined := false
		if err == nil && !p.Loop() {
			joined, _ = p.pass()
		}
		if !joined {
			p.pause()
		}
		p.clock.stop()
		p.clock.set(at)
		p.mu.Lock()
		if p.play && p.loop && err == nil && p.can && p.seek == nil {
			p.seek = &seekTo{}
			p.mu.Unlock()
			return 0
		}
		p.play = false
		if err == nil {
			p.duration = at // now it is known
		}
		p.mu.Unlock()
		if err != nil {
			p.status(Failed, false, err)
		} else {
			p.status(Ended, false, nil)
		}
		return -1
	}
	if !p.clock.runs() {
		p.clock.start()
		if v != nil {
			v.output().Resume()
		}
		if s != nil {
			s.poke()
		}
	}
	p.status(Playing, false, nil)
	if p.live && (wait < 0 || wait > lag) {
		wait = lag // to see whether it falls behind
	}
	return wait
}

// lag is how far what was read of a live stream may be behind what the server
// still has, for what is under way.
const lag = 5 * time.Second

// trim drops what the output has read of the next Player, which isn't to be
// heard any more.
func (p *Player) trim() {
	if p.can {
		p.reseek()
		return
	}
	if v := p.voice; v != nil {
		if s := v.own(); s != nil {
			s.flush(nil)
		}
	}
}

// gaveUp ends the playing after an error.
func (p *Player) gaveUp() time.Duration {
	p.mu.Lock()
	p.play = false
	p.mu.Unlock()
	return -1
}

type watchDevices func(ctx context.Context, onChange func([]sound.Device)) error

// await has the sound come back when there is a device again.
func (p *Player) await() {
	if p.unwatch != nil || !p.can {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.unwatch = cancel
	p.helpers.Add(1)
	go func() {
		defer p.helpers.Done()
		first := true // what there was already didn't work
		for {
			p.devices(ctx, func(ds []sound.Device) {
				if !first && len(ds) > 0 {
					p.mu.Lock()
					p.rebuild = true
					p.mu.Unlock()
					p.poke()
				}
				first = false
			})
			// There is no sound system at all; one may start.
			first = false
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

func (p *Player) unwait() {
	if p.unwatch != nil {
		p.unwatch()
		p.unwatch = nil
	}
}

// idle returns the state of a Player that doesn't play.
func (p *Player) idle() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == Playing {
		return Paused
	}
	return p.state
}

// over reports whether the end has been reached, and if not, how long until
// that is worth another look.
func (p *Player) over() (wait time.Duration, over bool, err error) {
	s, v := p.screen, p.voice
	if s != nil {
		s.mu.Lock()
		err = s.err
		s.mu.Unlock()
	}
	if v != nil {
		if d, ok := v.joint(); ok {
			return max(d, time.Millisecond), d <= 0, err
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		return -1, v.ended, err
	}
	end, ok := p.Duration(), true
	if s != nil {
		if end, ok = s.over(); !ok {
			return -1, false, nil
		}
	}
	now, _, speed := p.clock.read()
	if now >= end {
		return 0, true, err
	}
	return max(time.Duration(float64(end-now)/speed), time.Millisecond), false, nil
}

// last returns the moment at which picture and sound have ended.
func (p *Player) last() time.Duration {
	at := p.clock.now()
	if s := p.screen; s != nil {
		// Not the clock: it runs on while a slow decoder gets there.
		at, _ = s.over()
	}
	if v := p.voice; v != nil {
		if p.screen == nil {
			at = 0
		}
		at = max(at, media.ToDuration(v.line.last.Load(), v.rate))
	}
	return at
}

// status notes the state and tells if it has changed.
func (p *Player) status(s State, waiting bool, err error) {
	p.mu.Lock()
	same := p.state == s && p.waiting == waiting
	p.state, p.waiting = s, waiting
	if s != Failed {
		p.err = nil
	} else if err != nil {
		p.err = err
	}
	p.mu.Unlock()
	if !same {
		p.changed()
	}
}

// changed wakes those who wait for a change.
func (p *Player) changed() {
	p.mu.Lock()
	close(p.change)
	p.change = make(chan struct{})
	p.mu.Unlock()
	select {
	case p.news <- struct{}{}:
	default:
	}
}

// tell is the goroutine that calls the watchers.
func (p *Player) tell() {
	for {
		select {
		case <-p.news:
		case <-p.stopped:
			return
		}
		p.mu.Lock()
		ids := make([]int, 0, len(p.watchers))
		for id := range p.watchers {
			ids = append(ids, id)
		}
		p.mu.Unlock()
		slices.Sort(ids)
		for _, id := range ids {
			p.mu.Lock()
			fn := p.watchers[id]
			p.mu.Unlock()
			if fn != nil {
				fn()
			}
		}
	}
}

// Watch has fn called after each change: of the state, of the tracks, and when
// a seek has brought its first picture. Several changes can come as one. fn
// runs on a goroutine of the Player and may call its methods, except Close; it
// should be quick. stop ends it; a call may still be under way then.
func (p *Player) Watch(fn func()) (stop func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.watchID++
	id := p.watchID
	p.watchers[id] = fn
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.watchers, id)
	}
}

// Play plays, from the start again if the end was reached.
func (p *Player) Play() {
	p.leave()
	p.mu.Lock()
	p.play = true
	if p.state == Ended && p.seek == nil && p.can {
		p.seek = &seekTo{}
	}
	p.mu.Unlock()
	p.poke()
}

// Pause stops where it is. Frame goes on returning the picture there.
func (p *Player) Pause() {
	p.mu.Lock()
	p.play = false
	p.mu.Unlock()
	p.poke()
}

// Toggle plays if the Player doesn't, and otherwise pauses.
func (p *Player) Toggle() {
	if p.wants() {
		p.Pause()
	} else {
		p.Play()
	}
}

func (p *Player) wants() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.play
}

// Seek goes to the moment t, exactly. A Player that plays goes on there, and
// one that is paused shows the picture there. The way from the key frame
// before t has to be decoded, which can take a while: see SeekKey. The error is
// ErrNotSeekable or nil.
func (p *Player) Seek(t time.Duration) error { return p.jump(seekTo{t: t}) }

// SeekKey goes to the last key frame at or before t, which is quick: for a seek
// bar that is being dragged. Without a picture it is the same as Seek.
func (p *Player) SeekKey(t time.Duration) error { return p.jump(seekTo{t: t, key: true}) }

func (p *Player) jump(to seekTo) error {
	if p.can {
		p.leave()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.can {
		return ErrNotSeekable
	}
	to.t = p.within(to.t)
	if p.duration > 0 {
		to.t = min(to.t, p.duration)
	}
	p.seek = &to
	p.poke()
	return nil
}

// within returns the moment nearest to t that can be played. It may be called
// with mu held.
func (p *Player) within(t time.Duration) time.Duration {
	if p.live {
		from, to := p.stream.Window()
		t = max(min(t, to), from)
	}
	return max(t, 0)
}

// Window returns from when to when Seek can go: the whole file, or what the
// server of a live stream has, which moves on with time. Both are 0 while that
// isn't known, and for a live stream that can't seek.
//
// Experimental: new in 1.5.
func (p *Player) Window() (from, to time.Duration) {
	if p.live {
		return p.stream.Window()
	}
	return 0, p.Duration()
}

// Buffered returns up to which moment the file has been read ahead, or 0 if
// that isn't known.
func (p *Player) Buffered() time.Duration {
	p.mu.Lock()
	fs := [2]*feed{p.feed, p.second}
	p.mu.Unlock()
	end, known := time.Duration(math.MaxInt64), false
	for _, f := range fs {
		if f != nil {
			if t, ok := f.buffered(); ok {
				end, known = min(end, t), true
			}
		}
	}
	if !known {
		return 0
	}
	return max(end, 0)
}

// CanSeek reports whether Seek works.
func (p *Player) CanSeek() bool { return p.can }

// Step shows the next picture and pauses there. Of interlaced video that is the
// next half of a frame. It does nothing while the next
// one isn't decoded yet, or without a picture.
func (p *Player) Step() {
	p.leave()
	p.mu.Lock()
	s, busy := p.screen, p.seek != nil || p.seeking != nil
	p.play = false
	p.mu.Unlock()
	defer p.poke()
	if s == nil || busy {
		return
	}
	p.clock.stop()
	if t, ok := s.advance(); ok {
		p.clock.set(t)
		p.mu.Lock()
		p.resync = p.voice != nil && p.can
		p.mu.Unlock()
		p.changed()
	}
}

// Position returns the moment of the file that is heard and seen now, or the
// one that a Seek goes to.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	to, d := p.seek, p.duration
	if to == nil {
		to = p.seeking
	}
	p.mu.Unlock()
	if to != nil {
		return to.t
	}
	t := max(p.clock.now(), 0)
	if d > 0 {
		t = min(t, d)
	}
	return t
}

// Duration returns the length of the file, or 0 if it isn't known.
func (p *Player) Duration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.duration
}

// State returns what the Player does. It is Playing also while Waiting.
func (p *Player) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// Waiting reports whether the Player would play and has to wait for the first
// picture, as after a Seek.
func (p *Player) Waiting() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waiting
}

// Err returns why the state is Failed, or nil.
func (p *Player) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// SetSpeed sets how fast to play, from MinSpeed to MaxSpeed; 1 is as recorded.
// The pitch of the sound stays.
func (p *Player) SetSpeed(v float64) {
	if math.IsNaN(v) {
		v = 1
	}
	v = min(max(v, MinSpeed), MaxSpeed)
	p.mu.Lock()
	p.speed = v
	voice := p.voice
	p.mu.Unlock()
	if voice != nil {
		voice.tempo.SetSpeed(v)
	}
	p.clock.setSpeed(v)
	if b := p.follower(); b != nil {
		b.SetSpeed(v)
	}
	p.poke()
	p.changed()
}

// Speed returns the speed.
func (p *Player) Speed() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.speed
}

// SetVolume sets the volume, from 0 to 1.
func (p *Player) SetVolume(v float64) {
	p.mu.Lock()
	p.volume = min(max(v, 0), 1)
	p.mu.Unlock()
	p.tune()
}

// Volume returns the volume.
func (p *Player) Volume() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.volume
}

// SetMuted turns the sound off and on again and keeps the volume.
func (p *Player) SetMuted(on bool) {
	p.mu.Lock()
	p.muted = on
	p.mu.Unlock()
	p.tune()
}

// Muted reports whether the sound was turned off with SetMuted.
func (p *Player) Muted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.muted
}

func (p *Player) tune() {
	p.mu.Lock()
	v, volume := p.voice, p.volume
	full, muted := volume, p.muted
	if muted {
		volume = 0
	}
	p.mu.Unlock()
	if v != nil {
		if out := v.output(); out != nil {
			out.SetVolume(volume)
		}
	}
	if b := p.follower(); b != nil {
		b.mu.Lock()
		b.volume, b.muted = full, muted
		b.mu.Unlock()
		b.tune()
	}
	p.changed()
}

// SetDevice moves the sound to another device, as sound.Player.SetDevice does.
func (p *Player) SetDevice(ctx context.Context, id string) error {
	p.mu.Lock()
	v := p.voice
	p.mu.Unlock()
	if v != nil {
		if out := v.output(); out != nil {
			if err := out.SetDevice(ctx, id); err != nil {
				return err
			}
		}
	}
	p.mu.Lock()
	p.device = id
	b := p.next
	p.mu.Unlock()
	if b != nil {
		return b.SetDevice(ctx, id)
	}
	return nil
}

// SetLoop has the file begin again at its end.
func (p *Player) SetLoop(on bool) {
	p.mu.Lock()
	p.loop = on
	p.mu.Unlock()
}

// Loop reports whether the file begins again at its end.
func (p *Player) Loop() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loop
}

// Tracks returns the file's tracks and those of AddLoaded. Do not change the
// slice.
func (p *Player) Tracks() []media.Track {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.all
}

// Track returns the ID of the track of a kind that is chosen, or Off.
func (p *Player) Track(k media.Kind) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch k {
	case media.KindVideo:
		return p.video
	case media.KindAudio:
		return p.audio
	case media.KindSubtitle:
		return p.subtitle
	}
	return Off
}

// SetTrack chooses another track of a kind by its ID, or Off, and goes on where
// the Player is. For picture and sound that needs a file that can seek.
func (p *Player) SetTrack(k media.Kind, id int) error {
	if k == media.KindSubtitle {
		return p.setSubtitle(id)
	}
	if id != Off {
		if t := p.find(id); t == nil || t.Kind != k {
			return fmt.Errorf("player: the file has no %v track %d", k, id)
		}
	}
	p.leave()
	p.mu.Lock()
	defer p.mu.Unlock()
	var at *int
	switch k {
	case media.KindVideo:
		at = &p.video
	case media.KindAudio:
		at = &p.audio
	default:
		return fmt.Errorf("%w: choosing a %v track", ErrUnsupported, k)
	}
	if *at == id {
		return nil
	}
	if !p.can {
		return ErrNotSeekable
	}
	if p.feed == nil {
		return fmt.Errorf("%w: a file with sound only has one track", ErrUnsupported)
	}
	*at, p.rebuild = id, true
	p.poke()
	return nil
}

func (p *Player) setSubtitle(id int) error {
	if id != Off {
		if !slices.ContainsFunc(p.Tracks(), func(t media.Track) bool { return t.ID == id && t.Kind == media.KindSubtitle }) {
			return fmt.Errorf("player: the file has no subtitle track %d", id)
		}
		if err := p.texts.check(id); err != nil {
			return err
		}
	}
	p.mu.Lock()
	same := p.subtitle == id
	p.subtitle = id
	p.mu.Unlock()
	now := p.Position()
	p.mu.Lock()
	p.recall(now)
	p.mu.Unlock()
	if !same {
		p.changed()
	}
	return nil
}

// Frame returns the picture to show now, or nil if there is none (yet). It is
// the same one until the next is due. The caller has to Release it, and may
// keep and draw it until then. After Close Frame returns nil.
//
// Call the frame's Load before you read its Planes, which may still be on the
// graphics card. Its Draw and DrawTo do that themselves.
func (p *Player) Frame() *video.Frame {
	p.mu.Lock()
	s := p.screen
	p.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.frame()
}

// NextFrame returns when to call Frame again: how long until the next picture is
// due, or a moment if it isn't decoded yet. ok is false if no other one comes by
// itself, as while the Player is paused; Watch tells when that changes.
func (p *Player) NextFrame() (d time.Duration, ok bool) {
	p.mu.Lock()
	s := p.screen
	p.mu.Unlock()
	if s == nil {
		return 0, false
	}
	return s.next()
}

// Rotation returns how many degrees to turn the picture clockwise to show it
// upright: 0, 90, 180 or 270.
func (p *Player) Rotation() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.screen == nil {
		return 0
	}
	p.screen.mu.Lock()
	defer p.screen.mu.Unlock()
	return ((p.screen.track.Rotation+45)/90%4 + 4) % 4 * 90
}

// SoundFrame returns the number of the sound frame that is heard now, counted
// as filters do since their last Reset: for the Window of a dsp.Tap that
// Options.Filter put in. It is 0 without sound.
func (p *Player) SoundFrame() int64 {
	p.mu.Lock()
	v := p.voice
	p.mu.Unlock()
	if v == nil {
		return 0
	}
	return v.played()
}

// Stats says how the playing goes.
type Stats struct {
	Decoder decode.Info // of the picture
	Shown   int64       // pictures that Frame returned
	Dropped int64       // that were decoded and came too late, or that nobody asked for
	Skipped int64       // packets left out since decoding was too slow
	Gaps    int64       // in the sound, as it didn't come in time

	// VideoErr and AudioErr say why there is no picture or no sound,
	// although the file has a track for it.
	VideoErr, AudioErr error
}

// Stats returns how the playing goes. The numbers count since the tracks were
// chosen.
func (p *Player) Stats() Stats {
	p.mu.Lock()
	s, v := p.screen, p.voice
	st := Stats{VideoErr: p.videoErr, AudioErr: p.audioErr}
	p.mu.Unlock()
	if v != nil {
		if out := v.output(); out != nil {
			st.Gaps = out.Underruns() - v.gaps
		}
	}
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		st.Decoder, st.Shown, st.Dropped, st.Skipped = s.info, s.shown, s.dropped, s.skipped
	}
	return st
}

// Wait waits until the Player neither plays nor is about to, and returns nil if
// the end was reached or it was paused, or Err. If ctx ends first the error
// wraps ctx.Err() and the Player goes on.
func (p *Player) Wait(ctx context.Context) error {
	for {
		p.mu.Lock()
		play, closed, err, change := p.play, p.closed, p.err, p.change
		busy := play || p.state == Playing
		p.mu.Unlock()
		switch {
		case closed:
			return ErrClosed
		case !busy:
			return err
		}
		select {
		case <-change:
		case <-ctx.Done():
			return fmt.Errorf("player: waiting for the end: %w", ctx.Err())
		}
	}
}

// Close stops and frees everything. It waits for a read of the file that is
// under way. Further calls return nil.
func (p *Player) Close() error {
	p.SetNext(nil)
	p.leave()
	p.mu.Lock()
	was := p.closed
	p.closed = true
	p.mu.Unlock()
	var err error
	if p.opt.Closer != nil && !was {
		err = p.opt.Closer.Close()
	}
	p.poke()
	<-p.stopped
	p.helpers.Wait()
	if was {
		return nil
	}
	p.changed()
	if p.closer != nil {
		err = errors.Join(err, p.closer.Close())
	}
	return err
}
