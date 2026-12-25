// Package idle reports how long the user has been away from the
// keyboard and mouse, and whether the screen is locked: for "away"
// presence in chat programs, pausing work while nobody watches, or
// locking a password manager with the screen.
//
//	d, err := idle.Time(ctx)      // time since the last input
//	locked, err := idle.Locked(ctx)
//	events, err := idle.Watch(ctx, 5*time.Minute)
//	for ev := range events {
//		setPresence(ev.Idle || ev.Locked)
//	}
//
// On Linux idle time comes from GNOME's Mutter IdleMonitor,
// org.freedesktop.ScreenSaver (KDE and others) or systemd-logind's idle
// hint, and the lock state from the screen saver service or logind. On
// macOS both come from IOKit and the window server. On Windows idle time
// comes from GetLastInputInfo, the lock state from the session's flags
// (WTSQuerySessionInformationW), and lock changes from session
// notifications to a hidden window, so Watch hears of them at once.
// Wayland programs that have a window can also use the compositor's idle
// protocol, which radui exposes.
//
// # Status
//
// Experimental: the Linux backend (built on every Unix except macOS, so
// on the BSDs too) has been tested against fake Mutter, screen saver and
// logind services on a private bus, not against the real ones. On a Mac
// (Apple silicon, macOS 27) the idle time agreed with the system's own
// and Watch reported it, before 0.7.0; locking and unlocking have not
// been tried there, where locks are noticed by polling. The Windows
// backend is new in 0.3; its idle-time and watch tests run on GitHub's
// Windows machines, and lock, unlock, idle and active again were tried
// by hand on Windows 11.
package idle

import (
	"context"
	"errors"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// ErrUnsupported is returned when no source of idle time or lock state
// is available.
var ErrUnsupported = errs.Unsupported("idle: not available on this system")

// Event reports a change: the user went idle (past the Watch threshold)
// or came back, or the screen locked or unlocked.
type Event struct {
	Idle   bool          // idle for at least the threshold
	Locked bool          // the screen is locked
	For    time.Duration // the idle time when the event was made
}

// Watch reports changes of the idle and lock state until ctx ends,
// which closes the channel. The user counts as idle after threshold
// without input. The current state is sent first.
func Watch(ctx context.Context, threshold time.Duration) (<-chan Event, error) {
	if threshold <= 0 {
		return nil, errors.New("idle: threshold must be positive")
	}
	src := newSource()
	if _, err := src.idleTime(ctx); err != nil {
		if _, lerr := src.locked(ctx); lerr != nil {
			src.close()
			return nil, err
		}
	}
	ch := make(chan Event, 8)
	lockCh, stop := lockEvents(ctx)
	go func() {
		defer close(ch)
		defer stop()
		defer src.close()
		poll := min(max(threshold/4, time.Second), 5*time.Second)
		tick := time.NewTicker(poll)
		defer tick.Stop()
		var last Event
		first := true
		check := func(lockKnown *bool) {
			d, err := src.idleTime(ctx)
			ev := Event{For: d, Idle: err == nil && d >= threshold, Locked: last.Locked}
			if lockKnown != nil {
				ev.Locked = *lockKnown
			} else if l, err := src.locked(ctx); err == nil {
				ev.Locked = l
			}
			if first || ev.Idle != last.Idle || ev.Locked != last.Locked {
				first = false
				last = ev
				select {
				case ch <- ev:
				case <-ctx.Done():
				}
			}
		}
		check(nil)
		for {
			select {
			case <-ctx.Done():
				return
			case l, ok := <-lockCh:
				if !ok {
					lockCh = nil
					continue
				}
				check(&l)
			case <-tick.C:
				check(nil)
			}
		}
	}()
	return ch, nil
}

// source gives Watch the idle time and lock state. The Linux one keeps its
// bus connections between polls.
type source interface {
	idleTime(context.Context) (time.Duration, error)
	locked(context.Context) (bool, error)
	close()
}

// plainSource calls Time and Locked.
type plainSource struct{}

func (plainSource) idleTime(ctx context.Context) (time.Duration, error) { return Time(ctx) }
func (plainSource) locked(ctx context.Context) (bool, error)            { return Locked(ctx) }
func (plainSource) close()                                              {}
