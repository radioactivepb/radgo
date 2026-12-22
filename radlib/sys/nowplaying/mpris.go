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
	"time"

	"git.radon.win/radon/radgo/radlib/internal/sandbox"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/mpris"
)

type mprisBackend struct {
	bus *dbus.Client
	p   *mpris.Player

	// The cover file written for the current track's Art.
	artPath string
	artData []byte
}

// errBusy is the answer to a request that the Session dropped.
var errBusy = &dbus.CallError{Name: dbus.ErrNameLimitsExceeded, Message: "nowplaying: too many requests waiting"}

func newBackend(ctx context.Context, s *Session) (backend, error) {
	o := &s.o
	name := o.Name
	if name == "" {
		name = programName()
	}
	// D-Bus strings are valid UTF-8 without NUL; sys/dbus refuses one
	// with a NUL.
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
	// A request dropped because the queue is full is refused, so the
	// desktop keeps showing the Session's value.
	if o.OnShuffle != nil {
		mo.OnSetShuffle = func(on bool) error {
			if !s.command(command{kind: cmdShuffle, on: on}) {
				return errBusy
			}
			return nil
		}
	}
	if o.OnLoop != nil {
		mo.OnSetLoop = func(l mpris.Loop) error {
			if !s.command(command{kind: cmdLoop, loop: fromMPRISLoop(l)}) {
				return errBusy
			}
			return nil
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

// apply shows the parts ch. sys/mpris sends a value that did not reach the
// bus last time again when it is set again.
func (m *mprisBackend) apply(st *snapshot, ch change) error {
	var errs []error
	if ch&chCaps != 0 {
		// The commands the Session offers, so the desktop shows no
		// control that the Session would drop (a seek bar for a track
		// without a length, say). Each is on only with its sys/mpris
		// callback set, so sys/mpris shows exactly these values.
		errs = append(errs,
			m.p.SetCanGoNext(st.caps.next),
			m.p.SetCanGoPrevious(st.caps.previous),
			m.p.SetCanPlay(st.caps.play),
			m.p.SetCanPause(st.caps.pause),
			m.p.SetCanSeek(st.caps.seek))
	}
	if ch&chMeta != 0 {
		// Before the metadata, whose signal makes a desktop read it.
		errs = append(errs, m.p.SetPosition(st.position(time.Now())), m.setMetadata(st))
	}
	if ch&chStatus != 0 {
		errs = append(errs, m.p.SetStatus(toMPRISStatus(st.status)))
	}
	if ch&chPosition != 0 {
		// The position now: a retry of a failed send comes later.
		// sys/mpris moves it on from here while Playing.
		pos := st.position(time.Now())
		if ch&chSeeked != 0 {
			errs = append(errs, m.p.Seeked(pos))
		} else {
			errs = append(errs, m.p.SetPosition(pos))
		}
	}
	if ch&chShuffle != 0 {
		errs = append(errs, m.p.SetShuffle(st.shuffle))
	}
	if ch&chLoop != 0 {
		errs = append(errs, m.p.SetLoop(toMPRISLoop(st.loop)))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	return nil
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
		if id := os.Getenv("FLATPAK_ID"); id != "" && inFlatpak() {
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

// inFlatpak tells whether $FLATPAK_ID is this program's own and not
// inherited from a terminal. Tests replace it.
var inFlatpak = sandbox.Flatpak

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
