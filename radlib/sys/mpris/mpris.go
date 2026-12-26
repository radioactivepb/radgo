// Package mpris makes a media player controllable from the desktop: media
// keys, the media controls of GNOME Shell and KDE Plasma, lock screens,
// Bluetooth headsets and command-line tools such as playerctl. It
// implements the player side of MPRIS 2.2, the Media Player Remote
// Interfacing Specification
// (https://specifications.freedesktop.org/mpris-spec/2.2/), on the D-Bus
// session bus with sys/dbus.
//
// For one API that also covers Windows and macOS, use sys/nowplaying,
// which is built on this package on Linux.
//
// A Player claims the bus name org.mpris.MediaPlayer2.<name> and exports
// the org.mpris.MediaPlayer2 and org.mpris.MediaPlayer2.Player
// interfaces. The program reports what it is playing with the setters;
// the desktop's requests arrive through the On… callbacks in Options:
//
//	p, err := mpris.New(ctx, "example", &mpris.Options{
//		Identity:     "Example Player",
//		DesktopEntry: "org.example.Player",
//		OnRaise:      showWindow,
//		OnPlayPause:  togglePlayback,
//		OnNext:       next,
//		OnPrevious:   previous,
//		OnSetPosition: func(trackID string, pos time.Duration) {
//			seekTo(pos)
//		},
//	})
//	if err != nil { ... }
//	defer p.Close()
//	p.SetMetadata(mpris.Metadata{
//		TrackID: "42", Title: "Song", Artists: []string{"Band"},
//		Length: 3*time.Minute + 20*time.Second,
//	})
//	p.SetStatus(mpris.Playing)
//
// Capabilities follow the callbacks: the player tells the desktop it can
// go to the next track only when OnNext is set, it can seek only when
// OnSeek or OnSetPosition is set, and so on. SetCanGoNext and the other
// SetCan… methods turn a capability off and on again while the program
// runs, for example at the end of a queue. Set OnPlay or OnPlayPause:
// GNOME Shell shows, and playerctl reads the metadata of, only a player
// with CanPlay.
//
// Positions and lengths are time.Duration values; the package converts
// them to the specification's microseconds.
//
// Not supported: the optional TrackList and Playlists interfaces,
// Fullscreen, and playback rates other than 1 (Rate, MinimumRate and
// MaximumRate are always 1).
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tried on Ubuntu 24.04 against playerctl and
// playerctld 2.4.1, KDE Plasma 5.27's MPRIS data engine and GNOME Shell
// 46's media controls: what each shows, and the commands it sends. Not
// tried: the desktops' media keys, lock screens, Bluetooth headsets, a
// newer Plasma or GNOME, and BSD.
package mpris

