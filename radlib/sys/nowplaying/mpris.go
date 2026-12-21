//go:build !windows && !darwin

package nowplaying

// The MPRIS backend for Linux and the BSDs, over sys/mpris.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/mpris"
)

type mprisBackend struct {
	bus *dbus.Client
	p   *mpris.Player

	// Parts whose last apply failed. sys/mpris stores a value before it
	// sends PropertiesChanged, so after a failed send the same value is
	// "unchanged" to it; these parts are sent again by hand.
	failed change

	// The cover file written for the current track's Art.
	artPath string
	artData []byte
}

func newBackend(ctx context.Context, s *Session) (backend, error) {
	o := &s.o
	name := o.Name
	if name == "" {
		name = programName()
	}
	// D-Bus strings must be valid UTF-8 without NUL; the bus daemon
	// drops a client that sends anything else.
	mo := &mpris.Options{Identity: cleanText(o.Identity), DesktopEntry: cleanText(o.DesktopEntry)}
	if mo.Identity == "" {
		mo.Identity = name
	}
	send := func(k cmdKind) func() { return func() { s.command(command{kind: k}) } }
	if o.OnPlay != nil || o.OnPlayPause != nil {
		mo.OnPlay = send(cmdPlay)
	}
	if o.OnPause != nil || o.OnPlayPause != nil {
		mo.OnPause = send(cmdPause)
	}
	if o.OnPlayPause != nil || (o.OnPlay != nil && o.OnPause != nil) {
		mo.OnPlayPause = send(cmdPlayPause)
	}
	if o.OnStop != nil {
		mo.OnStop = send(cmdStop)
	}
	if o.OnNext != nil {
		mo.OnNext = send(cmdNext)
	}
	if o.OnPrevious != nil {
		mo.OnPrevious = send(cmdPrevious)
	}
	if o.OnRaise != nil {
		mo.OnRaise = send(cmdRaise)
	}
	if o.OnSeek != nil || o.OnSetPosition != nil {
		mo.OnSeek = func(d time.Duration) { s.command(command{kind: cmdSeek, d: d}) }
	}
	if o.OnSetPosition != nil {
		mo.OnSetPosition = func(id string, pos time.Duration) {
			track, err := strconv.ParseUint(id, 10, 64)
			if err == nil {
				s.command(command{kind: cmdSetPosition, track: track, d: pos})
			}
		}
	}
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	mo.Bus = bus
	// sys/mpris takes the new value after OnShuffle or OnLoop returns; a
	// dropped request puts the Session's back once it has (see
	// revertAfterSet). At most one revert per part runs, so a flood of
	// Set calls from a bus peer starts no more goroutines.
	rv := &reverter{}
	revert := func(ch change) {
		if rv.request(ch) {
			go revertAfterSet(bus, s, ch, rv)
		}
	}
	if o.OnShuffle != nil {
		mo.OnShuffle = func(on bool) {
			if !s.command(command{kind: cmdShuffle, on: on}) {
				revert(chShuffle)
			}
		}
	}
	if o.OnLoop != nil {
		mo.OnLoop = func(l mpris.Loop) {
			if !s.command(command{kind: cmdLoop, loop: fromMPRISLoop(l)}) {
				revert(chLoop)
			}
		}
	}
	p, err := mpris.New(ctx, name, mo)
	if errors.Is(err, mpris.ErrNameTaken) {
		// Another copy of the program: MPRIS's instance suffix.
		mo.Unique = true
		p, err = mpris.New(ctx, name, mo)
	}
	if err != nil {
		bus.Close()
		if errors.Is(err, mpris.ErrInvalidName) {
			return nil, fmt.Errorf("%w: name %q", ErrInvalidValue, name)
		}
		return nil, fmt.Errorf("nowplaying: %w", err)
	}
	mb := &mprisBackend{bus: bus, p: p}
	st := s.initial()
	if err := mb.apply(&st, chCaps); err != nil {
		mb.close()
		return nil, err
	}
	return mb, nil
}

// programName returns the executable's name made valid as an MPRIS
// player name.
func programName() string {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	return mprisName(filepath.Base(exe))
}

// mprisName turns s into a valid MPRIS player name: one element, other
// bytes changed to '_', '_' before a leading digit, "radlib" for empty.
func mprisName(s string) string {
	s = strings.TrimSuffix(s, ".exe")
	if len(s) > 100 {
		s = s[:100]
	}
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			b[i] = '_'
		}
	}
	if len(b) == 0 {
		return "radlib"
	}
	if b[0] >= '0' && b[0] <= '9' {
		return "_" + string(b)
	}
	return string(b)
}

