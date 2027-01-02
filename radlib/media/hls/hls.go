// Package hls plays HTTP Live Streaming (RFC 8216): the .m3u8 playlists
// that name a video's segments, transport streams or fragmented MP4, on a
// web server.
//
//	r, err := hls.Open(ctx, "https://example.org/film/master.m3u8", nil)
//	if err != nil { … }
//	defer r.Close()
//	for {
//		p, err := r.ReadPacket()
//		…
//	}
//
// Reader is a media.Demuxer and a media.Seeker, and gives packets as the
// MP4 and transport stream readers do. From a master playlist it takes one
// variant (the best within Options' limits) and, where the sound is kept
// apart, one of its audio renditions; the packets of both come in the order
// of their times. Live streams are followed as they grow, and Seek goes back
// within what the server still lists (see Window). Segments that are
// encrypted with AES-128 and a key that the playlist names are decrypted.
// Streams protected by DRM (SAMPLE-AES, FairPlay, Widevine) are refused.
// There is no change of variant while playing: to change, open again.
//
// Times start at 0 at the first segment that is played. Those of a live
// stream count from the oldest segment that the server listed when it was
// opened, as media/dash's do: it begins to play at Begin, near the newest.
//
// # Status
//
// Experimental: new in 1.3.
package hls

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/webget"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// Errors the package returns, possibly wrapped.
var (
	ErrFormat = errors.New("hls: malformed stream")
	// ErrTooLarge is for data over the limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("hls: too large", media.ErrTooLarge)
	// ErrUnsupported matches media.ErrUnsupported.
	ErrUnsupported = errs.Kind("hls: unsupported stream", media.ErrUnsupported)
	// ErrProtected is for streams protected by DRM. It matches
	// ErrUnsupported.
	ErrProtected = errs.Kind("hls: the stream is protected", ErrUnsupported)
)

// StatusError is a status that the server answered with and that is not
// worth another try.
type StatusError struct {
	StatusCode int
	Status     string
}

func (e *StatusError) Error() string { return "server answered " + e.Status }

// Defaults for Options.
const (
	DefaultMaxSegment  = 256 << 20
	DefaultIdleTimeout = time.Minute
)

// Options configure Open. A nil *Options means all defaults.
type Options struct {
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client
	// Header holds extra request header fields, sent with every request,
	// those for keys and for other hosts that the playlists name included:
	// put tokens that only one host may see in Client's Transport instead.
	Header http.Header
	// Retry is the retry policy of each request; nil means net/retry's
	// defaults.
	Retry *retry.Options

	// MaxBandwidth and MaxHeight bound the variant that is taken; zero
	// means no bound. The best one within them is taken, or the smallest if
	// none is. Choose, if set, decides instead: it returns an index.
	MaxBandwidth int64
	MaxHeight    int
	Choose       func([]Variant) int
	// Language is the sound to take where there are several, as the
	// playlist names it, such as "en". Without a match the playlist's
	// default is taken.
	Language string

	// MaxSegment bounds one segment, which is held in memory; zero means
	// DefaultMaxSegment.
	MaxSegment int64
	// IdleTimeout is how long a request may wait for the server's next
	// bytes; zero means DefaultIdleTimeout, negative no limit.
	IdleTimeout time.Duration
}

// Reader plays one stream. Its methods must not be called concurrently, except
// Close, Interrupt, Window and Begin.
type Reader struct {
	c          client
	maxSegment int64
	life       context.Context
	cancel     context.CancelFunc

	variants   []Variant
	chosen     int
	renditions []Rendition

	streams []*stream // the variant, then the sound kept apart
	tracks  []media.Track
	keys    map[string][]byte

	live  bool          // it was still growing when it was opened
	begin time.Duration // see Begin
	nudge chan struct{} // has a token after Interrupt
	mu    sync.Mutex    // of span
	span  span
}

