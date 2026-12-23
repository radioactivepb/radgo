package nowplaying

// Portable parts of the Windows backend (smtc_windows.go), so they can
// be tested on every platform.

import (
	"net/url"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
)

// windowAppID returns the AppUserModelID to put on the Session's hidden
// window, or "" for none. The program's own window (Options.Window) is
// left alone: an ID would change its taskbar group and pinning.
func windowAppID(o *Options) string {
	if o.Window != 0 || !winshell.ValidAppID(o.DesktopEntry) {
		return ""
	}
	return o.DesktopEntry
}

// WinRT signatures of the SMTC event handler delegates
// (wincom.ParameterizedIID turns them into IIDs).
const (
	sigTypedEventHandler = "pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};"
	sigSMTC              = "rc(Windows.Media.SystemMediaTransportControls;{99fa3ff4-1742-42a6-902e-087d41f965ec})"

	sigButtonHandler = sigTypedEventHandler + sigSMTC +
		";rc(Windows.Media.SystemMediaTransportControlsButtonPressedEventArgs;{b7f47116-a56f-4dc8-9e11-92031f4a87c2}))"
	sigPositionHandler = sigTypedEventHandler + sigSMTC +
		";rc(Windows.Media.PlaybackPositionChangeRequestedEventArgs;{b4493f88-eb28-4961-9c14-335e44f3e125}))"
	sigShuffleHandler = sigTypedEventHandler + sigSMTC +
		";rc(Windows.Media.ShuffleEnabledChangeRequestedEventArgs;{49b593fe-4fd0-4666-a314-c0e01940d302}))"
	sigRepeatHandler = sigTypedEventHandler + sigSMTC +
		";rc(Windows.Media.AutoRepeatModeChangeRequestedEventArgs;{ea137efa-d852-438e-882b-c990109a78f4}))"
)

// SystemMediaTransportControlsButton values.
const (
	smtcPlay        = 0
	smtcPause       = 1
	smtcStop        = 2
	smtcFastForward = 4
	smtcRewind      = 5
	smtcNext        = 6
	smtcPrevious    = 7
)

// buttonCommand returns the command for an SMTC button, and false for a
// button the Session does not offer (Record, the channel buttons).
func buttonCommand(button int32) (cmdKind, bool) {
	switch button {
	case smtcPlay:
		return cmdPlay, true
	case smtcPause:
		return cmdPause, true
	case smtcStop:
		return cmdStop, true
	case smtcFastForward:
		return cmdSkipForward, true
	case smtcRewind:
		return cmdSkipBackward, true
	case smtcNext:
		return cmdNext, true
	case smtcPrevious:
		return cmdPrevious, true
	}
	return 0, false
}

// MediaPlaybackStatus values.
const (
	smtcClosed  = 0
	smtcStopped = 2
	smtcPlaying = 3
	smtcPaused  = 4
)

func toSMTCStatus(s Status) uintptr {
	switch s {
	case Playing:
		return smtcPlaying
	case Paused:
		return smtcPaused
	}
	return smtcStopped
}

// MediaPlaybackAutoRepeatMode values are LoopNone, LoopTrack and
// LoopPlaylist's own: None 0, Track 1, List 2.
func toSMTCLoop(l Loop) uintptr { return uintptr(l) }

// fromSMTCLoop returns the Loop for a MediaPlaybackAutoRepeatMode; an
// unknown one is not valid, and the Session drops it.
func fromSMTCLoop(m int32) Loop { return Loop(m) }

// MediaPlaybackType values.
const (
	smtcMusic = 1
	smtcVideo = 2
)

func toSMTCType(k Kind) uintptr {
	if k == Video {
		return smtcVideo
	}
	return smtcMusic
}

// ticks returns d as a WinRT TimeSpan, a count of 100 ns.
func ticks(d time.Duration) int64 { return int64(d / 100) }

// fromTicks returns a TimeSpan as a Duration, saturated.
func fromTicks(t int64) time.Duration {
	const limit = int64(1<<63-1) / 100
	switch {
	case t > limit:
		return time.Duration(1<<63 - 1)
	case t < -limit:
		return time.Duration(-1 << 63)
	}
	return time.Duration(t) * 100
}

// int64Args returns the call arguments for a 64-bit value passed by
// value: one word on 64-bit Windows, two (low first) on 32-bit.
func int64Args(v int64, wordBytes uintptr) []uintptr {
	if wordBytes == 8 {
		return []uintptr{uintptr(v)}
	}
	return []uintptr{uintptr(uint32(v)), uintptr(uint32(uint64(v) >> 32))}
}

// artFilePath returns the local path of a file:// art URL with a drive
// letter, as C:\Music\cover.jpg, or "" for any other URL. UNC paths
// (file://server/share) are refused: reading one would send the user's
// credentials to that server.
func artFilePath(u string) string {
	p, err := url.Parse(u)
	if err != nil || !strings.EqualFold(p.Scheme, "file") || (p.Host != "" && !strings.EqualFold(p.Host, "localhost")) {
		return ""
	}
	path := strings.TrimPrefix(p.Path, "/")
	if len(path) < 3 || !(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') || path[1] != ':' || path[2] != '/' {
		return ""
	}
	if strings.HasPrefix(path[2:], "//") || strings.ContainsAny(path, "\x00") {
		return ""
	}
	return strings.ReplaceAll(path, "/", `\`)
}

// joinNames joins artists for systems with one text field.
func joinNames(l []string) string { return strings.Join(l, ", ") }
