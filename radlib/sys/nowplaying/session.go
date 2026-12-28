package nowplaying

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// queueLen is how many commands wait for the dispatcher at most; more
// are dropped.
const queueLen = 32

// inUse is held by the open Session.
var (
	inUseMu sync.Mutex
	inUse   bool
)

// Session is the program's entry in the system's media controls. Its
// methods are safe for concurrent use. Use New to make one.
type Session struct {
	o   Options
	now func() time.Time

	// opMu keeps the order of state changes and the backend calls that
	// show them; it is never held while a callback runs.
	opMu sync.Mutex
	b    backend

	mu        sync.Mutex
	closed    bool
	st        snapshot
	lastTrack uint64
	dirty     change // parts the last apply failed to show

	queue chan command
	stop  chan struct{}
}

// change says which parts of a snapshot a backend must show again.
type change uint8

const (
	chMeta     change = 1 << iota // metadata, art and track (always with chPosition)
	chStatus                      // playback status (always with chPosition)
	chPosition                    // position: a regular report
	chSeeked                      // position: a jump (always with chPosition)
	chShuffle
	chLoop
	chCaps // offered commands
)

// snapshot is what the system is to show.
type snapshot struct {
	meta  Metadata
	art   []byte // meta.Art when it is usable, else nil
	track uint64 // 0: no track
	// pos is the position at posAt; while Playing the system moves it
	// on by itself.
	pos     time.Duration
	posAt   time.Time
	status  Status
	shuffle bool
	loop    Loop
	can     can  // the program's SetCan… choices
	caps    caps // the commands offered: callbacks, can and the track
}

// can holds the SetCan… choices.
type can struct{ next, previous, play, pause, seek bool }

// caps holds the commands the Session offers.
type caps struct {
	play, pause, toggle, stop, next, previous bool
	seek, setPosition, shuffle, loop, raise   bool
}

// position returns the position at t: pos moved on by the time since
// posAt while Playing, at most Length when it is known.
func (st *snapshot) position(t time.Time) time.Duration {
	p := st.pos
	if st.status == Playing {
		if d := t.Sub(st.posAt); d > 0 {
			p = addSat(p, d)
		}
	}
	if st.meta.Length > 0 && p > st.meta.Length {
		p = st.meta.Length
	}
	return p
}

// backend shows a Session in the system's media controls. apply and
// close are called one at a time (under Session.opMu); apply gets a
// copy of the state that it may keep. A backend sends the system's
// commands to Session.command, from any goroutine.
type backend interface {
	apply(st *snapshot, ch change) error
	close() error
}

// cmdKind is a command from the system.
type cmdKind int

const (
	cmdPlay cmdKind = iota
	cmdPause
	cmdPlayPause
	cmdStop
	cmdNext
	cmdPrevious
	cmdSeek         // by d
	cmdSkipForward  // by SkipInterval
	cmdSkipBackward // by -SkipInterval
	cmdSetPosition  // to d in track
	cmdShuffle      // to on
	cmdLoop         // to loop
	cmdRaise
	cmdSync // closes sync: lets tests wait for the commands before it
)

// command is one request from the system, as a backend received it.
type command struct {
	kind  cmdKind
	d     time.Duration
	track uint64
	on    bool
	loop  Loop
	sync  chan struct{}
}

// New registers the session with the system's media controls. ctx
// bounds the set-up. New copies o.
//
// Errors: ErrInUse when a Session is open in this process,
// ErrUnavailable (wrapping the cause) when the system has no media
// session service, ErrInvalidValue for a bad Options.Name or a negative
// Options.SkipInterval, or a backend error.
func New(ctx context.Context, o *Options) (*Session, error) {
	return newSession(ctx, o, newBackend)
}

// newSession is New with the backend's constructor as a parameter, for
// tests.
func newSession(ctx context.Context, o *Options, nb func(context.Context, *Session) (backend, error)) (*Session, error) {
	s := &Session{
		now:   time.Now,
		queue: make(chan command, queueLen),
		stop:  make(chan struct{}),
	}
	if o != nil {
		s.o = *o
		s.o.ArtHeader = o.ArtHeader.Clone()
	}
	if s.o.SkipInterval < 0 {
		return nil, fmt.Errorf("%w: negative SkipInterval", ErrInvalidValue)
	}
	if s.o.SkipInterval == 0 {
		s.o.SkipInterval = DefaultSkipInterval
	}
	s.st.can = can{next: true, previous: true, play: true, pause: true, seek: true}
	s.st.posAt = s.now()
	s.st.caps = s.capsLocked()

	inUseMu.Lock()
	defer inUseMu.Unlock()
	if inUse {
		return nil, ErrInUse
	}
	// opMu orders the setting of s.b before every use of it by
	// callbacks that call the Session.
	s.opMu.Lock()
	defer s.opMu.Unlock()
	go s.dispatch()
	b, err := nb(ctx, s)
	if err != nil {
		// Not waiting for the dispatcher: a callback it runs may wait
		// for opMu.
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stop)
		return nil, err
	}
	s.b = b
	inUse = true
	return s, nil
}

