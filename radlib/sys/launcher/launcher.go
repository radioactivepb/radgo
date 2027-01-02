// Package launcher shows a count, a progress bar and an urgent flag on
// the application's own icon in the dock, task bar or launcher: the
// unread count of a mail or chat program, or the progress of a download
// or a long export.
//
//	e, err := launcher.New(ctx, &launcher.Options{
//		DesktopID: "org.example.Chat", // Linux and the BSDs
//		Window:    hwnd,               // Windows: the main window's HWND
//	})
//	if err != nil {
//		return err // ErrUnavailable: nothing to show it on
//	}
//	defer e.Close()
//	e.SetCount(3)      // a "3" badge
//	e.SetProgress(0.4) // a bar 40% full
//	e.SetProgress(-1)  // no bar
//	e.SetUrgent(true)  // ask for the user's attention
//
// The setters may be called from any goroutine on Linux, the BSDs and
// Windows. On macOS, AppKit requires New, the setters and Close to run
// on the main thread, inside a running NSApplication.
//
// # Per platform
//
// On Linux and the BSDs, the Entry sends the
// com.canonical.Unity.LauncherEntry Update signal on the session bus
// for application://DesktopID.desktop, with the whole state each time.
// KDE Plasma's task manager, Ubuntu's dock, Dash to Dock, Plank and
// others honour it; a desktop with no such launcher ignores it, and so
// does one that finds no .desktop file of that name (the app's desktop
// file must be installed, and its name match DesktopID). Call Close
// before the program exits: Ubuntu's dock and Dash to Dock forget an
// entry whose bus connection closes, but Plasma 5.27 keeps showing the
// last state. After a crash, a setter sends the whole state again, so
// SetCount(0) at start clears a badge left behind.
// Several Entries with one DesktopID in a program show as one: each
// setter changes only its own part, and Close takes away what that
// Entry set last and leaves the rest.
//
// On Windows, the Entry uses the task bar button of Options.Window
// (ITaskbarList3): SetProgress sets the button's progress bar,
// SetCount an overlay icon (a red disc with the count, "99+" above
// 99) and SetUrgent flashes the button until the window comes to the
// foreground (FlashWindowEx). FlashWindowEx runs on the goroutine that
// called SetUrgent or Close, after the Entry's lock is released, because
// it may send a message to the window and wait for the window's thread;
// the COM calls run on a thread of the Entry's own, and the setter waits
// for them. The button exists only once the window
// has been shown; calls made before then fail. Explorer makes the
// button anew, without overlay or progress, when a hidden window is
// shown again and when Explorer restarts; the Entry then sends both
// again. It learns of the new button (TaskbarButtonCreated) through a
// hook on the window's thread, which must be handling its messages.
// For another program's window there is no hook: set them again
// yourself.
//
// On macOS, the Entry uses the application's dock tile: SetCount sets
// its badge label, SetProgress draws a progress bar over the
// application's icon, and SetUrgent bounces the icon once
// (requestUserAttention: with NSInformationalRequest); the request
// stays, and the dock icon marked, until the application is activated
// or SetUrgent(false) withdraws it. Options are not used.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). On a Mac (Apple silicon, macOS 27) the badge,
// the progress bar at several values, their removal and the bounce were
// looked at on the Dock. On a Windows 11 x64 PC the live test's calls all
// succeeded, and the count and the progress bar were looked at on the task
// bar button; the flashing was not. On Linux the signal was received by
// the real code of KDE Plasma 5.27.12's task manager and Ubuntu's dock
// 90ubuntu3 on a private bus, and each showed it as sent; neither was
// looked at on screen, and other launchers were not tried.
package launcher

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"unicode/utf8"
)

// ErrUnavailable is returned by New when the system has nothing to show
// the state on: no session bus (Linux and the BSDs), no task bar
// (Windows), no AppKit (macOS), or another system.
var ErrUnavailable = errors.New("launcher: no dock, task bar or launcher")

// Options says which application and window the Entry is for.
type Options struct {
	// DesktopID is the application's desktop entry ID: the name of its
	// .desktop file, with or without the ".desktop" suffix
	// ("org.example.Chat"). Linux and the BSDs need it; elsewhere it is
	// not used.
	DesktopID string
	// Window is the native handle of the application's main window: its
	// HWND on Windows, which needs it. Elsewhere it is not used.
	Window uintptr
}

// MaxDesktopIDLen is the longest DesktopID New accepts, in bytes.
const MaxDesktopIDLen = 255

// ErrClosed is returned by the setters of a closed Entry.
var ErrClosed = errors.New("launcher: entry closed")