import (
	"errors"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// Errors returned by New and the Player's methods.
var (
	// ErrUnavailable means there is no session bus to connect to, as on
	// macOS and Windows or in a session without D-Bus.
	ErrUnavailable = errors.New("mpris: no session bus")
	// ErrNameTaken means another program already owns the player's bus
	// name. Options.Unique avoids it for players that may run more than
	// once.
	ErrNameTaken = errors.New("mpris: bus name already taken")
	// ErrInvalidName means the name given to New is not a valid bus name
	// element list (letters, digits, '_' and '-', separated by dots, no
	// element starting with a digit).
	ErrInvalidName = errors.New("mpris: invalid player name")
	// ErrInvalidValue means a setter got a Status or Loop that is not one
	// of the package's constants, or a volume that is not a number.
	ErrInvalidValue = errors.New("mpris: invalid value")
	// ErrClosed is returned by the setters after Close.
	ErrClosed = errors.New("mpris: player closed")
)

// BusNamePrefix is the start of every MPRIS player's bus name.
const BusNamePrefix = "org.mpris.MediaPlayer2."

// ObjectPath is the object every MPRIS player exports.
const ObjectPath = "/org/mpris/MediaPlayer2"

// NoTrack is the track ID object path that means "no current track", as
// the specification defines it.
const NoTrack = "/org/mpris/MediaPlayer2/TrackList/NoTrack"

// Status is the player's playback state.
type Status string

// Playback states.
const (
	Stopped Status = "Stopped"
	Playing Status = "Playing"
	Paused  Status = "Paused"
)

func (s Status) valid() bool { return s == Stopped || s == Playing || s == Paused }

// Loop is the player's repeat mode.
type Loop string

// Repeat modes.
const (
	// LoopNone plays the queue once.
	LoopNone Loop = "None"
	// LoopTrack repeats the current track.
	LoopTrack Loop = "Track"
	// LoopPlaylist repeats the whole queue.
	LoopPlaylist Loop = "Playlist"
)

func (l Loop) valid() bool { return l == LoopNone || l == LoopTrack || l == LoopPlaylist }

// Metadata describes the current track. Empty fields are left out of the
// metadata the desktop sees.
type Metadata struct {
	// TrackID is the program's own identifier for the track, any string.
	// The player turns it into the D-Bus object path the specification
	// asks for and gives it back to OnSetPosition. Empty means no track.
	TrackID string
	// Length is the track's duration. Zero means unknown.
	Length time.Duration
	// Title, Album and the artist lists are shown by the desktop.
	Title        string
	Album        string
	Artists      []string
	AlbumArtists []string
	// ArtURL is the cover art's URL: file:// for a local image, or
	// http(s):// (some desktops only show local files).
	ArtURL string
	// URL is the track's own location (xesam:url).
	URL string
	// TrackNumber and DiscNumber are 1-based. Zero leaves them out. The
	// specification's numbers are 32-bit: a larger one is sent as the
	// largest of those.
	TrackNumber int
	DiscNumber  int
	// Extra holds further xesam: or vendor keys, such as "xesam:genre"
	// ([]string) or "xesam:userRating" (float64). Values use sys/dbus's
	// Go types; wrap a value in dbus.Variant when its D-Bus type is not
	// implied by the Go type. Extra keys do not replace the fields above.
	Extra map[string]any
}

// Options configure a Player. A nil *Options means all defaults: a player
// that only reports what plays and accepts no commands.
//
// The On… callbacks are the desktop's requests. A nil callback means the
// player does not support that request, and the matching capability
// (CanRaise, CanGoNext, CanSeek, …) is false. Callbacks run one at a time
// on the bus connection's handler goroutine (see dbus.Client), so they
// should return quickly, for example by posting the work to the program's
// own event loop; they may call the Player's methods. A callback can run
// before New returns.
type Options struct {
	// Identity is the player's name as the desktop shows it. Empty means
	// the name given to New.
	Identity string
	// DesktopEntry is the program's desktop file name without .desktop
	// ("org.example.Player"), which desktops use for the icon. Empty
	// leaves it out.
	DesktopEntry string
	// SupportedURISchemes lists the URI schemes OpenUri accepts, such as
	// "https" or "file". OpenUri rejects others. Empty with OnOpenURI set
	// accepts any scheme.
	SupportedURISchemes []string
	// SupportedMIMETypes lists the media types the player can open.
	SupportedMIMETypes []string
	// Unique appends ".instance<pid>" to the bus name, as the
	// specification allows for programs that can run more than once.
	Unique bool
	// Bus is the session bus connection to use, for a program that
	// already has one. Nil connects a new one, which Close closes; a
	// given Bus stays the caller's to close, after the Player's Close.
	// A connection can carry one Player (see New).
	Bus *dbus.Client

	// OnRaise asks the program to show and focus its window.
	OnRaise func()
	// OnQuit asks the program to exit.
	OnQuit func()

	// OnPlay, OnPause, OnPlayPause, OnStop, OnNext and OnPrevious are the
	// transport controls. A request whose capability is off (see
	// SetCanGoNext and the like) is ignored without calling them, as the
	// specification asks.
	OnPlay      func()
	OnPause     func()
	OnPlayPause func()
	OnStop      func()
	OnNext      func()
	OnPrevious  func()

	// OnSeek moves playback by offset (negative moves back). When it is
	// nil and OnSetPosition is set, Seek is turned into a SetPosition
	// call from the current position (see SetPosition), clamped at 0,
	// and a seek past the end of the track calls OnNext.
	OnSeek func(offset time.Duration)
	// OnSetPosition moves playback of the track with the given TrackID to
	// position. Requests for another track than the current one, for a
	// negative position or for one past the track's Length are ignored,
	// as the specification asks.
	OnSetPosition func(trackID string, position time.Duration)

	// OnOpenURI asks the player to open and play uri. An error is sent
	// back to the caller; a *dbus.CallError is sent as it is.
	OnOpenURI func(uri string) error

	// OnVolume, OnShuffle and OnLoop are the desktop setting the volume
	// (0 is silent, 1 is full; more than 1 is allowed), shuffle and repeat
	// mode. An error refuses the change: the property keeps its value, no
	// signal is sent and the error goes back to the caller (as for
	// OnOpenURI; a *dbus.CallError is sent as it is). When the callback
	// returns nil the property takes the new value and PropertiesChanged
	// is sent, unless SetVolume (SetShuffle, SetLoop) was called while the
	// callback ran, in which case what that set stands: a callback that
	// takes another value than asked, clamping with p.SetVolume(1) say,
	// calls the setter and returns nil. A nil callback makes the property
	// read-only. A negative volume reaches OnVolume as 0 and NaN is
	// refused.
	OnVolume  func(volume float64) error
	OnShuffle func(shuffle bool) error
	OnLoop    func(loop Loop) error
}