// Close removes the session from the system's media controls and stops
// the callbacks. Close does not wait for them: a callback that is
// running, or about to start, when Close is called may still run after
// Close returns; commands that come later are dropped. After Close a
// new Session can be opened. Calling Close again does nothing.
func (s *Session) Close() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	close(s.stop)
	err := s.b.close()
	inUseMu.Lock()
	inUse = false
	inUseMu.Unlock()
	return err
}

// update changes the state with f and shows the parts named by the
// change it returns. f runs under the lock and returns an error to
// change nothing.
func (s *Session) update(f func(st *snapshot) (change, error)) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	ch, err := f(&s.st)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if c := s.capsLocked(); c != s.st.caps {
		s.st.caps = c
		ch |= chCaps
	}
	// Parts a failed apply did not show go again, so a retry of the
	// same value reaches the system.
	ch |= s.dirty
	if ch == 0 {
		s.mu.Unlock()
		return nil
	}
	st := s.st
	s.mu.Unlock()
	err = s.b.apply(&st, ch)
	s.mu.Lock()
	s.dirty = 0
	if err != nil {
		s.dirty = ch
	}
	s.mu.Unlock()
	return err
}

// reapply shows the parts ch of the state again, for a backend whose
// system changed them without the Session.
func (s *Session) reapply(ch change) {
	_ = s.update(func(*snapshot) (change, error) { return ch, nil })
}

// SetMetadata replaces the current track's description and moves the
// position to 0. The zero Metadata means no track. The Session keeps
// m's slices: do not change them afterwards. Text that is not valid
// UTF-8 has its bad bytes replaced with U+FFFD, and NUL bytes are
// dropped, since the system's strings cannot hold them.
//
// It returns ErrInvalidValue for an unknown Kind, a negative Length or
// TrackNumber, or an ArtURL that is not a valid UTF-8 file://, http://
// or https:// URL, and then changes nothing.
func (s *Session) SetMetadata(m Metadata) error {
	if !m.Kind.valid() {
		return fmt.Errorf("%w: kind %d", ErrInvalidValue, m.Kind)
	}
	if m.Length < 0 || m.TrackNumber < 0 {
		return fmt.Errorf("%w: negative length or track number", ErrInvalidValue)
	}
	if m.ArtURL != "" && (!artScheme(m.ArtURL) || !utf8.ValidString(m.ArtURL) || strings.IndexByte(m.ArtURL, 0) >= 0) {
		return fmt.Errorf("%w: art URL", ErrInvalidValue)
	}
	m.Title, m.Album = cleanText(m.Title), cleanText(m.Album)
	m.Artists, m.AlbumArtists = cleanTexts(m.Artists), cleanTexts(m.AlbumArtists)
	art := usableArt(m.Art)
	return s.update(func(st *snapshot) (change, error) {
		st.meta, st.art = m, art
		st.track = 0
		if !m.empty() {
			s.lastTrack++
			st.track = s.lastTrack
		}
		st.pos, st.posAt = 0, s.now()
		return chMeta | chPosition, nil
	})
}

// SetStatus reports whether the program plays, is paused or stopped.
// It returns ErrInvalidValue for a Status that is not one of the
// constants.
func (s *Session) SetStatus(status Status) error {
	if !status.valid() {
		return fmt.Errorf("%w: status %d", ErrInvalidValue, status)
	}
	return s.update(func(st *snapshot) (change, error) {
		if st.status == status {
			return 0, nil
		}
		t := s.now()
		st.pos, st.posAt = st.position(t), t
		st.status = status
		return chStatus | chPosition, nil
	})
}

// SetPosition reports the playback position in the current track. Call
// it now and then while playing (every few seconds is enough: the
// system moves the position on by itself while the Status is Playing)
// and on every pause. Use Seeked when playback jumped. It returns
// ErrInvalidValue for a negative position.
func (s *Session) SetPosition(pos time.Duration) error {
	return s.setPosition(pos, chPosition)
}