// Entry is the application's icon in the dock, task bar or launcher.
type Entry struct {
	mu     sync.Mutex
	st     state
	be     backend
	closed bool
}

// backend is one platform's way of showing the state. apply shows st,
// in which what changed (or was set again); close clears what the
// backend shows, st being the state shown last, and frees it.
type backend interface {
	apply(st state, what field) error
	close(st state) error
}

// field names the part of the state a setter changed.
type field uint8

const (
	fieldCount field = 1 << iota
	fieldProgress
	fieldUrgent
	fieldAll = fieldCount | fieldProgress | fieldUrgent
)

// New starts showing state on the application's icon, with no count,
// no progress bar and no urgent flag. A nil o means all defaults, which
// is enough on macOS only. ctx bounds the connection to the session bus
// on Linux and the BSDs. New returns ErrUnavailable when there is
// nothing to show the state on, and another error for bad Options: an
// empty or malformed DesktopID on Linux and the BSDs, no Window on
// Windows.
func New(ctx context.Context, o *Options) (*Entry, error) {
	if o == nil {
		o = &Options{}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	be, err := newBackend(ctx, o)
	if err != nil {
		return nil, err
	}
	return &Entry{st: initialState(), be: be}, nil
}

// SetCount shows n on the icon, as a badge; n <= 0 takes the badge
// away.
func (e *Entry) SetCount(n int) error {
	return e.set(fieldCount, func(s *state) { s.count = clampCount(n) })
}

// SetProgress shows a progress bar p full, from 0 to 1 (more than 1
// shows a full bar). A negative p or NaN takes the bar away.
func (e *Entry) SetProgress(p float64) error {
	return e.set(fieldProgress, func(s *state) { s.progress = clampProgress(p) })
}

// SetUrgent asks for the user's attention (on true) or withdraws the
// request (on false). The desktop usually withdraws it by itself when
// the user switches to the application.
func (e *Entry) SetUrgent(on bool) error {
	return e.set(fieldUrgent, func(s *state) { s.urgent = on })
}

func (e *Entry) set(what field, f func(*state)) error {
	err := e.setLocked(what, f)
	e.flush()
	return err
}

func (e *Entry) setLocked(what field, f func(*state)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	old := e.st
	f(&e.st)
	if err := e.be.apply(e.st, what); err != nil {
		e.st = old
		return err
	}
	return nil
}

// flush runs the backend's work that must not hold e.mu (#571). be is
// set once in New, so reading it unlocked is safe.
func (e *Entry) flush() {
	if fl, ok := e.be.(flusher); ok {
		fl.flush()
	}
}

// Close takes the count, the progress bar and the urgent flag away and
// releases the Entry. On Windows and macOS it clears only what the
// Entry set, so a flash or attention request started elsewhere on the
// same window stays. Closing a closed Entry does nothing.
func (e *Entry) Close() error {
	err := e.closeLocked()
	e.flush()
	return err
}

func (e *Entry) closeLocked() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	return e.be.close(e.st)
}

// state is what an Entry shows.
type state struct {
	count    int     // 0: no badge
	progress float64 // < 0: no bar
	urgent   bool
}

func initialState() state { return state{progress: -1} }

// set returns the fields of st that differ from initialState: what
// Close has to clear. A field the Entry never set is left alone, so
// that closing it does not stop, say, a flash another part of the
// program started on the same window.
func (st state) set() field {
	var f field
	init := initialState()
	if st.count != init.count {
		f |= fieldCount
	}
	if st.progress != init.progress {
		f |= fieldProgress
	}
	if st.urgent != init.urgent {
		f |= fieldUrgent
	}
	return f
}

// clampCount maps SetCount's argument to the shown count: 0 (none) for
// n <= 0.
func clampCount(n int) int { return max(n, 0) }

// clampProgress maps SetProgress's argument to the shown fraction: -1
// (no bar) for a negative p or NaN, at most 1.
func clampProgress(p float64) float64 {
	if p < 0 || math.IsNaN(p) {
		return -1
	}
	return min(p, 1)
}

// desktopID checks and normalises Options.DesktopID: no ".desktop"
// suffix, no slash or control character, valid UTF-8.
func desktopID(id string) (string, error) {
	id = strings.TrimSuffix(id, ".desktop")
	switch {
	case id == "":
		return "", errors.New("launcher: Options.DesktopID is empty")
	case len(id) > MaxDesktopIDLen:
		return "", errors.New("launcher: Options.DesktopID is too long")
	case !utf8.ValidString(id):
		return "", errors.New("launcher: Options.DesktopID is not valid UTF-8")
	case strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '/' }):
		return "", errors.New("launcher: Options.DesktopID has a slash or a control character")
	}
	return id, nil
}
