package mpris

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
)

// shared holds the Options.Bus connections that carry a Player: the
// players of one connection would all export the same ObjectPath.
var shared sync.Map // of *dbus.Client

// Player is an MPRIS player on the session bus. Its methods are safe for
// concurrent use. Use New to make one.
type Player struct {
	bus    *dbus.Client
	owned  bool
	name   string // full bus name
	prefix string // object path prefix of track IDs
	o      Options

	// sendMu keeps PropertiesChanged signals in the order of the changes
	// they report. It is taken before mu and held while sending.
	sendMu sync.Mutex

	mu        sync.Mutex
	closed    bool
	status    Status
	meta      Metadata
	trackPath string
	position  time.Duration // at posAt; see positionLocked
	posAt     time.Time
	now       func() time.Time
	volume    float64
	shuffle   bool
	loop      Loop
	// Calls of SetVolume, SetShuffle and SetLoop so far: the desktop's
	// value is not stored when its callback made one (see writable).
	volumeSets, shuffleSets, loopSets uint64
	// What the program allows (SetCan…); a capability is on when this
	// and its callback are.
	canNext, canPrev, canPlay, canPause, canSeek bool
	// unsent holds the properties whose last PropertiesChanged failed:
	// setting the same value again sends them.
	unsent map[string]bool
}

// New connects to the session bus (or uses o.Bus), exports the player and
// claims the bus name org.mpris.MediaPlayer2.<name>. The name is the
// player's short name, such as "vlc" or "example"; it may contain dots.
// ctx bounds connecting and claiming the name. New copies o.
//
// A connection can carry one Player, as every player exports the same
// object (ObjectPath): New refuses an o.Bus that has a Player which has
// not been closed. A program with several players leaves Bus nil.
//
// Errors: ErrInvalidName, ErrUnavailable (wrapping the connection error),
// ErrNameTaken, an error for an o.Bus that already carries a Player, or an
// error from the bus.
func New(ctx context.Context, name string, o *Options) (*Player, error) {
	if !validName(name) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	p := &Player{
		status: Stopped, loop: LoopNone, volume: 1, trackPath: NoTrack,
		now: time.Now, unsent: map[string]bool{},
		canNext: true, canPrev: true, canPlay: true, canPause: true, canSeek: true,
	}
	if o != nil {
		p.o = *o
		p.o.SupportedURISchemes = append([]string(nil), o.SupportedURISchemes...)
		p.o.SupportedMIMETypes = append([]string(nil), o.SupportedMIMETypes...)
	}
	p.o.Identity, p.o.DesktopEntry = text(p.o.Identity), text(p.o.DesktopEntry)
	p.o.SupportedURISchemes = texts(p.o.SupportedURISchemes)
	p.o.SupportedMIMETypes = texts(p.o.SupportedMIMETypes)
	if p.o.Identity == "" {
		p.o.Identity = name
	}
	p.prefix = "/" + strings.ReplaceAll(strings.ReplaceAll(name, "-", "_"), ".", "/") + "/track/"
	p.name = BusNamePrefix + name
	if p.o.Unique {
		p.name += fmt.Sprintf(".instance%d", os.Getpid())
	}

	p.bus = p.o.Bus
	if p.bus == nil {
		bus, err := dbus.SessionClientContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		p.bus, p.owned = bus, true
	} else if _, taken := shared.LoadOrStore(p.bus, true); taken {
		return nil, errors.New("mpris: Options.Bus already carries a Player")
	}
	p.o.Bus = nil
	p.bus.Export(ObjectPath, rootIface, p.rootInterface())
	p.bus.Export(ObjectPath, playerIface, p.playerInterface())

	r, err := p.bus.RequestName(ctx, p.name, dbus.NameFlagDoNotQueue)
	if err == nil && r != dbus.NameReplyPrimaryOwner && r != dbus.NameReplyAlreadyOwner {
		err = ErrNameTaken
	} else if err != nil {
		err = fmt.Errorf("mpris: request name: %w", err)
	}
	if err != nil {
		p.unexport()
		if p.owned {
			p.bus.Close()
		} else {
			shared.Delete(p.bus)
		}
		return nil, err
	}
	return p, nil
}

// BusName returns the bus name the player owns, including the instance
// suffix of Options.Unique.
func (p *Player) BusName() string { return p.name }

