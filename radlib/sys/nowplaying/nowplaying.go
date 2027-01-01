package nowplaying

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Errors returned by New and the Session's methods.
var (
	// ErrUnavailable means the system has no media session service: no
	// D-Bus session bus on Linux, Windows without the media feature
	// (such as N editions), macOS without MediaPlayer, or another
	// system. New wraps the cause.
	ErrUnavailable = errors.New("nowplaying: no media session service")
	// ErrInUse means a Session is already open in this process.
	ErrInUse = errors.New("nowplaying: a session is already open")
	// ErrClosed is returned by the Session's methods after Close.
	ErrClosed = errors.New("nowplaying: session closed")
	// ErrInvalidValue means a value is not one the package knows: a
	// Status, Kind or Loop that is not one of the constants, a negative
	// position or length, an ArtURL that is not file://, http:// or
	// https://, or an Options.Name that cannot be part of a bus name.
	ErrInvalidValue = errors.New("nowplaying: invalid value")
)

// DefaultSkipInterval is the distance of the skip buttons (macOS's skip
// commands, Windows's fast forward and rewind) when
// Options.SkipInterval is zero.
const DefaultSkipInterval = 15 * time.Second

// DefaultMaxArtBytes is the largest cover image the Session takes, in
// bytes: Metadata.Art, and a file:// ArtURL that Windows and macOS read.
// A larger one is left out.
const DefaultMaxArtBytes = 8 << 20

// Status is whether the program plays.
type Status int

// Playback states. The zero Status is Stopped.
const (
	Stopped Status = iota
	Playing
	Paused
)

func (s Status) valid() bool { return s >= Stopped && s <= Paused }

// String returns "stopped", "playing" or "paused".
func (s Status) String() string {
	switch s {
	case Stopped:
		return "stopped"
	case Playing:
		return "playing"
	case Paused:
		return "paused"
	}
	return "Status(" + strconv.Itoa(int(s)) + ")"
}

// Loop is the repeat mode.
type Loop int

// Repeat modes. The zero Loop is LoopNone.
const (
	// LoopNone plays the queue once.
	LoopNone Loop = iota
	// LoopTrack repeats the current track.
	LoopTrack
	// LoopPlaylist repeats the whole queue.
	LoopPlaylist
)

func (l Loop) valid() bool { return l >= LoopNone && l <= LoopPlaylist }

// String returns "none", "track" or "playlist".
func (l Loop) String() string {
	switch l {
	case LoopNone:
		return "none"
	case LoopTrack:
		return "track"
	case LoopPlaylist:
		return "playlist"
	}
	return "Loop(" + strconv.Itoa(int(l)) + ")"
}

// Kind is what the track is. Windows lays out music and video
// differently; macOS records it as the media type; MPRIS has no field
// for it.
type Kind int

// Track kinds. The zero Kind is Music.
const (
	Music Kind = iota
	Video
)

func (k Kind) valid() bool { return k == Music || k == Video }

