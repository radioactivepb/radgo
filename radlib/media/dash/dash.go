// Package dash plays MPEG-DASH (ISO/IEC 23009-1): the .mpd manifests that name
// a video's segments, in several qualities, on a web server.
//
//	r, err := dash.Open(ctx, "https://example.org/film/manifest.mpd", nil)
//	if err != nil { … }
//	defer r.Close()
//	for {
//		p, err := r.ReadPacket()
//		…
//	}
//
// Reader is a media.Demuxer and a media.Seeker, as media/hls's is. It has one
// track for the picture and one for the sound, whose packets come in the order
// of their times. To play an address in an app use media/player/remote.
//
// # Quality
//
// A manifest offers the picture in several sizes, and the Reader measures how
// fast the segments arrive and takes each in the best one that the connection
// can keep up with, within Options' limits. A segment that turns out to take
// too long is given up for a smaller one. Options.Fixed keeps to one quality.
// Where a picture is offered in several codecs, the one that needs the fewest
// bits for the largest size is taken, and kept.
//
// The pictures' size changes in the middle of a track then. The track's setup
// stays that of the first ones, and what others need is put into their key
// frames, where video/decode and other decoders look for it. The track's
// DisplayWidth and DisplayHeight are those of the largest size, for all of
// them. Sound keeps the quality that it begins with.
//
// # What is read
//
// Static and live manifests, several periods, segments by template, timeline
// or list and files with an index of their own (sidx or WebM's Cues), in
// fragmented MP4 and WebM. Of live streams the manifest is asked for again as
// it says, and the server's clock is used.
//
// Not read are streams with DRM (ErrProtected), segments as transport streams,
// periods in files of their own (XLink) and events. Low-latency streams play,
// a few segments behind like others.
//
// Where a manifest names several servers for the same segments (BaseURL), the
// next one is tried when one fails, and the one that failed is left alone for a
// while. Where a period has no picture or sound in the codec of the one before,
// another one is taken, and ReadPacket says so with a *media.FormatChange.
//
// Subtitles are read apart from the tracks, by Subtitles: WebVTT and TTML (text,
// not pictures), as files and in MP4.
//
// # Live streams
//
// A live stream begins some segments behind its newest moment, at Begin. Seek
// can go anywhere in the Window, which is what the server still has.
//
// # Patents
//
// Companies claim patents on DASH. From 2016 MPEG LA, now Via LA, offered a
// licence for makers of players, which was free for the first 100,000 copies
// of a product in the terms it began with; in 2019 it was reported to have
// stopped giving out new ones. Owners of such patents have since sued
// streaming services. Whether that concerns a program of yours is a question
// for a lawyer, not for this package. A program that doesn't import it has
// none of its code.
//
// # Status
//
// Experimental: new in 1.5.
package dash

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/webget"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// Errors the package returns, possibly wrapped.
var (
	ErrFormat = errors.New("dash: malformed stream")
	// ErrTooLarge is for data over the limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("dash: too large", media.ErrTooLarge)
	// ErrUnsupported matches media.ErrUnsupported.
	ErrUnsupported = errs.Kind("dash: unsupported stream", media.ErrUnsupported)
	// ErrProtected is for streams protected by DRM. It matches
	// ErrUnsupported.
	ErrProtected = errs.Kind("dash: the stream is protected", ErrUnsupported)
)

func errUnsupported(what string) error { return fmt.Errorf("%w: %.200s", ErrUnsupported, what) }

// StatusError is a status that the server answered with and that is not
// worth another try.
type StatusError struct {
	StatusCode int
	Status     string
}

// Error returns the status as text.
func (e *StatusError) Error() string { return "server answered " + e.Status }

// Defaults for Options.
const (
	DefaultMaxSegment  = 256 << 20
	DefaultIdleTimeout = time.Minute
	DefaultStartSpeed  = 2_000_000
)

