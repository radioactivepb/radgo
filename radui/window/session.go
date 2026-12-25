package window

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Sessions (#280): the desktop remembers where an app's windows were, and
// Options.SessionName asks for a window's old place. Only the Wayland
// backend has them (wlsession_linux.go).

// ErrNoSessions is returned by App.OpenSession where the desktop does not
// remember windows. It matches errors.ErrUnsupported.
//
// Experimental: see App.OpenSession.
var ErrNoSessions error = unsupportedError("window: the desktop has no window sessions")

var (
	errSessionOpen    = errors.New("window: the app has a session already")
	errSessionTimeout = errors.New("window: the desktop did not answer about the session")
)

const (
	maxSessionName = 1024 // bytes; Wayland takes about 4000
	maxSessionID   = 4000
)

// sessionBackend is implemented by backends with sessions.
type sessionBackend interface {
	openSession(id string) (string, error)
}

// OpenSession has the desktop remember the app's windows, those opened with
// Options.SessionName, from one run to the next: which of place, size,
// workspace, maximized and the like, and for how long, is the desktop's
// choice. Call it after NewApp and before the first NewWindow.
//
// id is what an earlier run got from OpenSession, or "" for a new session.
// The result is the id to save for the next run. It differs from id when the
// desktop has forgotten that session (or id is no valid one): the windows
// then open as new ones. Desktops don't know each other's sessions, so an
// app used under several saves an id for each value of XDG_CURRENT_DESKTOP.
//
// An app has one session. A second copy of the app that opens the session of
// the first takes it over: the first one's windows stay as they are, and are
// no longer remembered. So give each copy a session of its own, or let
// only one copy run (package app/instance).
//
// It waits for the desktop's answer, for at most 2 seconds. On Wayland it
// needs xdg-session-management-v1; without that, on X11, macOS and Windows,
// the error is ErrNoSessions, which matches errors.ErrUnsupported, and
// SessionName does nothing.
//
// Experimental: xdg-session-management-v1 is still in staging and may
// change, and no other system has anything like it yet. Checked with KDE
// Plasma 6.8 and against a fake compositor.
func (a *App) OpenSession(id string) (string, error) {
	if a.err != nil {
		return "", a.err
	}
	if a.closed {
		return "", errAppClosed
	}
	sb, ok := a.be.(sessionBackend)
	if !ok {
		return "", ErrNoSessions
	}
	if !validSessionString(id, maxSessionID) {
		id = "" // no desktop gave out this one; some end the connection over it
	}
	return sb.openSession(id)
}

func validSessionString(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.Contains(s, "\x00")
}

// checkSessionName refuses an Options.SessionName that the desktop would:
// some end the connection over it.
func (a *App) checkSessionName(name string) error {
	if name == "" {
		return nil
	}
	if !validSessionString(name, maxSessionName) {
		return fmt.Errorf("window: a session name must be UTF-8 text without NUL, of at most %d bytes", maxSessionName)
	}
	for _, w := range a.windows {
		if w.sessionName == name {
			return fmt.Errorf("window: a window with the session name %q is open already", name)
		}
	}
	return nil
}
