package tray

import (
	"context"
	"errors"

	"git.radon.win/radon/radgo/radlib/sys/launcher"
	"git.radon.win/radon/radgo/radui/widget"
)

// BadgeOptions say which app a Badge is for.
//
// Experimental: sys/launcher is not Stable, macOS is untried, and on Windows
// nobody has looked at what it shows.
type BadgeOptions struct {
	// DesktopID is the app's desktop entry ID: the name of its installed
	// .desktop file, without ".desktop", which is usually the same as
	// window.Options.AppID ("org.example.Chat"). Linux and the BSDs
	// need it; elsewhere it is not used.
	DesktopID string
}

// Badge shows a count, a progress bar and an urgent flag on the app's
// own icon in the dock, task bar or launcher, through radlib's
// sys/launcher: an unread count, the progress of a download. Use it on
// the UI goroutine only, which on macOS is the main thread AppKit
// needs.
//
// Experimental: sys/launcher is not Stable, macOS is untried, and on Windows
// nobody has looked at what it shows.
type Badge struct {
	e *launcher.Entry
}

// NewBadge starts showing state on the icon of the app whose window r
// shows; on Windows that window's task bar button carries it, so r
// must be shown in a window by then. ctx bounds the connection to the
// session bus on Linux and the BSDs. It returns an error matching
// launcher.ErrUnavailable when there is nothing to show the state on,
// and another error for a nil r, an empty DesktopID on Linux and the
// BSDs, or a Root with no window on Windows.
//
// Experimental: sys/launcher is not Stable, macOS is untried, and on Windows
// nobody has looked at what it shows.
func NewBadge(ctx context.Context, r *widget.Root, o *BadgeOptions) (*Badge, error) {
	if r == nil {
		return nil, errors.New("tray: nil Root")
	}
	if o == nil {
		o = &BadgeOptions{}
	}
	lo := &launcher.Options{DesktopID: o.DesktopID}
	if w := r.Window(); w != nil {
		lo.Window = w.Native() // the HWND on Windows, which is where it is used
	}
	e, err := launcher.New(ctx, lo)
	if err != nil {
		return nil, err
	}
	return &Badge{e: e}, nil
}

// SetCount shows n on the icon; n <= 0 takes the count away.
func (b *Badge) SetCount(n int) error { return b.e.SetCount(n) }

// SetProgress shows a progress bar p full, from 0 to 1; a negative p
// takes the bar away.
func (b *Badge) SetProgress(p float64) error { return b.e.SetProgress(p) }

// SetUrgent asks for the user's attention on the app's icon (on true)
// or withdraws the request (on false). Not every launcher withdraws it
// when the user switches to the app, so set it back to false then (for
// instance on the window's focus). To ask for attention on one window
// rather than the app, use window.Window.RequestAttention.
func (b *Badge) SetUrgent(on bool) error { return b.e.SetUrgent(on) }

// Close takes the count, the bar and the urgent flag away and releases
// the Badge. Closing a closed Badge does nothing.
func (b *Badge) Close() error { return b.e.Close() }