// span is what Window needs of the variant's playlist.
type span struct {
	first, edge, end time.Duration // of the oldest segment, of where to play, and of the newest's end
	margin, target   time.Duration // the oldest segment's length, and the playlist's target
	ended, keeps     bool          // it grows no more; it drops no segments
	seen             time.Time     // when the server last showed it
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// Open reads the playlists at rawURL and the start of the stream. ctx bounds
// the opening only; Close ends the Reader's requests.
func Open(ctx context.Context, rawURL string, opt *Options) (*Reader, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.MaxSegment <= 0 {
		o.MaxSegment = DefaultMaxSegment
	}
	if o.IdleTimeout == 0 {
		o.IdleTimeout = DefaultIdleTimeout
	}
	r := &Reader{
		c:          client{webget.Client{HTTP: o.Client, Header: o.Header, Retry: o.Retry, Idle: o.IdleTimeout}},
		maxSegment: o.MaxSegment,
		chosen:     -1,
		keys:       map[string][]byte{},
		nudge:      make(chan struct{}, 1),
	}
	r.life, r.cancel = context.WithCancel(context.Background())
	// Until Open returns, ctx can end the Reader's requests.
	stop := context.AfterFunc(ctx, r.cancel)
	err := r.open(rawURL, &o)
	if !stop() && err == nil {
		err = fmt.Errorf("hls: %w", ctx.Err())
	}
	if err != nil {
		r.cancel()
		if ctx.Err() != nil {
			err = fmt.Errorf("hls: %w", ctx.Err())
		}
		return nil, err
	}
	return r, nil
}

// load fetches and reads the playlist at rawURL.
func (r *Reader) load(ctx context.Context, rawURL string) (*playlist, error) {
	data, from, err := r.c.get(ctx, rawURL, 0, -1, maxPlaylist)
	if err != nil {
		return nil, err
	}
	return parsePlaylist(strings.NewReader(string(data)), from)
}

func (r *Reader) open(rawURL string, o *Options) error {
	if u, err := url.Parse(rawURL); err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: not a web address", ErrFormat)
	}
	top, err := r.load(r.life, rawURL)
	if err != nil {
		return err
	}
	main := top
	var sound *Rendition
	if len(top.variants) > 0 {
		r.variants, r.renditions = top.variants, top.renditions
		r.chosen = choose(top.variants, o)
		if r.chosen < 0 || r.chosen >= len(top.variants) {
			return fmt.Errorf("%w: no such variant", ErrUnsupported)
		}
		v := top.variants[r.chosen]
		if main, err = r.load(r.life, v.URL); err != nil {
			return err
		}
		sound = chooseSound(top.renditions, v.Audio, o.Language)
		rawURL = v.URL
	}
	if len(main.segments) == 0 {
		return fmt.Errorf("%w: a playlist without segments", ErrFormat)
	}
	video := &stream{r: r, url: rawURL, list: main, loaded: time.Now()}
	r.live = !main.ended
	r.begin = video.begin()
	r.streams = []*stream{video}
	if sound != nil && sound.URL != "" {
		list, err := r.load(r.life, sound.URL)
		if err != nil {
			return err
		}
		if len(list.segments) == 0 {
			return fmt.Errorf("%w: a playlist without segments", ErrFormat)
		}
		s := &stream{r: r, url: sound.URL, list: list, rendition: sound, loaded: time.Now()}
		s.begin()
		r.streams = append(r.streams, s)
	}
	video.note()
	for _, s := range r.streams {
		if err := s.fill(); err != nil {
			if err == io.EOF {
				err = fmt.Errorf("%w: nothing to play", ErrFormat)
			}
			return err
		}
	}
	if len(r.tracks) == 0 {
		return fmt.Errorf("%w: no tracks", ErrFormat)
	}
	return nil
}

// choose returns the index of the variant to play.
func choose(vs []Variant, o *Options) int {
	if o.Choose != nil {
		return o.Choose(slices.Clone(vs))
	}
	best, small := -1, 0
	for i, v := range vs {
		if v.Bandwidth < vs[small].Bandwidth {
			small = i
		}
		if o.MaxBandwidth > 0 && v.Bandwidth > o.MaxBandwidth || o.MaxHeight > 0 && v.Height > o.MaxHeight {
			continue
		}
		if best < 0 || v.Height > vs[best].Height || v.Height == vs[best].Height && v.Bandwidth > vs[best].Bandwidth {
			best = i
		}
	}
	if best < 0 {
		return small
	}
	return best
}

