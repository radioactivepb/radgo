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

// IsElevated reports whether this process has administrator rights:
// effective user ID 0 on Linux and macOS, an elevated token
// (TokenElevation) on Windows. When it cannot tell, it reports false.
func IsElevated() bool { return sys.elevated() }