// Close releases the bus name and stops serving requests. It closes the
// bus connection unless it came from Options.Bus. Calling Close again
// does nothing.
func (p *Player) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	p.unexport()
	if p.owned {
		return p.bus.Close()
	}
	defer shared.Delete(p.bus) // after the name is gone
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.bus.ReleaseName(ctx, p.name); err != nil && !errors.Is(err, dbus.ErrClosed) {
		return fmt.Errorf("mpris: release name: %w", err)
	}
	return nil
}

func (p *Player) unexport() {
	p.bus.Export(ObjectPath, rootIface, nil)
	p.bus.Export(ObjectPath, playerIface, nil)
}

// SetStatus reports whether the player is playing, paused or stopped.
// It returns ErrInvalidValue for a Status that is not one of the
// constants.
func (p *Player) SetStatus(s Status) error {
	if !s.valid() {
		return fmt.Errorf("%w: status %q", ErrInvalidValue, s)
	}
	return p.update(func() map[string]any {
		if p.status == s && !p.unsent["PlaybackStatus"] {
			return nil
		}
		p.setPositionLocked(p.positionLocked()) // it moves only while Playing
		p.status = s
		return map[string]any{"PlaybackStatus": string(s)}
	})
}

// SetMetadata reports the current track, replacing all of the previous
// track's metadata. The player keeps m's slices and map; don't modify
// them afterwards. The position stays the one last reported: when the
// track changes, call SetPosition first with where the new one starts.
//
// D-Bus strings cannot hold NUL bytes, which some files' tags do: they
// are dropped, and invalid UTF-8 is replaced with U+FFFD. An entry of
// Extra whose value has no D-Bus form is left out and reported with an
// ErrInvalidValue; the rest of m is shown all the same.
func (p *Player) SetMetadata(m Metadata) error {
	m.Title, m.Album = text(m.Title), text(m.Album)
	m.ArtURL, m.URL = text(m.ArtURL), text(m.URL)
	m.Artists, m.AlbumArtists = texts(m.Artists), texts(m.AlbumArtists)
	var bad []string
	m.Extra, bad = sendable(m.Extra)
	err := p.update(func() map[string]any {
		p.meta = m
		if t := trackPath(p.prefix, m.TrackID); t != p.trackPath {
			p.trackPath = t
			p.posAt = p.now() // the time spent in the old track does not count
		}
		return map[string]any{"Metadata": p.metadataLocked()}
	})
	if err == nil && len(bad) > 0 {
		err = fmt.Errorf("%w: no D-Bus form for Extra %q", ErrInvalidValue, bad)
	}
	return err
}

// text drops the NUL bytes of s, which D-Bus strings cannot hold
// (sys/dbus replaces invalid UTF-8 itself).
func text(s string) string { return strings.ReplaceAll(s, "\x00", "") }

// texts is text for a list; it copies the list only when an entry changes.
func texts(l []string) []string {
	for _, s := range l {
		if strings.IndexByte(s, 0) >= 0 {
			out := make([]string, len(l))
			for i := range l {
				out[i] = text(l[i])
			}
			return out
		}
	}
	return l
}

// sendable returns extra with its strings cleaned and without the entries
// that cannot be sent, whose keys it returns in order. One such entry
// would fail every reply and signal that carries the metadata, and the
// desktop would drop the player.
func sendable(extra map[string]any) (map[string]any, []string) {
	if len(extra) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(extra))
	var bad []string
	for k, v := range extra {
		switch x := v.(type) {
		case string:
			v = text(x)
		case []string:
			v = texts(x)
		}
		if strings.IndexByte(k, 0) >= 0 || new(dbus.Msg).Value("v", v) != nil {
			bad = append(bad, k)
			continue
		}
		out[k] = v
	}
	slices.Sort(bad)
	return out, bad
}

// SetPosition reports the playback position in the current track. While
// the Status is Playing the player moves it on by itself, up to the
// track's Length when that is known, so reporting it every few seconds is
// enough. As the specification asks, SetPosition sends no signal: desktops
// read the position when they need it. Use Seeked when the position jumps.
func (p *Player) SetPosition(pos time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrClosed
	}
	p.setPositionLocked(pos)
	return nil
}

func (p *Player) setPositionLocked(pos time.Duration) {
	p.position, p.posAt = max(pos, 0), p.now()
}