// chooseSound returns the rendition of group to hear, or nil.
func chooseSound(all []Rendition, group, language string) *Rendition {
	var best *Rendition
	rank := -1
	for _, m := range all {
		if m.Type != "AUDIO" || m.Group != group || group == "" {
			continue
		}
		n := 0
		switch {
		case language != "" && strings.EqualFold(m.Language, language):
			n = 3
		case m.Default:
			n = 2
		case m.Autoselect:
			n = 1
		}
		if n > rank {
			best, rank = &m, n
		}
	}
	return best
}

// Tracks returns the stream's tracks. Do not change the slice. Where the
// stream changes partway, as at an inserted advertisement, the setup of a
// track can change with it.
func (r *Reader) Tracks() []media.Track { return r.tracks }

// Variants returns what a master playlist offers, and Chosen which of them
// plays: -1 if the address was a media playlist.
func (r *Reader) Variants() []Variant { return r.variants }

// Chosen returns the index of the variant that plays, or -1.
func (r *Reader) Chosen() int { return r.chosen }

// Renditions returns the other sound and the subtitles that a master
// playlist offers.
func (r *Reader) Renditions() []Rendition { return r.renditions }

// Live reports whether the stream is still growing: it has no Duration, and
// Seek goes only within Window.
func (r *Reader) Live() bool { return !r.streams[0].list.ended }

// Duration returns how long the stream plays by its playlist, or 0 for a
// live one.
func (r *Reader) Duration() time.Duration {
	if r.Live() {
		return 0
	}
	last := r.streams[0].list.segments[len(r.streams[0].list.segments)-1]
	return last.start + last.dur
}

// ReadPacket returns the packet with the earliest time among what comes next
// of the variant and of its sound, or io.EOF. In a live stream it waits for
// the server to add segments.
func (r *Reader) ReadPacket() (media.Packet, error) {
	if r.life.Err() != nil {
		return media.Packet{}, fmt.Errorf("hls: the Reader is closed: %w", r.life.Err())
	}
	var next *stream
	for _, s := range r.streams {
		if err := s.fill(); err != nil {
			if err == io.EOF {
				continue
			}
			return media.Packet{}, err
		}
		if next == nil || s.at < next.at {
			next = s
		}
	}
	if next == nil {
		return media.Packet{}, io.EOF
	}
	p := *next.head
	next.head = nil
	return p, nil
}

// Window returns from when to when Seek can go: the whole of a stream that had
// ended when it was opened. For a live one it is what the server lists, up to
// where a player begins, three target durations before the end; while nobody
// reads packets it moves on with time, as the server does.
//
// Experimental: new in 1.6.
func (r *Reader) Window() (from, to time.Duration) {
	r.mu.Lock()
	s := r.span
	r.mu.Unlock()
	if s.ended {
		return s.first, s.end
	}
	stale := max(time.Since(s.seen)-s.target, 0)
	from, to = s.first, s.edge+stale
	if !s.keeps {
		from += stale + s.margin // the oldest may be gone before it is asked for
	}
	return min(from, to), to
}

// Begin returns where the stream begins to play: 0, but for a live one.
//
// Experimental: new in 1.6.
func (r *Reader) Begin() time.Duration { return r.begin }

// Interrupt makes a ReadPacket that waits for the server return an error that
// matches media.ErrInterrupted, or else the next one that has to wait, if no
// Seek comes before it. Nothing is lost: the one after it goes on waiting. So a
// program can Seek at once in a live stream, whose ReadPacket waits most of the
// time.
//
// Experimental: new in 1.6.
func (r *Reader) Interrupt() {
	select {
	case r.nudge <- struct{}{}:
	default:
	}
}

// Seek moves to the start of the segment that holds t: segments begin with a
// picture that decoding can begin with. track is not looked at. In a live
// stream t is brought within Window.
func (r *Reader) Seek(track int, t time.Duration) error {
	select {
	case <-r.nudge: // this is what it was for
	default:
	}
	if r.live {
		// What the server has now, after a pause.
		for _, s := range r.streams {
			s.refresh()
		}
		from, to := r.Window()
		t = max(min(t, to), from)
	}
	main := r.streams[0]
	i := main.index(t)
	for n, s := range r.streams {
		if n == 0 {
			s.moveTo(i)
		} else {
			s.moveTo(s.index(main.list.segments[i].start))
		}
	}
	return nil
}

// Close ends the requests and makes later reads fail. It returns nil.
func (r *Reader) Close() error {
	r.cancel()
	return nil
}
