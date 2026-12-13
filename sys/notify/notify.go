// Package notify shows desktop notifications: the banners and bubbles a
// program raises for new mail, a finished download or an incoming call,
// with optional buttons the user can click.
//
// On Linux and the BSDs it speaks the freedesktop.org notification
// protocol (org.freedesktop.Notifications on the session bus, served by
// KDE Plasma, GNOME Shell, dunst, mako and others) and, inside a Flatpak
// or Snap sandbox or when no notification server answers, the XDG desktop
// portal's Notification interface. On macOS it uses the
// UserNotifications framework when the program runs from an .app bundle,
// and AppleScript's display notification otherwise.
//
// Basic use:
//
//	n, err := notify.New(ctx, &notify.Options{AppName: "Example"})
//	if err != nil { ... }
//	defer n.Close()
//	id, err := n.Send(ctx, notify.Notification{
//		Title:   "Download finished",
//		Body:    "report.pdf is ready",
//		Actions: []notify.Action{{ID: "open", Label: "Open"}},
//	})
//	for ev := range n.Events() {
//		if ev.ID == id && ev.Action == "open" { ... }
//	}
//
// With a context that has no deadline, such as context.Background(), a
// stuck server makes New, Send, Withdraw and Capabilities wait without
// limit, unless Options.CallTimeout is set; the recommended setting is
//
//	notify.New(ctx, &notify.Options{AppName: "Example", CallTimeout: notify.RecommendedCallTimeout})
//
// Send, Withdraw and Capabilities then stop after CallTimeout with
// context.DeadlineExceeded rather than hang; the bound covers the whole
// method call. New bounds each setup request to the server separately
// (so a stuck portal does not use up the time the freedesktop fallback
// needs), and reports a server that does not answer in time as
// ErrUnavailable. A deadline on the context replaces the bound, longer
// or shorter.
//
// Clicks on the notification's body arrive as the action DefaultAction.
// Which features show depends on the notification server: some ignore
// actions, images, sounds or urgency, and Capabilities lists what the
// server says it supports.
//
// # Status
//
// Experimental: the freedesktop.org and portal backends have been tested
// against a fake notification server and a fake portal on a private bus,
// not against KDE Plasma, GNOME Shell, dunst, mako or xdg-desktop-portal
// themselves. The macOS backend compiles but has never run on a Mac.
package notify