// positionLocked returns the position now: the one reported last, moved on
// by the time since then while Playing, but not past the track's Length.
func (p *Player) positionLocked() time.Duration {
	d := p.now().Sub(p.posAt)
	if p.status != Playing || d <= 0 {
		return p.position
	}
	pos := p.position + d
	if pos < p.position { // overflow
		pos = math.MaxInt64
	}
	if l := p.meta.Length; l > 0 && pos > l {
		pos = max(l, p.position)
	}
	return pos
}

// Seeked reports that the position jumped to pos (after a seek, or a
// restart of the track) and sends the Seeked signal.
func (p *Player) Seeked(pos time.Duration) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	p.setPositionLocked(pos)
	us := micros(p.position)
	p.mu.Unlock()
	return p.bus.Emit(ObjectPath, playerIface, "Seeked", "x", us)
}

// SetVolume reports the volume: 0 is silent, 1 is full, more than 1 is
// allowed. A negative volume becomes 0; NaN returns ErrInvalidValue.
func (p *Player) SetVolume(v float64) error {
	if math.IsNaN(v) {
		return fmt.Errorf("%w: volume NaN", ErrInvalidValue)
	}
	v = max(v, 0)
	return p.update(func() map[string]any {
		p.volumeSets++
		return p.storeVolume(v)
	})
}

// SetShuffle reports whether shuffle is on.
func (p *Player) SetShuffle(on bool) error {
	return p.update(func() map[string]any {
		p.shuffleSets++
		return p.storeShuffle(on)
	})
}

// SetLoop reports the repeat mode. It returns ErrInvalidValue for a Loop
// that is not one of the constants.
func (p *Player) SetLoop(l Loop) error {
	if !l.valid() {
		return fmt.Errorf("%w: loop %q", ErrInvalidValue, l)
	}
	return p.update(func() map[string]any {
		p.loopSets++
		return p.storeLoop(l)
	})
}

// The store… functions keep a new value, under the lock, and return what
// to signal.

func (p *Player) storeVolume(v float64) map[string]any {
	if p.volume == v && !p.unsent["Volume"] {
		return nil
	}
	p.volume = v
	return map[string]any{"Volume": v}
}

func (p *Player) storeShuffle(on bool) map[string]any {
	if p.shuffle == on && !p.unsent["Shuffle"] {
		return nil
	}
	p.shuffle = on
	return map[string]any{"Shuffle": on}
}

func (p *Player) storeLoop(l Loop) map[string]any {
	if p.loop == l && !p.unsent["LoopStatus"] {
		return nil
	}
	p.loop = l
	return map[string]any{"LoopStatus": string(l)}
}

// writable handles the desktop setting a property to v: it asks the
// program's callback and, unless that refuses or the property was set
// while it ran (sets counts those calls), stores v.
func writable[T any](p *Player, v T, sets *uint64, callback func(T) error, store func(T) map[string]any) error {
	p.mu.Lock()
	before := *sets
	p.mu.Unlock()
	if err := callback(v); err != nil {
		return refused(err)
	}
	return p.update(func() map[string]any {
		if *sets != before {
			return nil
		}
		return store(v)
	})
}

// SetCanGoNext turns the CanGoNext capability off (at the end of the
// queue, say) or on again. It is never on while Options.OnNext is nil.
// The other SetCan… methods do the same for their capabilities; all start
// on.
func (p *Player) SetCanGoNext(ok bool) error { return p.setCan(&p.canNext, ok) }

// SetCanGoPrevious turns CanGoPrevious off or on (see SetCanGoNext).
func (p *Player) SetCanGoPrevious(ok bool) error { return p.setCan(&p.canPrev, ok) }

// SetCanPlay turns CanPlay off or on (see SetCanGoNext), for example while
// nothing is queued.
func (p *Player) SetCanPlay(ok bool) error { return p.setCan(&p.canPlay, ok) }

// SetCanPause turns CanPause off or on (see SetCanGoNext), for example for
// a live stream.
func (p *Player) SetCanPause(ok bool) error { return p.setCan(&p.canPause, ok) }

// SetCanSeek turns CanSeek off or on (see SetCanGoNext).
func (p *Player) SetCanSeek(ok bool) error { return p.setCan(&p.canSeek, ok) }

func (p *Player) setCan(f *bool, ok bool) error {
	return p.update(func() map[string]any {
		before := p.capsLocked()
		*f = ok
		after := p.capsLocked()
		changed := map[string]any{}
		for k, v := range after {
			if before[k] != v || p.unsent[k] {
				changed[k] = v
			}
		}
		return changed
	})
}