// Seeked reports that playback jumped to pos, for example after
// OnSetPosition or a seek inside the program. On Linux it sends MPRIS's
// Seeked signal; elsewhere it is SetPosition. It returns
// ErrInvalidValue for a negative position.
func (s *Session) Seeked(pos time.Duration) error {
	return s.setPosition(pos, chPosition|chSeeked)
}

func (s *Session) setPosition(pos time.Duration, ch change) error {
	if pos < 0 {
		return fmt.Errorf("%w: negative position", ErrInvalidValue)
	}
	return s.update(func(st *snapshot) (change, error) {
		st.pos, st.posAt = pos, s.now()
		return ch, nil
	})
}

// SetShuffle reports whether the program plays the queue in random
// order.
func (s *Session) SetShuffle(on bool) error {
	return s.update(func(st *snapshot) (change, error) {
		st.shuffle = on
		return chShuffle, nil
	})
}

// SetLoop reports the repeat mode. It returns ErrInvalidValue for a
// Loop that is not one of the constants.
func (s *Session) SetLoop(l Loop) error {
	if !l.valid() {
		return fmt.Errorf("%w: loop %d", ErrInvalidValue, l)
	}
	return s.update(func(st *snapshot) (change, error) {
		st.loop = l
		return chLoop, nil
	})
}

// SetCanGoNext turns the next command off (false) and on again (true),
// for example at the end of a queue. The command is offered only while
// it is on and OnNext is set. It starts on.
func (s *Session) SetCanGoNext(ok bool) error { return s.setCan(func(c *can) { c.next = ok }) }

// SetCanGoPrevious turns the previous command off and on, as
// SetCanGoNext does for next. It starts on.
func (s *Session) SetCanGoPrevious(ok bool) error {
	return s.setCan(func(c *can) { c.previous = ok })
}

// SetCanPlay turns the play command off and on, for example while
// nothing is queued. It starts on.
func (s *Session) SetCanPlay(ok bool) error { return s.setCan(func(c *can) { c.play = ok }) }

// SetCanPause turns the pause command off and on, for example for a
// live stream. It starts on.
func (s *Session) SetCanPause(ok bool) error { return s.setCan(func(c *can) { c.pause = ok }) }

// SetCanSeek turns seeking and jumping to a position off and on. It
// starts on.
func (s *Session) SetCanSeek(ok bool) error { return s.setCan(func(c *can) { c.seek = ok }) }

func (s *Session) setCan(f func(*can)) error {
	return s.update(func(st *snapshot) (change, error) {
		old := st.can
		f(&st.can)
		if st.can == old {
			return 0, nil
		}
		return chCaps, nil
	})
}

// capsLocked works out the commands offered.
func (s *Session) capsLocked() caps {
	o, st := &s.o, &s.st
	c := caps{
		play:        st.can.play && (o.OnPlay != nil || o.OnPlayPause != nil),
		pause:       st.can.pause && (o.OnPause != nil || o.OnPlayPause != nil),
		stop:        o.OnStop != nil,
		next:        st.can.next && o.OnNext != nil,
		previous:    st.can.previous && o.OnPrevious != nil,
		setPosition: st.can.seek && o.OnSetPosition != nil && st.track != 0 && st.meta.Length > 0,
		shuffle:     o.OnShuffle != nil,
		loop:        o.OnLoop != nil,
		raise:       o.OnRaise != nil,
	}
	c.toggle = (c.play || c.pause) && (o.OnPlayPause != nil || (o.OnPlay != nil && o.OnPause != nil))
	c.seek = st.can.seek && (o.OnSeek != nil || c.setPosition)
	return c
}

// command queues a request from the system for the dispatcher. It never
// blocks: when the queue is full the request is dropped and command
// returns false.
func (s *Session) command(c command) bool {
	select {
	case s.queue <- c:
		return true
	default:
		return false
	}
}

// initial returns the state for a backend to show when it starts.
func (s *Session) initial() snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// currentTrack returns the current track's number, 0 for none.
func (s *Session) currentTrack() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.track
}

// dispatch runs the callbacks, one at a time, until stop is closed.
func (s *Session) dispatch() {
	for {
		select {
		case <-s.stop:
			return
		case c := <-s.queue:
			if c.kind == cmdSync {
				close(c.sync)
				continue
			}
			if f := s.resolve(c); f != nil && !s.isClosed() {
				f()
			}
		}
	}
}