func (m *mprisBackend) apply(st *snapshot, ch change) error {
	var errs []error
	failed := m.failed &^ ch // parts not tried now stay failed
	try := func(part change, err error) {
		if err != nil {
			failed |= part
			errs = append(errs, err)
		}
	}
	// resent sends props by hand for a part that failed last time and
	// that sys/mpris now finds unchanged.
	resent := func(part change, props map[string]any) error {
		if m.failed&part == 0 {
			return nil
		}
		return m.bus.EmitPropertiesChanged(mpris.ObjectPath, mprisPlayerIface, props, nil)
	}
	if ch&chCaps != 0 {
		// The commands the Session offers, so the desktop shows no
		// control that the Session would drop (a seek bar for a track
		// without a length, say). Each is on only with its sys/mpris
		// callback set, so sys/mpris shows exactly these values.
		err := errors.Join(
			m.p.SetCanGoNext(st.caps.next),
			m.p.SetCanGoPrevious(st.caps.previous),
			m.p.SetCanPlay(st.caps.play),
			m.p.SetCanPause(st.caps.pause),
			m.p.SetCanSeek(st.caps.seek))
		if err == nil {
			err = resent(chCaps, map[string]any{
				"CanGoNext":     st.caps.next,
				"CanGoPrevious": st.caps.previous,
				"CanPlay":       st.caps.play,
				"CanPause":      st.caps.pause,
				"CanSeek":       st.caps.seek,
			})
		}
		try(chCaps, err)
	}
	if ch&chMeta != 0 {
		try(chMeta, m.setMetadata(st)) // always sent
	}
	if ch&chStatus != 0 {
		err := m.p.SetStatus(toMPRISStatus(st.status))
		if err == nil {
			err = resent(chStatus, map[string]any{"PlaybackStatus": string(toMPRISStatus(st.status))})
		}
		try(chStatus, err)
	}
	if ch&chPosition != 0 {
		// Seeked is always sent; Position has no signal.
		// The position now: a retry of a failed send comes later.
		pos := st.position(time.Now())
		if ch&chSeeked != 0 {
			try(chPosition, m.p.Seeked(pos))
		} else {
			try(chPosition, m.p.SetPosition(pos))
		}
	}
	if ch&chShuffle != 0 {
		err := m.p.SetShuffle(st.shuffle)
		if err == nil {
			err = resent(chShuffle, map[string]any{"Shuffle": st.shuffle})
		}
		try(chShuffle, err)
	}
	if ch&chLoop != 0 {
		l := toMPRISLoop(st.loop)
		err := m.p.SetLoop(l)
		if err == nil {
			err = resent(chLoop, map[string]any{"LoopStatus": string(l)})
		}
		try(chLoop, err)
	}
	m.failed = failed
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	return nil
}

// fromHandler reports whether err is an error reply that only a
// sys/dbus handler sends, never the bus daemon.
func fromHandler(err error) bool {
	var ce *dbus.CallError
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Name {
	case dbus.ErrNameInvalidArgs, dbus.ErrNamePropertyReadOnly,
		dbus.ErrNameUnknownInterface, dbus.ErrNameUnknownMethod,
		dbus.ErrNameUnknownObject, dbus.ErrNameUnknownProperty:
		return true
	}
	return false
}

// mprisPlayerIface is the MPRIS player interface that sys/mpris exports.
const mprisPlayerIface = "org.mpris.MediaPlayer2.Player"

// revertAfterSet shows the Session's part ch again after a dropped
// shuffle or repeat request. sys/mpris stores the desktop's value only
// after the callback returns, on the bus's handler goroutine, which
// serves calls one at a time in order; a call to our own player is
// answered after that, so once our handler answers the value can be put
// back. A success or an error that only our handler sends counts; any
// other error (the queue full, a refusal by the bus daemon, a timeout)
// is tried again, with backoff, for up to a minute, so a revert does
// not run before the store and get lost. After that the value is put
// back anyway, and nothing is done once the bus closes.
//
// A request dropped while the revert runs makes it run once more (rv),
// with a call that is answered after that request's store.
func revertAfterSet(bus *dbus.Client, s *Session, ch change, rv *reverter) {
	for {
		if !probeSelf(bus) {
			rv.finish(ch, true)
			return // the bus closed
		}
		s.reapply(ch)
		if !rv.finish(ch, false) {
			return
		}
	}
}

