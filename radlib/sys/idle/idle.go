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
// On macOS both come from IOKit and the window server. On Windows idle
// time comes from GetLastInputInfo, the lock state from the session's
// flags (WTSQuerySessionInformationW), and lock changes from session
// notifications to a hidden window, so Watch hears of them at once.
//
// # Linux and the BSDs
//
// Idle time comes from the first of these that answers:
//
//   - GNOME's Mutter IdleMonitor;
//   - for Watch under Wayland, the compositor's ext-idle-notify-v1
//     notification (KDE Plasma, Sway, Hyprland and others), on a
//     connection of its own: the program needs no window;
//   - org.freedesktop.ScreenSaver's GetSessionIdleTime (KDE on X11 and
//     others);
//   - systemd-logind's idle hint, where a desktop sets it, or a
//     terminal session's last input.
//
// Under Wayland only GNOME tells how long the user has already been
// idle. On KDE Plasma and the other compositors Time returns
// ErrUnsupported, and Watch is the way to learn it: the compositor
// reports when the threshold has passed without input, counted from the
// call to Watch at the earliest, so a user who was already away is
// reported idle one threshold later. Watch's Event.For is then the
// threshold plus the time since. An inhibitor (a video playing) holds the
// report back on compositors with version 1 of the protocol, such as
// KDE's KWin 5.27.
//
// A compositor that refuses the notification, or hangs up on being asked,
// is taken not to have it. One that drops the connection later, as on a
// restart, is dialed again, at most once in 5 seconds.
//
// The lock state comes from the screen saver service (KDE) or logind's
// LockedHint (GNOME, KDE). A locker that sets neither is not seen.
//
// # Status
//
// Experimental: no real lock and unlock has been tried on a Mac, where
// locks are noticed by polling. The Linux backend was tried against KWin
// 5.27 and GNOME Shell 46 headless (idle, input, lock and unlock), KDE's
// screen locker on X11 (idle time) and systemd-logind 255; not on a real
// desktop, nor on Sway, Hyprland, Xfce or a BSD. On a Windows 11 x64 PC and
// a Mac (Apple silicon, macOS 27) the idle time and lock state agreed with
// the system's own and Watch reported the current state; on Windows lock,
// unlock, idle and active again were tried by hand.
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
//
// threshold must be positive. Where only one of idle time and lock state
// can be read, the other stays false; Watch fails only when neither can.
func Watch(ctx context.Context, threshold time.Duration) (<-chan Event, error) {
	if threshold <= 0 {
		return nil, errors.New("idle: threshold must be positive")
	}
	src := newSource(threshold)
	if _, err := src.idleTime(ctx); err != nil {
		if _, lerr := src.locked(ctx); lerr != nil {
			src.close()
			return nil, err
		}
	}
	ch := make(chan Event, 8)
	lockCh, stop := lockEvents(ctx)
	changed, stopChanged := src.changes(ctx)
	go func() {
		defer close(ch)
		defer stop()
		defer src.close()
		defer stopChanged()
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
			case <-changed:
				check(nil)
			case <-tick.C:
				check(nil)
			}
		}
	}()
	return ch, nil
}

// source gives Watch the idle time and lock state. The Linux one keeps its
// connections between polls. changes returns a channel that receives when
// either may have changed, nil where only polling tells.
type source interface {
	idleTime(context.Context) (time.Duration, error)
	locked(context.Context) (bool, error)
	changes(context.Context) (changed <-chan struct{}, stop func())
	close()
}

// plainSource calls Time and Locked.
type plainSource struct{}

func (plainSource) idleTime(ctx context.Context) (time.Duration, error) { return Time(ctx) }
func (plainSource) locked(ctx context.Context) (bool, error)            { return Locked(ctx) }
func (plainSource) changes(context.Context) (<-chan struct{}, func())   { return nil, func() {} }
func (plainSource) close()                                              {}