import (
	"context"
	"errors"
	"image"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultAction is the action ID of a click on the notification itself
// rather than on a button. Include an Action with this ID (its label is
// usually not shown) to be told about such clicks; macOS and the portal
// always report them.
const DefaultAction = "default"

// Urgency is how important a notification is. Servers may show critical
// notifications until dismissed, and hide low ones during do-not-disturb.
type Urgency byte

// Urgency levels. Critical notifications stay until dismissed on most
// desktops.
const (
	Normal Urgency = iota
	Low
	Critical
)

// Action is a button on a notification.
type Action struct {
	ID    string // reported in Event.Action
	Label string // the button's text
}

// Notification is what to show. Only Title is required.
type Notification struct {
	// ID identifies the notification for replacing and withdrawing it.
	// Sending with the ID of a notification still showing replaces it in
	// place. Empty means a new ID, which Send returns.
	ID string

	Title string
	Body  string // plain text; some servers render a little markup

	// Icon is an icon theme name ("mail-unread") or an absolute file
	// path. Image, if set, is shown instead, as a picture such as a
	// contact's photo or an album cover.
	Icon  string
	Image image.Image

	Actions []Action
	Urgency Urgency

	// Timeout is how long the notification stays up: 0 is the server's
	// default, a negative value means until the user dismisses it. The
	// freedesktop protocol counts whole milliseconds; a positive Timeout
	// is rounded up to one (servers may ignore it; the portal and macOS
	// do).
	Timeout time.Duration

	// Category is a freedesktop category such as "email.arrived" or
	// "transfer.complete" (hint only).
	Category string
	// Sound is a sound theme name ("message-new-instant"); Silent asks
	// for no sound at all.
	Sound  string
	Silent bool
	// Transient notifications skip the notification history.
	Transient bool
}

// CloseReason says why a notification went away.
type CloseReason uint32

const (
	ClosedUnknown   CloseReason = 0 // the server gave no reason
	ClosedExpired   CloseReason = 1 // its timeout ran out
	ClosedDismissed CloseReason = 2 // the user dismissed it
	ClosedWithdrawn CloseReason = 3 // the program withdrew it
)

// Event is something the user did with a notification.
type Event struct {
	ID string // the notification's ID, as Send returned it

	// Action is the clicked action's ID (DefaultAction for the body), or
	// empty when the notification closed.
	Action string

	// Closed is set when the notification went away, with the reason.
	Closed bool
	Reason CloseReason

	// ActivationToken, when the server sends one with an action, lets a
	// Wayland program raise its window in response (xdg-activation).
	ActivationToken string
}

// Options configure a Notifier.
type Options struct {
	// AppName is the program's name as the server shows it.
	AppName string
	// AppIcon is the program's icon: a theme name or absolute path.
	AppIcon string
	// DesktopEntry is the program's desktop file name without .desktop
	// (its app ID, "org.example.App"). KDE and GNOME use it to group
	// notifications and apply the user's per-app settings.
	DesktopEntry string
	// Backend forces a backend; empty picks one (see the package doc).
	Backend Backend
	// CallTimeout, if positive, bounds New's setup requests (each one
	// separately) and Send, Withdraw and Capabilities when the context
	// they were given has no deadline, so a call with
	// context.Background() cannot hang on a stuck notification server.
	// It never shortens or lengthens a deadline the caller set. Zero or
	// negative means no bound; RecommendedCallTimeout is the recommended
	// value. (It is not Notification.Timeout, which is how long a
	// notification stays on screen.)
	CallTimeout time.Duration
}

// RecommendedCallTimeout is the recommended Options.CallTimeout: 25 seconds,
// the reply timeout libdbus and GDBus use. It is not applied unless set,
// so that zero keeps its old meaning of no bound.
const RecommendedCallTimeout = 25 * time.Second

// Backend names a way of showing notifications.
type Backend string

const (
	Freedesktop Backend = "freedesktop" // org.freedesktop.Notifications
	Portal      Backend = "portal"      // org.freedesktop.portal.Notification
	MacOS       Backend = "macos"       // UserNotifications or AppleScript
)

// Errors.
var (
	ErrUnavailable = errors.New("notify: no notification service")
	ErrClosed      = errors.New("notify: notifier closed")
	ErrUnknownID   = errors.New("notify: no such notification")
)

// backend is one notification transport.
type backend interface {
	send(ctx context.Context, id string, n *Notification) error
	withdraw(ctx context.Context, id string) error
	capabilities(ctx context.Context) ([]string, error)
	close() error
}

// Notifier sends notifications and reports what the user does with
// them. It is safe for use by several goroutines.
type Notifier struct {
	b       backend
	kind    Backend
	timeout time.Duration // Options.CallTimeout
	events  chan Event
	next    atomic.Uint64
	mu      sync.Mutex
	closed  bool
}

// New connects to the platform's notification service. A nil o means
// all defaults. ctx bounds the connection and setup calls (not later
// Send calls); cancel it or give it a deadline to stop a stuck
// notification server from blocking New. When ctx has no deadline and
// o.CallTimeout is positive, each setup request is bounded by
// CallTimeout, as in keyring.Open; with a zero CallTimeout and no
// deadline, a stuck server blocks New. The macOS backend does no
// waiting I/O and ignores ctx.
func New(ctx context.Context, o *Options) (*Notifier, error) {
	if o == nil {
		o = &Options{}
	}
	n := &Notifier{events: make(chan Event, 64), timeout: o.CallTimeout}
	b, kind, err := open(ctx, *o, n.emit)
	if err != nil {
		return nil, err
	}
	n.b, n.kind = b, kind
	return n, nil
}

// Backend reports which backend New chose.
func (n *Notifier) Backend() Backend { return n.kind }

// emit queues an event; when the program doesn't read Events and the
// buffer is full, the oldest event is dropped.
func (n *Notifier) emit(e Event) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	for {
		select {
		case n.events <- e:
			return
		default:
			select {
			case <-n.events:
			default:
			}
		}
	}
}

// Events delivers clicks and closes. It is closed by Close. The channel
// holds 64 events; past that the oldest are dropped.
func (n *Notifier) Events() <-chan Event { return n.events }

// Send shows a notification and returns its ID.
func (n *Notifier) Send(ctx context.Context, msg Notification) (string, error) {
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	if closed {
		return "", ErrClosed
	}
	if msg.Title == "" {
		return "", errors.New("notify: notification has no title")
	}
	id := msg.ID
	if id == "" {
		id = "n" + strconv.FormatUint(n.next.Add(1), 10)
	}
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return id, n.b.send(ctx, id, &msg)
}

// bound returns ctx with the CallTimeout deadline when it has none and
// CallTimeout is positive.
func (n *Notifier) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	return bound(ctx, n.timeout)
}

// bound returns ctx with the timeout deadline when ctx has none and
// timeout is positive.
func bound(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// Withdraw removes a notification the program sent.
func (n *Notifier) Withdraw(ctx context.Context, id string) error {
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return n.b.withdraw(ctx, id)
}

// Capabilities lists the optional features the server supports, using
// the freedesktop names: "actions", "body", "body-markup", "icon-static",
// "persistence", "sound" and others. The portal and macOS report a fixed
// list.
func (n *Notifier) Capabilities(ctx context.Context) ([]string, error) {
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return n.b.capabilities(ctx)
}

// Close disconnects and closes Events. Notifications already shown stay.
func (n *Notifier) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	n.mu.Unlock()
	err := n.b.close()
	n.mu.Lock()
	close(n.events)
	n.mu.Unlock()
	return err
}