// String returns "music" or "video".
func (k Kind) String() string {
	switch k {
	case Music:
		return "music"
	case Video:
		return "video"
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

// Metadata describes the current track. Empty fields are left out of
// what the system shows. The zero Metadata means no track: the system
// shows the program with nothing playing.
type Metadata struct {
	// Title is the track's name.
	Title string
	// Artists are the track's performers. Windows and macOS show them
	// joined with ", ".
	Artists []string
	// Album is the album's name.
	Album string
	// AlbumArtists are the album's performers, joined like Artists.
	AlbumArtists []string
	// Length is the track's duration. Zero means unknown: the system
	// shows no position bar and OnSetPosition is not offered.
	Length time.Duration
	// TrackNumber is the 1-based position on the album. Zero leaves it
	// out.
	TrackNumber int
	// Kind is Music or Video.
	Kind Kind
	// ArtURL is the cover image as a file://, http:// or https:// URL.
	// Windows and macOS read a file:// image of at most
	// DefaultMaxArtBytes; some Linux desktops show only file:// images.
	ArtURL string
	// Art is the cover as encoded image bytes (PNG, JPEG, GIF, WebP or
	// BMP), as media/tags reads it. It wins over ArtURL. An image of
	// more than DefaultMaxArtBytes, or in another format, is left out
	// and ArtURL is used.
	Art []byte
}

// empty reports whether m is the zero Metadata.
func (m *Metadata) empty() bool {
	return m.Title == "" && len(m.Artists) == 0 && m.Album == "" && len(m.AlbumArtists) == 0 &&
		m.Length == 0 && m.TrackNumber == 0 && m.Kind == Music && m.ArtURL == "" && len(m.Art) == 0
}

// Options configure a Session. A nil *Options means a session that only
// reports what plays and accepts no commands.
//
// The On… callbacks are the system's commands. A nil callback means the
// command is not offered. All callbacks run one at a time, in order, on
// one goroutine of the Session (see the package doc).
type Options struct {
	// Name is the program's short name for the MPRIS bus name
	// org.mpris.MediaPlayer2.<Name>: letters, digits, '_' and '-', in
	// elements separated by dots, no element starting with a digit.
	// Empty means the executable's name, with other bytes changed to
	// '_'. Linux and the BSDs only.
	Name string
	// Identity is the program's name as the desktop shows it. Empty
	// means Name. Linux and the BSDs only: macOS shows the program's own
	// name and icon, and Windows takes both from a Start Menu shortcut
	// (see DesktopEntry).
	Identity string
	// DesktopEntry is the program's desktop file name without .desktop
	// ("org.example.Player"), which desktops use for the icon. Empty
	// leaves it out.
	//
	// On Windows it is the session's AppUserModelID, as in sys/notify:
	// the media controls show the name and icon of the Start Menu
	// shortcut with this ID (app/install writes one when App.ID is the
	// same), and "Unknown app" without such a shortcut. It may hold 1 to
	// 128 ASCII letters, digits, '.', '-' and '_'; any other value is
	// not used. It goes on the Session's hidden window only, so it has
	// no effect when Window is set. Ignored on macOS.
	DesktopEntry string
	// Window is the program's main window, as an HWND, on Windows: a
	// click on the media flyout brings it forward. Zero means a hidden
	// window of the Session's own. The Session does not change the
	// window's AppUserModelID, so the media controls name the program by
	// the ID the window or process already has, not by DesktopEntry.
	// Ignored elsewhere.
	Window uintptr
	// SkipInterval is how far the skip buttons move, through OnSeek
	// (macOS's skip commands, Windows's fast forward and rewind). Zero
	// means DefaultSkipInterval. macOS shows its skip buttons in place
	// of next and previous, so it offers them only when OnNext and
	// OnPrevious are both nil (a podcast or audiobook player).
	SkipInterval time.Duration
	// ArtHeader is sent when the Session downloads an http or https
	// ArtURL, which it does on macOS only. Some servers refuse Go's
	// own User-Agent, so a program should name itself here:
	//
	//	ArtHeader: http.Header{"User-Agent": {"Example/1.0"}}
	//
	// A download that fails leaves the cover out.
	//
	// Experimental: new in 1.3.
	ArtHeader http.Header

	// OnPlay, OnPause, OnStop, OnNext and OnPrevious are the transport
	// commands. A command turned off with a SetCan… method is dropped
	// without calling them.
	OnPlay     func()
	OnPause    func()
	OnStop     func()
	OnNext     func()
	OnPrevious func()
	// OnPlayPause toggles between playing and paused. When it is nil and
	// OnPlay and OnPause are both set, the toggle calls OnPause while
	// the last Status reported is Playing and OnPlay otherwise. When
	// OnPlay or OnPause is nil and OnPlayPause is set, Play and Pause
	// call OnPlayPause unless the Status already is what they ask for.
	OnPlayPause func()
	// OnSeek moves playback by offset; a negative offset moves back.
	// When it is nil and OnSetPosition is set, a seek becomes an
	// OnSetPosition call from the position the program last reported
	// (moved on by the time since, while Playing), stopped at 0; a seek
	// past the end of the track calls OnNext instead, when that is
	// offered.
	OnSeek func(offset time.Duration)
	// OnSetPosition jumps to position in the current track. Requests
	// that come for a track that has since changed, for a negative
	// position, or past Metadata.Length are dropped. It is offered only
	// while the current track has a Length.
	OnSetPosition func(position time.Duration)
	// OnShuffle and OnLoop are the system changing shuffle and repeat.
	// The Session takes the new value (as SetShuffle and SetLoop do)
	// after the callback returns. On Linux the desktop shows the new
	// value at once, before the callback runs; if the request is
	// dropped (a full queue), the Session shows its own value again.
	OnShuffle func(on bool)
	OnLoop    func(l Loop)
	// OnRaise asks the program to show and focus its window. Linux and
	// the BSDs only: Windows brings Options.Window forward itself, and
	// macOS activates the program.
	OnRaise func()
}