// Options configure Open. A nil *Options means all defaults.
type Options struct {
	// Client makes the requests; nil means http.DefaultClient. A manifest
	// can name any host, this computer and those of its network too, as a
	// web page can. An app that plays addresses from strangers may want to
	// refuse some of them, in the DialContext of the Client's Transport.
	Client *http.Client
	// Header holds extra request header fields, sent with every request,
	// those for other hosts that the manifest names included: put tokens
	// that only one host may see in Client's Transport instead.
	Header http.Header
	// Retry is the retry policy of each request; nil means net/retry's
	// defaults.
	Retry *retry.Options

	// MaxBandwidth, in bits per second, and MaxHeight bound the picture's
	// quality; zero means no bound. If nothing is within them the smallest
	// is taken.
	MaxBandwidth int64
	MaxHeight    int
	// Fixed takes the best quality within the bounds from the start and
	// keeps it, however slow the connection is.
	Fixed bool
	// StartSpeed is how fast to take the connection for, in bits per
	// second, until it has been measured; zero means DefaultStartSpeed. An
	// app can keep what Speed said last time.
	StartSpeed int64
	// Playable, if set, says whether the app has a decoder for a picture or
	// a sound. Others are not taken. Nil takes all for playable.
	Playable func(Representation) bool
	// Language is the sound to take where there are several, as a BCP 47
	// tag such as "en". Without a match the manifest's main sound is taken.
	Language string

	// LiveDelay is how far behind the newest moment of a live stream to
	// start; zero means as the manifest says, or else three segments. Less
	// can make playing stop when a segment comes late.
	LiveDelay time.Duration

	// MaxSegment bounds one segment, which is held in memory; zero means
	// DefaultMaxSegment.
	MaxSegment int64
	// IdleTimeout is how long a request may wait for the server's next
	// bytes; zero means DefaultIdleTimeout, negative no limit.
	IdleTimeout time.Duration
}

// Reader plays one stream. Tracks, ReadPacket and Seek are for one goroutine at
// a time; the other methods, such as Interrupt, can be called at any time.
type Reader struct {
	opt    Options
	web    webget.Client
	meter  meter
	life   context.Context
	cancel context.CancelFunc

	static   bool
	duration time.Duration
	base     time.Duration // the stream's time that is the Reader's 0
	begin    time.Duration // where it began to play, by the Reader's time
	tracks   []media.Track
	streams  []*stream
	offered  []Representation

	soundRate atomic.Int64 // bits per second of the sound

	nudge chan struct{} // has a token after Interrupt
	renew chan struct{} // has a token while the manifest is fetched again

	mu      sync.Mutex
	url     string // where the manifest is
	man     *manifest
	asked   time.Time     // when it was last asked for
	ahead   time.Duration // the server's clock
	playing map[*stream]Representation
	files   map[fileKey]*file
	failed  map[string]time.Time // by the names of servers
	kept    int                  // bytes of files
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// Open reads the manifest at rawURL and the start of the stream. ctx bounds
// the opening only; Close ends the Reader's requests.
func Open(ctx context.Context, rawURL string, opt *Options) (*Reader, error) {
	r := &Reader{url: rawURL, renew: make(chan struct{}, 1), nudge: make(chan struct{}, 1), playing: map[*stream]Representation{}, files: map[fileKey]*file{}, failed: map[string]time.Time{}}
	if opt != nil {
		r.opt = *opt
	}
	if r.opt.MaxSegment <= 0 {
		r.opt.MaxSegment = DefaultMaxSegment
	}
	if r.opt.IdleTimeout == 0 {
		r.opt.IdleTimeout = DefaultIdleTimeout
	}
	if r.opt.StartSpeed <= 0 {
		r.opt.StartSpeed = DefaultStartSpeed
	}
	r.web = webget.Client{HTTP: r.opt.Client, Header: r.opt.Header, Retry: r.opt.Retry, Idle: r.opt.IdleTimeout}
	r.life, r.cancel = context.WithCancel(context.Background())
	// Until Open returns, ctx can end the Reader's requests.
	stop := context.AfterFunc(ctx, r.cancel)
	err := r.open()
	if !stop() && err == nil {
		err = fmt.Errorf("dash: %w", ctx.Err())
	}
	if err != nil {
		r.Close()
		if ctx.Err() != nil {
			err = fmt.Errorf("dash: %w", ctx.Err())
		}
		return nil, err
	}
	return r, nil
}

// get fetches a part of a file.
func (r *Reader) get(ctx context.Context, p part, limit int64, trace func(int)) (webget.Answer, error) {
	return r.ask(ctx, p, webget.Request{Max: limit, Trace: trace})
}

// wrap makes an error of webget one of this package's.
func wrap(err error) error {
	var status *webget.StatusError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &status):
		return fmt.Errorf("dash: %w", &StatusError{StatusCode: status.StatusCode, Status: status.Status})
	case errors.Is(err, webget.ErrTooLarge):
		return ErrTooLarge
	}
	return fmt.Errorf("dash: %w", err)
}