// resolve turns a command into the call to make, from the state now, or
// nil to drop it.
func (s *Session) resolve(c command) func() {
	o := &s.o
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	st := &s.st
	cp := st.caps
	switch c.kind {
	case cmdPlay:
		if !cp.play {
			return nil
		}
		if o.OnPlay != nil {
			return o.OnPlay
		}
		if st.status != Playing {
			return o.OnPlayPause
		}
	case cmdPause:
		if !cp.pause {
			return nil
		}
		if o.OnPause != nil {
			return o.OnPause
		}
		if st.status == Playing {
			return o.OnPlayPause
		}
	case cmdPlayPause:
		if !cp.toggle {
			return nil
		}
		playing := st.status == Playing
		switch {
		case playing && !cp.pause, !playing && !cp.play:
			return nil
		case o.OnPlayPause != nil:
			return o.OnPlayPause
		case playing:
			return o.OnPause
		default:
			return o.OnPlay
		}
	case cmdStop:
		if cp.stop {
			return o.OnStop
		}
	case cmdNext:
		if cp.next {
			return o.OnNext
		}
	case cmdPrevious:
		if cp.previous {
			return o.OnPrevious
		}
	case cmdSeek, cmdSkipForward, cmdSkipBackward:
		d := c.d
		switch c.kind {
		case cmdSkipForward:
			d = o.SkipInterval
		case cmdSkipBackward:
			d = -o.SkipInterval
		}
		return s.seekLocked(d)
	case cmdSetPosition:
		if !cp.setPosition || c.track != st.track || c.d < 0 || c.d > st.meta.Length {
			return nil
		}
		pos := c.d
		return func() { o.OnSetPosition(pos) }
	case cmdShuffle:
		if cp.shuffle {
			on := c.on
			return func() {
				o.OnShuffle(on)
				_ = s.SetShuffle(on)
			}
		}
	case cmdLoop:
		if cp.loop && c.loop.valid() {
			l := c.loop
			return func() {
				o.OnLoop(l)
				_ = s.SetLoop(l)
			}
		}
	case cmdRaise:
		if cp.raise {
			return o.OnRaise
		}
	}
	return nil
}

// seekLocked resolves a seek by d.
func (s *Session) seekLocked(d time.Duration) func() {
	o, st := &s.o, &s.st
	if !st.caps.seek || d == 0 {
		return nil
	}
	if o.OnSeek != nil {
		return func() { o.OnSeek(d) }
	}
	// Only OnSetPosition: seek from the position reported.
	target := addSat(st.position(s.now()), d)
	target = max(target, 0)
	if target > st.meta.Length {
		if st.caps.next {
			return o.OnNext
		}
		return nil
	}
	return func() { o.OnSetPosition(target) }
}

// addSat returns a+b, saturating instead of overflowing.
func addSat(a, b time.Duration) time.Duration {
	c := a + b
	switch {
	case b > 0 && c < a:
		return math.MaxInt64
	case b < 0 && c > a:
		return math.MinInt64
	}
	return c
}

// cleanText returns s as valid UTF-8 without NUL bytes, which D-Bus
// and WinRT strings cannot hold: bad bytes become U+FFFD and NULs are
// dropped. Tags read from files often hold Latin-1 bytes.
func cleanText(s string) string {
	if utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 {
		return s
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// cleanTexts is cleanText for a list; it copies the list only when an
// entry changes.
func cleanTexts(l []string) []string {
	for _, s := range l {
		if cleanText(s) != s {
			out := make([]string, len(l))
			for j := range l {
				out[j] = cleanText(l[j])
			}
			return out
		}
	}
	return l
}

// artScheme reports whether u is a file://, http:// or https:// URL.
func artScheme(u string) bool {
	scheme, _, ok := strings.Cut(u, "://")
	if !ok {
		return false
	}
	switch strings.ToLower(scheme) {
	case "file", "http", "https":
		return true
	}
	return false
}

// usableArt returns b when it is an image of a known format within
// DefaultMaxArtBytes, else nil.
func usableArt(b []byte) []byte {
	if artType(b) == "" {
		return nil
	}
	return b
}

// artType returns the MIME type of an image Art may hold, or "".
func artType(b []byte) string {
	if len(b) == 0 || len(b) > DefaultMaxArtBytes {
		return ""
	}
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return t
	}
	return ""
}

// artExt returns the file name extension for an image of MIME type t.
func artExt(t string) string {
	switch t {
	case "image/jpeg":
		return ".jpg"
	case "image/png", "image/gif", "image/webp", "image/bmp":
		return "." + strings.TrimPrefix(t, "image/")
	}
	return ""
}
