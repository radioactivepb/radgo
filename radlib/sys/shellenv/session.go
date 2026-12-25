package shellenv

import (
	"context"
	"errors"
)

// ErrNoSession is returned by SessionEnviron when the user has no open
// graphical session.
var ErrNoSession = errors.New("shellenv: no graphical session is open")

// SessionVariables returns the names of the variables SessionEnviron can
// return: those that say where the desktop is and which one it is. The
// slice is the caller's.
//
// Experimental: new in 0.7.
func SessionVariables() []string {
	return []string{
		"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_SESSION_TYPE",
		"XDG_CURRENT_DESKTOP", "KDE_SESSION_VERSION", "KDE_FULL_SESSION", "DESKTOP_SESSION",
		"GNOME_DESKTOP_SESSION_ID", "DBUS_SESSION_BUS_ADDRESS",
	}
}

// SessionEnviron returns the variables of the user's graphical session, as
// "NAME=value" strings, so that a program started over ssh or by a service
// can open a window there and reach the desktop. It asks systemd's logind
// for the session and the systemd user manager for the values.
//
// Only the names in SessionVariables are returned. One of them that is not
// returned is unset in the session, so drop all of them from the
// environment before adding these; otherwise a DISPLAY that ssh -X
// forwarded stays:
//
//	env, err := shellenv.SessionEnviron(ctx)
//	if err != nil {
//		return err
//	}
//	names := shellenv.SessionVariables()
//	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
//		name, _, _ := strings.Cut(kv, "=")
//		return slices.Contains(names, name)
//	})
//	cmd.Env = append(cmd.Env, env...)
//
// Set all of them or none: programs choose by these variables where they
// keep their secrets, and one started with half of them may not find, or
// may discard, what it stored before.
//
// With two graphical sessions open for one user the user manager holds the
// variables of whichever set them last.
//
// It returns an error matching ErrNoSession when the user has no graphical
// session, and also while a session is starting, before its desktop has
// told systemd where the display is, so a service that runs at login may
// try again. A desktop that never tells systemd, as with some bare window
// managers, always gets it. SessionEnviron returns an error
// matching errors.ErrUnsupported outside Linux and on a system without
// logind or a systemd user manager, and the context's error when it ends
// first. A context without a deadline is given 10 seconds.
//
// Experimental: new in 0.7.
func SessionEnviron(ctx context.Context) ([]string, error) {
	return sessionEnviron(ctx)
}