func (r *Reader) open() error {
	if u, err := url.Parse(r.url); err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: not a web address", ErrFormat)
	}
	if err := r.load(r.life); err != nil {
		return err
	}
	m := r.current()
	r.static = !m.dynamic
	r.offered = m.offered()
	last := m.periods[len(m.periods)-1]
	at := m.periods[0].start
	if m.dynamic {
		r.syncClock(r.life, m)
		var err error
		if at, err = r.liveStart(m); err != nil {
			return err
		}
		from, _ := r.reach(m)
		r.base = max(from, at-maxBack)
	} else {
		r.base = at
	}

	p := m.periods[m.period(at)]
	for _, k := range []media.Kind{media.KindVideo, media.KindAudio} {
		s := &stream{r: r, kind: k, at: at, exact: true, goal: never}
		has, err := s.has(p)
		if err != nil {
			return err
		}
		if has {
			r.streams = append(r.streams, s)
		}
	}
	if len(r.streams) == 0 {
		return errUnsupported("nothing that can be played")
	}
	for i, s := range r.streams {
		if i == 0 || !m.dynamic {
			s.fetch()
		}
	}
	for i, s := range r.streams {
		if m.dynamic && i == 0 {
			// The sound starts where the first segment of the picture
			// begins.
			c, err := s.take()
			if err != nil {
				return noEOF(err)
			}
			r.base = min(r.base, c.start)
			r.begin = c.start - r.base
			for _, o := range r.streams[1:] {
				o.at = c.start
				o.fetch()
			}
			if err := s.begin(c); err != nil {
				return err
			}
		}
		if err := s.fill(); err != nil {
			return noEOF(err)
		}
	}
	if len(r.tracks) == 0 {
		return fmt.Errorf("%w: no tracks", ErrFormat)
	}
	if !m.dynamic {
		end := last.end()
		if last.dur < 0 {
			// The manifest doesn't say; its segments may.
			if n, ok := r.streams[0].rep.known(); ok {
				end = last.start + n
			} else {
				end = r.base
			}
		}
		r.duration = end - r.base
	}
	return nil
}

func noEOF(err error) error {
	if err == io.EOF {
		return fmt.Errorf("%w: nothing to play", ErrFormat)
	}
	return err
}

// offered lists what the manifest has, each once.
func (m *manifest) offered() []Representation {
	var out []Representation
	seen := map[string]bool{}
	for _, p := range m.periods {
		for _, s := range p.sets {
			if s.trick {
				continue
			}
			for _, v := range s.reps {
				key := fmt.Sprint(v.Kind, v.ID, v.Codecs, v.Bandwidth, v.Language, v.Width, v.Height)
				if !seen[key] {
					seen[key] = true
					out = append(out, v.Representation)
				}
			}
		}
	}
	return out
}

// Tracks returns the stream's tracks: the picture and the sound, in the formats
// that they have now; see ReadPacket. Do not change the slice.
func (r *Reader) Tracks() []media.Track { return r.tracks }

// Representations returns the pictures, sounds and subtitles that the manifest
// offered when it was opened.
func (r *Reader) Representations() []Representation { return slices.Clone(r.offered) }

// Playing returns what the packets that ReadPacket returned last are of.
func (r *Reader) Playing() []Representation {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Representation
	for _, s := range r.streams {
		if v, ok := r.playing[s]; ok {
			out = append(out, v)
		}
	}
	return out
}