// update runs f under the lock and sends PropertiesChanged for the
// Player interface properties it returns. The new values are stored
// first, so a desktop that reads them on the signal gets them; the ones a
// failed send did not report are kept in unsent.
func (p *Player) update(f func() map[string]any) error {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	changed := f()
	p.mu.Unlock()
	if len(changed) == 0 {
		return nil
	}
	err := p.bus.EmitPropertiesChanged(ObjectPath, playerIface, changed, nil)
	p.mu.Lock()
	for k := range changed {
		if err != nil {
			p.unsent[k] = true
		} else {
			delete(p.unsent, k)
		}
	}
	p.mu.Unlock()
	if err != nil {
		return fmt.Errorf("mpris: %w", err)
	}
	return nil
}

func (p *Player) capsLocked() map[string]bool {
	o := &p.o
	return map[string]bool{
		"CanGoNext":     p.canNext && o.OnNext != nil,
		"CanGoPrevious": p.canPrev && o.OnPrevious != nil,
		"CanPlay":       p.canPlay && (o.OnPlay != nil || o.OnPlayPause != nil),
		"CanPause":      p.canPause && (o.OnPause != nil || o.OnPlayPause != nil),
		"CanSeek":       p.canSeek && (o.OnSeek != nil || o.OnSetPosition != nil),
	}
}

func (p *Player) canControl() bool {
	o := &p.o
	return o.OnPlay != nil || o.OnPause != nil || o.OnPlayPause != nil || o.OnStop != nil ||
		o.OnNext != nil || o.OnPrevious != nil || o.OnSeek != nil || o.OnSetPosition != nil ||
		o.OnVolume != nil || o.OnShuffle != nil || o.OnLoop != nil
}

func (p *Player) metadataLocked() map[string]any {
	m := &p.meta
	out := make(map[string]any, len(m.Extra)+10)
	for k, v := range m.Extra {
		out[k] = v
	}
	out["mpris:trackid"] = dbus.Variant{Sig: "o", Value: p.trackPath}
	set := func(k, sig string, v any) { out[k] = dbus.Variant{Sig: sig, Value: v} }
	if m.Length > 0 {
		set("mpris:length", "x", micros(m.Length))
	}
	if m.Title != "" {
		set("xesam:title", "s", m.Title)
	}
	if m.Album != "" {
		set("xesam:album", "s", m.Album)
	}
	if len(m.Artists) > 0 {
		set("xesam:artist", "as", m.Artists)
	}
	if len(m.AlbumArtists) > 0 {
		set("xesam:albumArtist", "as", m.AlbumArtists)
	}
	if m.ArtURL != "" {
		set("mpris:artUrl", "s", m.ArtURL)
	}
	if m.URL != "" {
		set("xesam:url", "s", m.URL)
	}
	if m.TrackNumber > 0 {
		set("xesam:trackNumber", "i", int32(min(int64(m.TrackNumber), math.MaxInt32)))
	}
	if m.DiscNumber > 0 {
		set("xesam:discNumber", "i", int32(min(int64(m.DiscNumber), math.MaxInt32)))
	}
	return out
}

// get reads state under the lock for a property getter.
func (p *Player) get(f func() any) func() any {
	return func() any {
		p.mu.Lock()
		defer p.mu.Unlock()
		return f()
	}
}

func constant(v any) func() any { return func() any { return v } }