// probeSelf calls our own player and returns once our handler has
// answered (true), or false when the bus closes. Failures that say
// nothing about the handler goroutine (the queue full, a refusal by the
// bus daemon, a timeout) are tried again, with backoff, for up to a
// minute; after that it returns true anyway.
func probeSelf(bus *dbus.Client) bool {
	wait := 10 * time.Millisecond
	end := time.Now().Add(time.Minute)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := bus.GetProperty(ctx, bus.Name(), mpris.ObjectPath, mprisPlayerIface, "PlaybackStatus")
		cancel()
		if err == nil || fromHandler(err) || time.Now().After(end) {
			return true
		}
		select {
		case <-bus.Done():
			return false
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Second)
	}
}

// reverter keeps at most one revert per part running.
type reverter struct {
	mu             sync.Mutex
	pending, again change
}

// request reports whether a revert of ch must start; if one runs, it is
// told to run once more.
func (r *reverter) request(ch change) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pending&ch != 0 {
		r.again |= ch
		return false
	}
	r.pending |= ch
	return true
}

// finish reports whether the revert of ch must run once more; when not
// (or when stop is set), the part is free again.
func (r *reverter) finish(ch change, stop bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.again&ch != 0 && !stop {
		r.again &^= ch
		return true
	}
	r.pending &^= ch
	r.again &^= ch
	return false
}

func (m *mprisBackend) setMetadata(st *snapshot) error {
	md := &st.meta
	mm := mpris.Metadata{
		Title:        md.Title,
		Album:        md.Album,
		Artists:      md.Artists,
		AlbumArtists: md.AlbumArtists,
		Length:       md.Length,
		TrackNumber:  int32(min(md.TrackNumber, math.MaxInt32)),
		ArtURL:       md.ArtURL,
	}
	if st.track != 0 {
		mm.TrackID = strconv.FormatUint(st.track, 10)
	}
	old := m.artPath
	switch {
	case st.art == nil:
		m.artPath, m.artData = "", nil
	case bytes.Equal(st.art, m.artData) && m.artPath != "":
		// Same cover as the last track: keep its file.
	default:
		m.artPath, m.artData = "", nil
		if p, err := writeArt(st.art); err == nil {
			m.artPath, m.artData = p, st.art
		}
	}
	if m.artPath != "" {
		mm.ArtURL = (&url.URL{Scheme: "file", Path: m.artPath}).String()
	}
	err := m.p.SetMetadata(mm)
	if old != "" && old != m.artPath {
		os.Remove(old)
	}
	return err
}

func (m *mprisBackend) close() error {
	err := m.p.Close()
	if cerr := m.bus.Close(); err == nil && !errors.Is(cerr, dbus.ErrClosed) {
		err = cerr
	}
	if m.artPath != "" {
		os.Remove(m.artPath)
		m.artPath, m.artData = "", nil
	}
	if err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	return nil
}

// writeArt writes a cover image to a new file of mode 0600 in artDir
// and returns its path.
func writeArt(b []byte) (string, error) {
	dir, err := artDir()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "radlib-nowplaying-*"+artExt(artType(b)))
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// artDir returns the folder for cover files: $XDG_RUNTIME_DIR (in a
// Flatpak its app/<id> folder, which the host sees at the same path),
// else a folder of mode 0700 in the user cache folder.
func artDir() (string, error) {
	if rt := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(rt) {
		if id := os.Getenv("FLATPAK_ID"); id != "" {
			d := filepath.Join(rt, "app", id)
			if !strings.ContainsAny(id, `/\`) && id != "." && id != ".." && isDir(d) {
				return d, nil
			}
		}
		if isDir(rt) {
			return rt, nil
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(cache, "radlib-nowplaying")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func toMPRISStatus(s Status) mpris.Status {
	switch s {
	case Playing:
		return mpris.Playing
	case Paused:
		return mpris.Paused
	}
	return mpris.Stopped
}

func toMPRISLoop(l Loop) mpris.Loop {
	switch l {
	case LoopTrack:
		return mpris.LoopTrack
	case LoopPlaylist:
		return mpris.LoopPlaylist
	}
	return mpris.LoopNone
}

func fromMPRISLoop(l mpris.Loop) Loop {
	switch l {
	case mpris.LoopTrack:
		return LoopTrack
	case mpris.LoopPlaylist:
		return LoopPlaylist
	}
	return LoopNone
}