// Speed returns how fast the stream arrives, in bits per second, as it was
// measured of late, or 0 if it has not been yet.
func (r *Reader) Speed() int64 { return r.meter.speed() }

// maxBack is how far before the place where a live stream begins to play its
// time can count from: some say that they have gone on since 1970.
const maxBack = 24 * time.Hour

// Window returns from when to when Seek can go, by the time that packets have.
// That of a live stream moves on, and ends Options.LiveDelay before its newest
// moment, where it was opened too; that of another one is its Duration.
func (r *Reader) Window() (from, to time.Duration) {
	if r.static {
		return 0, r.duration
	}
	from, to = r.reach(r.current())
	from = max(from-r.base, 0)
	return from, max(to-r.base, from)
}

// Begin returns the time at which the stream began to play: 0, but for a live
// one. Its time counts from the oldest moment that the server had when it was
// opened, or from a day before if it had more.
func (r *Reader) Begin() time.Duration { return r.begin }

// Live reports whether the stream was a live one when it was opened: it has no
// Duration.
func (r *Reader) Live() bool { return !r.static }

// Duration returns how long the stream plays by its manifest, or 0 for a live
// one.
func (r *Reader) Duration() time.Duration { return r.duration }

// ReadPacket returns the packet with the earliest time among what comes next
// of the picture and of the sound, or io.EOF. In a live stream it waits for the
// server to have more. Its Data stays good.
//
// Where a period has no picture or sound in the format of the one before, as
// with advertisements, the error is a *media.FormatChange, which isn't final.
func (r *Reader) ReadPacket() (media.Packet, error) {
	if r.life.Err() != nil {
		return media.Packet{}, fmt.Errorf("dash: the Reader is closed: %w", r.life.Err())
	}
	var next *stream
	for _, s := range r.streams {
		if err := s.fill(); err != nil {
			if err == io.EOF {
				continue
			}
			return media.Packet{}, err
		}
		if next == nil || s.headAt < next.headAt {
			next = s
		}
	}
	if next == nil {
		return media.Packet{}, io.EOF
	}
	for _, o := range next.outs {
		if !o.news || o.id != next.head.Track {
			continue
		}
		o.news = false
		if known := &r.tracks[o.id-1]; known.Codec == o.track.Codec && bytes.Equal(known.CodecPrivate, o.track.CodecPrivate) {
			continue // a Seek has gone back to it
		}
		// Tracks may have given the old slice away.
		r.tracks = slices.Clone(r.tracks)
		r.tracks[o.id-1] = o.track
		return media.Packet{}, &media.FormatChange{Track: o.track}
	}
	p := *next.head
	next.head = nil
	r.mu.Lock()
	r.playing[next] = next.rep.Representation
	r.mu.Unlock()
	return p, nil
}

// Seek moves to the last key frame at or before t, and the sound to the same
// moment. track is not looked at. A t outside of the Window goes to its nearer
// end. In a live stream the server may have dropped an old moment meanwhile:
// then it goes on with the oldest that there is.
func (r *Reader) Seek(track int, t time.Duration) error {
	select {
	case <-r.nudge: // this is what it was for
	default:
	}
	from, to := r.Window()
	if r.static {
		to--
	}
	t = max(min(t, to), from)
	for _, s := range r.streams {
		s.moveTo(r.base + t)
		s.fetch()
	}
	// The sound begins where the picture does.
	main := r.streams[0]
	if err := main.fill(); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	if at := r.base + main.headPTS; at < r.base+t {
		for _, s := range r.streams[1:] {
			s.moveTo(at)
		}
	}
	return nil
}

// Interrupt makes a ReadPacket that waits for the server return an error that
// matches media.ErrInterrupted, or else the next one that has to wait, if no
// Seek comes before it. Nothing is lost: the one after it goes on waiting. So a
// program can Seek at once in a live stream, whose ReadPacket waits most of the
// time.
func (r *Reader) Interrupt() {
	select {
	case r.nudge <- struct{}{}:
	default:
	}
}

// Close ends the requests and makes later reads fail. It returns nil.
func (r *Reader) Close() error {
	r.cancel()
	return nil
}