func (p *Player) rootInterface() *dbus.Interface {
	o := &p.o
	call := func(f func()) dbus.Method {
		return dbus.Method{Call: func(*dbus.Message, []any) ([]any, error) {
			if f != nil {
				f()
			}
			return nil, nil
		}}
	}
	props := map[string]dbus.Prop{
		"CanQuit":             {Sig: "b", Get: constant(o.OnQuit != nil)},
		"CanRaise":            {Sig: "b", Get: constant(o.OnRaise != nil)},
		"HasTrackList":        {Sig: "b", Get: constant(false)},
		"Identity":            {Sig: "s", Get: constant(o.Identity)},
		"SupportedUriSchemes": {Sig: "as", Get: constant(nonNil(o.SupportedURISchemes))},
		"SupportedMimeTypes":  {Sig: "as", Get: constant(nonNil(o.SupportedMIMETypes))},
	}
	if o.DesktopEntry != "" {
		props["DesktopEntry"] = dbus.Prop{Sig: "s", Get: constant(o.DesktopEntry)}
	}
	return &dbus.Interface{
		Methods: map[string]dbus.Method{"Raise": call(o.OnRaise), "Quit": call(o.OnQuit)},
		Props:   props,
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (p *Player) playerInterface() *dbus.Interface {
	o := &p.o
	// transport calls f when the capability named cap is on.
	transport := func(cap string, f func()) dbus.Method {
		return dbus.Method{Call: func(*dbus.Message, []any) ([]any, error) {
			p.mu.Lock()
			on := !p.closed && (cap == "" || p.capsLocked()[cap])
			p.mu.Unlock()
			if on && f != nil {
				f()
			}
			return nil, nil
		}}
	}
	capProp := func(name string) dbus.Prop {
		return dbus.Prop{Sig: "b", Get: p.get(func() any { return p.capsLocked()[name] })}
	}
	props := map[string]dbus.Prop{
		"PlaybackStatus": {Sig: "s", Get: p.get(func() any { return string(p.status) })},
		"LoopStatus":     {Sig: "s", Get: p.get(func() any { return string(p.loop) })},
		"Rate":           {Sig: "d", Get: constant(1.0)},
		"Shuffle":        {Sig: "b", Get: p.get(func() any { return p.shuffle })},
		"Metadata":       {Sig: "a{sv}", Get: p.get(func() any { return p.metadataLocked() })},
		"Volume":         {Sig: "d", Get: p.get(func() any { return p.volume })},
		"Position":       {Sig: "x", Get: p.get(func() any { return micros(p.positionLocked()) })},
		"MinimumRate":    {Sig: "d", Get: constant(1.0)},
		"MaximumRate":    {Sig: "d", Get: constant(1.0)},
		"CanGoNext":      capProp("CanGoNext"),
		"CanGoPrevious":  capProp("CanGoPrevious"),
		"CanPlay":        capProp("CanPlay"),
		"CanPause":       capProp("CanPause"),
		"CanSeek":        capProp("CanSeek"),
		"CanControl":     {Sig: "b", Get: constant(p.canControl())},
	}
	if o.OnVolume != nil {
		pr := props["Volume"]
		pr.Set = func(v any) error {
			f, ok := v.(float64)
			if !ok || math.IsNaN(f) {
				return invalidArgs("Volume must be a number")
			}
			return writable(p, max(f, 0), &p.volumeSets, o.OnVolume, p.storeVolume)
		}
		props["Volume"] = pr
	}
	if o.OnShuffle != nil {
		pr := props["Shuffle"]
		pr.Set = func(v any) error {
			b, ok := v.(bool)
			if !ok {
				return invalidArgs("Shuffle must be a boolean")
			}
			return writable(p, b, &p.shuffleSets, o.OnShuffle, p.storeShuffle)
		}
		props["Shuffle"] = pr
	}
	if o.OnLoop != nil {
		pr := props["LoopStatus"]
		pr.Set = func(v any) error {
			s, ok := v.(string)
			if !ok || !Loop(s).valid() {
				return invalidArgs("LoopStatus must be None, Track or Playlist")
			}
			return writable(p, Loop(s), &p.loopSets, o.OnLoop, p.storeLoop)
		}
		props["LoopStatus"] = pr
	}

	playPause := o.OnPlayPause
	if playPause == nil && o.OnPlay != nil && o.OnPause != nil {
		playPause = func() {
			p.mu.Lock()
			playing := p.status == Playing
			p.mu.Unlock()
			if playing {
				o.OnPause()
			} else {
				o.OnPlay()
			}
		}
	}
	play, pause := o.OnPlay, o.OnPause
	if play == nil && o.OnPlayPause != nil {
		play = p.toggleUnless(Playing)
	}
	if pause == nil && o.OnPlayPause != nil {
		pause = p.toggleUnless(Paused, Stopped)
	}

	return &dbus.Interface{
		Methods: map[string]dbus.Method{
			"Next":      transport("CanGoNext", o.OnNext),
			"Previous":  transport("CanGoPrevious", o.OnPrevious),
			"Pause":     transport("CanPause", pause),
			"PlayPause": transport("CanPause", playPause),
			"Stop":      transport("", o.OnStop),
			"Play":      transport("CanPlay", play),
			"Seek": {In: "x", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				p.seek(a[0].(int64))
				return nil, nil
			}},
			"SetPosition": {In: "ox", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				p.setPosition(a[0].(string), a[1].(int64))
				return nil, nil
			}},
			"OpenUri": {In: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				return nil, p.openURI(a[0].(string))
			}},
		},
		Props:   props,
		Signals: map[string]string{"Seeked": "x"},
	}
}

