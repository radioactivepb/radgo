package elevate

import "context"

// Start asks for administrator rights through the platform's prompt and
// starts the helper. It returns once the helper has answered on the
// channel, or with ErrCancelled (the user said no), ErrDenied (not
// authorized, wrong password, no polkit agent), ErrUnsupported (no
// pkexec, inside Flatpak or Snap, or a system this build does not
// support), a *PathError wrapping ErrInsecurePath, or ctx's error. When
// ctx ends after the helper started, its channel is closed and it exits.
//
// On KDE Plasma a prompt that the user cancels gives ErrDenied: its
// password prompt does not say that it was cancelled. So show ErrDenied as
// "nothing was done", not as a fault.
//
// On Linux and macOS the prompt runs inside the platform's tool, so
// Start has no timeout of its own while the prompt is open: give ctx one
// if the caller should not wait for the user indefinitely.
func Start(ctx context.Context, opt *Options) (*Helper, error) {
	o, err := checkOptions(opt)
	if err != nil {
		return nil, err
	}
	return start(ctx, o)
}

// CheckPath applies the rule for where a helper must live (see the
// package doc) to the program at p, a clean absolute path without links:
// it returns nil when only an administrator can change it, and otherwise
// a *PathError. Start does this itself. It is for a helper that writes
// beside its own program: any program can start the helper without Start,
// also a copy of it that lies somewhere else.
//
// Experimental: new in 1.3.
func CheckPath(p string) error { return checkPath(p) }

// CheckFolder is CheckPath's rule for a folder that programs are to be put
// in: only an administrator can change what is in it, and nobody else can
// put another folder in its place.
//
// Experimental: new in 1.2.
func CheckFolder(p string) error { return checkFolder(p) }

// IsElevated reports whether this process has administrator rights:
// effective user ID 0 on Linux and macOS, an elevated token
// (TokenElevation) on Windows. When it cannot tell, it reports false.
func IsElevated() bool { return sys.elevated() }
