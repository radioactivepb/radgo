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
// a few segments behind like others. Where there are several addresses for the
// same segments, the first is used.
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
// a time; the other methods can be called at any time.
type Reader struct {
	opt    Options
	web    webget.Client
	meter  meter
	life   context.Context
	cancel context.CancelFunc

	static   bool
	duration time.Duration
	base     time.Duration // the stream's time that is the Reader's 0
	tracks   []media.Track
	streams  []*stream
	offered  []Representation

	soundRate atomic.Int64 // bits per second of the sound

	renew chan struct{} // has a token while the manifest is fetched again

	mu      sync.Mutex
	url     string // where the manifest is
	man     *manifest
	asked   time.Time     // when it was last asked for
	ahead   time.Duration // the server's clock
	playing map[*stream]Representation
	files   map[fileKey]*file
	kept    int // bytes of files
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// Open reads the manifest at rawURL and the start of the stream. ctx bounds
// the opening only; Close ends the Reader's requests.
func Open(ctx context.Context, rawURL string, opt *Options) (*Reader, error) {
	r := &Reader{url: rawURL, renew: make(chan struct{}, 1), playing: map[*stream]Representation{}, files: map[fileKey]*file{}}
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
	a, err := r.web.Get(ctx, webget.Request{URL: p.url, Off: p.off, Length: p.length, Max: limit, Trace: trace})
	return a, wrap(err)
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
	}
	r.base = at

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
			// Time counts from where the first segment begins, and the
			// sound starts there.
			c, err := s.take()
			if err != nil {
				return noEOF(err)
			}
			r.base = c.start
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

// Tracks returns the stream's tracks: the picture and the sound. Do not change
// the slice.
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

// Live reports whether the stream was a live one when it was opened: it has no
// Duration and cannot Seek.
func (r *Reader) Live() bool { return !r.static }

// Duration returns how long the stream plays by its manifest, or 0 for a live
// one.
func (r *Reader) Duration() time.Duration { return r.duration }

// ReadPacket returns the packet with the earliest time among what comes next
// of the picture and of the sound, or io.EOF. In a live stream it waits for the
// server to have more. Its Data stays good.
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
	p := *next.head
	next.head = nil
	r.mu.Lock()
	r.playing[next] = next.rep.Representation
	r.mu.Unlock()
	return p, nil
}

// Seek moves to the last key frame at or before t, and the sound to the same
// moment. track is not looked at. Live streams cannot seek.
func (r *Reader) Seek(track int, t time.Duration) error {
	if r.Live() {
		return errUnsupported("a live stream cannot seek")
	}
	t = max(min(t, r.duration-1), 0)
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

// Close ends the requests and makes later reads fail. It returns nil.
func (r *Reader) Close() error {
	r.cancel()
	return nil
}