// toggleUnless makes Play or Pause out of OnPlayPause: it toggles unless
// the status is already one of done.
func (p *Player) toggleUnless(done ...Status) func() {
	return func() {
		p.mu.Lock()
		s := p.status
		p.mu.Unlock()
		for _, d := range done {
			if s == d {
				return
			}
		}
		p.o.OnPlayPause()
	}
}

func (p *Player) seek(offsetUs int64) {
	o := &p.o
	p.mu.Lock()
	on := !p.closed && p.capsLocked()["CanSeek"]
	pos, length, id := p.positionLocked(), p.meta.Length, p.meta.TrackID
	hasTrack := p.trackPath != NoTrack
	next := p.capsLocked()["CanGoNext"]
	p.mu.Unlock()
	if !on {
		return
	}
	offset := duration(offsetUs)
	if o.OnSeek != nil {
		o.OnSeek(offset)
		return
	}
	if !hasTrack {
		return
	}
	target := pos + offset
	switch {
	case offset > 0 && target < pos: // overflow
		target = math.MaxInt64
	case offset < 0 && target > pos:
		target = 0
	}
	target = max(target, 0)
	if length > 0 && target > length {
		if next {
			o.OnNext()
		}
		return
	}
	o.OnSetPosition(id, target)
}

func (p *Player) setPosition(path string, us int64) {
	p.mu.Lock()
	on := !p.closed && p.capsLocked()["CanSeek"] && p.o.OnSetPosition != nil
	current := path == p.trackPath && path != NoTrack
	length, id := p.meta.Length, p.meta.TrackID
	p.mu.Unlock()
	pos := duration(us)
	if !on || !current || us < 0 || (length > 0 && pos > length) {
		return
	}
	p.o.OnSetPosition(id, pos)
}

func (p *Player) openURI(uri string) error {
	o := &p.o
	if o.OnOpenURI == nil {
		return &dbus.CallError{Name: dbus.ErrNameFailed, Message: "mpris: OpenUri not supported"}
	}
	if len(o.SupportedURISchemes) > 0 {
		scheme, _, ok := strings.Cut(uri, ":")
		supported := false
		for _, s := range o.SupportedURISchemes {
			if ok && strings.EqualFold(s, scheme) {
				supported = true
				break
			}
		}
		if !supported {
			return &dbus.CallError{Name: dbus.ErrNameFailed, Message: "mpris: unsupported URI scheme"}
		}
	}
	if err := o.OnOpenURI(uri); err != nil {
		return &dbus.CallError{Name: dbus.ErrNameFailed, Message: err.Error()}
	}
	return nil
}

// refused is the answer to a request that a callback refused: err itself
// when it is a *dbus.CallError, else Failed with its text.
func refused(err error) error {
	var ce *dbus.CallError
	if errors.As(err, &ce) {
		return ce
	}
	return &dbus.CallError{Name: dbus.ErrNameFailed, Message: err.Error()}
}

func invalidArgs(msg string) error {
	return &dbus.CallError{Name: dbus.ErrNameInvalidArgs, Message: "mpris: " + msg}
}

// micros converts d to the specification's microseconds.
func micros(d time.Duration) int64 { return int64(d / time.Microsecond) }

// duration converts microseconds to a Duration, saturating instead of
// overflowing.
func duration(us int64) time.Duration {
	const lim = math.MaxInt64 / int64(time.Microsecond)
	switch {
	case us > lim:
		return math.MaxInt64
	case us < -lim:
		return math.MinInt64
	}
	return time.Duration(us) * time.Microsecond
}

// validName reports whether name can follow org.mpris.MediaPlayer2. in a
// bus name.
func validName(name string) bool {
	if name == "" || len(BusNamePrefix)+len(name)+len(".instance")+20 > 255 {
		return false
	}
	for _, el := range strings.Split(name, ".") {
		if el == "" || (el[0] >= '0' && el[0] <= '9') {
			return false
		}
		for i := 0; i < len(el); i++ {
			c := el[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}

// trackPath turns a track ID into an object path below prefix. Letters
// and digits stay; every other byte becomes _xx (lower-case hex), so
// different IDs always give different paths.
func trackPath(prefix, id string) string {
	if id == "" {
		return NoTrack
	}
	const hex = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(prefix) + 3*len(id))
	b.WriteString(prefix)
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
