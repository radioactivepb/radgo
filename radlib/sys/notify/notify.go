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
// and AppleScript's display notification otherwise. On Windows it shows
// toasts (the WinRT backend) when Options.DesktopEntry is set, and a
// notification area balloon (the Balloon backend) otherwise; see
// "Windows" below.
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
// With a context that has no deadline, such as context.Background(),
// New, Send, Withdraw and Capabilities are bounded by
// Options.CallTimeout, which defaults to DefaultCallTimeout (25 seconds):
// on a stuck server, Send, Withdraw and Capabilities stop after
// CallTimeout with context.DeadlineExceeded rather than hang; the bound
// covers the whole method call. A negative CallTimeout turns the bound
// off. New bounds each setup request to the server separately
// (so a stuck portal does not use up the time the freedesktop fallback
// needs), and reports a server that does not answer in time as
// ErrUnavailable. A deadline on the context replaces the bound, longer
// or shorter.
//
// Clicks on the notification's body arrive as the action DefaultAction
// (not on macOS outside an .app bundle).
// Which features show depends on the notification server: some ignore
// actions, images, sounds or urgency, and Capabilities lists what the
// server says it supports.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), but for the names marked Experimental: the
// backends Portal and Balloon, and Options.StartOnClick with what belongs
// to it. New can still choose those two backends by itself.
//
// The freedesktop.org and portal backends are tested against
// a fake notification server and a fake portal on a private bus. On KDE
// Plasma 6.8 the freedesktop.org backend was also tried by hand (0.2): a
// click on a button and one on the body arrived, and so did the close when
// the user dismissed a notification. It has not been tried with GNOME
// Shell, dunst or mako, and the portal backend has not run against
// xdg-desktop-portal itself. On macOS the AppleScript route, for a
// program outside an app bundle, was tried by hand (0.2): a banner
// showed. Clicks on macOS are new in 0.7.1 and were tried by hand on
// macOS 27 with an ad hoc signed app: clicks on the notification and on
// its buttons arrived, with the app in front and behind another one. The
// Windows balloon backend's message handling is tested with a fake shell.
// The Windows backends compile for 386, amd64 and arm64. A WinRT toast
// with a picture and a button was tried by hand on Windows 11 (0.3), and so
// was a click on one that starts the program (0.6.0); the balloon backend has
// not been tried by hand.
//
// # The portal
//
// The portal shows no file path as Icon and ignores AppIcon, Sound, Silent,
// Transient and Timeout. It never reports that a notification closed,
// so don't wait for an Event with Closed in a Flatpak or Snap.
//
// # macOS
//
// From an .app bundle, Send waits for macOS's answer. It returns an error
// matching ErrUnavailable when macOS does not let the program notify, and
// that error also matches fs.ErrPermission when macOS has said no: the
// user turned the program's notifications off, or macOS refused it
// without asking. New succeeds all the same, so that a later Send works
// once notifications are turned on in System Settings. New asks for
// permission and does not wait for the reply. While the user has not
// answered, Send returns an error matching only ErrUnavailable and shows
// nothing; send again later. In the first 2 seconds after New, Send may
// wait that long for macOS's reply.
// A bundled program that macOS refuses does not fall back to
// AppleScript.
//
// macOS refuses an app that is started from a temporary folder, such as
// /tmp or the one that os.TempDir gives. It asks no question and doesn't
// list the app in System Settings, and Send's error names the folder. The
// same app works from the Applications folder, or the one in the home
// folder. An ad hoc signature is enough.
//
// In an .app bundle a click on the notification arrives as DefaultAction
// and one on a button as its action, each followed by a close with
// ClosedDismissed. A click on the notification brings the program to the
// front; one on a button does not, so raise the window for it if it
// should. Where macOS shows the buttons is up to the user's choice of
// banners or alerts: they may be behind a menu. macOS does not tell when
// a notification times out, and tells of one that the user removes
// without a click only if it has buttons (ClosedDismissed). Clicks need
// a program whose main thread runs an event loop, as one with a window
// does. Clicks on notifications of an earlier run, or of a Notifier that
// is closed, are not reported.
//
// Notifications also show while the program is in front, as on the other
// systems.
//
// For all this New sets the delegate of the program's
// UNUserNotificationCenter, and the last Close takes it away. A program
// that has set a delegate of its own keeps it: clicks go there, none to
// Events, and notifications show without buttons. A program with
// notification categories of its own sets them before the first Send
// with Actions, which adds its buttons to them.
//
// Outside a bundle, with AppleScript, no clicks are reported and no
// buttons shown.
//
// # Windows
//
// With Options.Backend empty, New picks the WinRT backend when
// Options.DesktopEntry is set, WinRT starts, and Windows accepts the
// registration below. Otherwise it picks the Balloon backend.
// Backend: WinRT asks for toasts by name: New then fails without
// DesktopEntry, and fails wrapping ErrUnavailable when toasts cannot be
// shown. Backend: Balloon always gives the balloon. When the user (or an
// administrator) has turned notifications off for the app, New still
// picks WinRT, and Windows shows nothing: a balloon would get round the
// user's choice.
//
// The WinRT backend shows real toasts (Windows.UI.Notifications). Windows
// shows them only for a registered AppUserModelID, so New uses
// DesktopEntry as the ID and writes it under
// HKEY_CURRENT_USER\Software\Classes\AppUserModelId\<DesktopEntry>, with
// DisplayName set to AppName (or the ID) and IconUri set to AppIcon when
// that is a path on a drive letter to a .png or .ico file. It writes only
// values that are missing or different. That key also makes Windows list the
// app under Settings > System > Notifications. Uninstallers remove it
// with Unregister. The ID may hold 1 to 128 ASCII letters, digits, '.',
// '-' and '_', as desktop file IDs do. New does not call
// SetCurrentProcessExplicitAppUserModelID, so the program's windows
// group in the taskbar as before.
//
// How a Notification maps to a toast:
//
//   - Title and Body are the toast's two lines of text, cut to 128 and
//     1024 UTF-16 units.
//   - Image, or else an Icon that is a path on a drive letter
//     ("C:\...") to a .png, .jpg, .jpeg or .gif file, shows at the
//     toast's left. Image is written as a PNG (fitted to 256×256
//     pixels) to a temporary folder, which Close removes. Icon theme
//     names, .ico files and network (UNC) paths are not used: Windows
//     would send the user's credentials to the host of a UNC path.
//   - Actions become up to 5 buttons (Windows shows no more); further
//     ones are not shown. An Action with the ID DefaultAction is not a
//     button. A click on the toast's body arrives as DefaultAction.
//     A click arrives as the action, then a close with ClosedDismissed.
//   - Critical urgency keeps the popup up longer (about 25 seconds) and
//     gives the toast high priority. A negative Timeout also keeps the
//     popup up longer. Low urgency, or Silent, plays no sound. Sound and
//     Category are not used.
//   - A positive Timeout is the toast's expiration time: Windows removes
//     it from Notification Center then. How long the popup shows is up
//     to Windows and the user's settings.
//   - When the popup times out, the toast is reported closed with
//     ClosedExpired and moves to Notification Center. A later click on it
//     there still arrives as its action, while the Notifier is open.
//     Transient toasts are removed from Notification Center instead.
//   - The user's close button gives ClosedDismissed. Failed toasts give
//     ClosedUnknown.
//   - Sending with the ID of a toast still showing or still in
//     Notification Center replaces it in place.
//   - Withdraw hides the toast and removes it from Notification Center.
//   - Close hides the Notifier's toasts and removes them from
//     Notification Center, because nothing could answer a click on them
//     after the program exits.
//
// Clicks are reported only while the program runs and its Notifier is
// open, unless Options.StartOnClick is set.
//
// # Clicks that start the program
//
// With Options.StartOnClick, Close leaves the toasts in Notification
// Center (but for Transient ones), and a click on one of them after the
// program has ended starts it again. IsActivation tells such a start from
// others. The program then calls New with the same options within 30
// seconds, the time Windows waits, and reads the click from Events like
// any other: Event.ID is the ID of the notification and Event.Action the
// button. The program that sent the notification is gone, so choose IDs
// that say what to open ("mail-1234") rather than let Send make them up.
// No Closed event follows a click on a notification of an earlier run.
//
// Any program the user runs can make such a call, so treat Event.ID and
// Event.Action as input: look the ID up, never run or open what it says.
//
// A program that keeps to one copy with app/instance must take the click
// before it looks for a running copy. If it exits first because a copy
// runs, which has not called New yet, the click is lost. The example
// "startOnClick" shows the order: a start by a click opens a Notifier,
// reads the click, closes it, and goes on with the click as its
// arguments, which app/instance hands to a running copy.
//
// For this New writes, under HKEY_CURRENT_USER only, the class
// Software\Classes\CLSID\{...}\LocalServer32 with this program's path, and
// its ID as CustomActivator beside DisplayName. When several copies of a
// program use one ID, a click starts the copy that called New last. New
// without the option removes what the same program registered; Unregister
// removes it too. Pictures of toasts are kept in
// %LOCALAPPDATA%\radlib-notify\<DesktopEntry> for 4 days, longer than
// Windows keeps the toasts. Withdraw also removes a notification of an
// earlier run, and returns nil for an ID it does not know.
//
// The option has no effect in a program that runs with administrator
// rights, since Windows does not start such programs this way, or from a
// temporary folder (go run, go test, a program opened inside a zip file),
// since the program would be gone when the click comes. Clicks are then
// reported only while the program runs, as without the option.
//
// The Balloon backend needs no AppUserModelID, Start-menu shortcut or
// installer: for each notification it adds a notification area icon
// (the program's icon, with AppName as its tooltip) and gives it a
// balloon (Shell_NotifyIconW with NIF_INFO), which Windows 10 and 11
// show as a toast. The icon goes away with the balloon. Its limits:
//
//   - One notification at a time: sending another replaces the one
//     showing, which is reported closed with ClosedUnknown.
//   - No buttons: Actions are not shown. A click on the balloon arrives
//     as DefaultAction, followed by a close with ClosedDismissed.
//   - A timeout and the user's close button are both reported as
//     ClosedUnknown, as Windows does not tell them apart. The
//     notification leaves the Action Center when it closes.
//   - Notification.Timeout, Category, Sound and Transient are not used;
//     Windows decides how long a balloon shows. Silent turns the sound
//     off, Low urgency respects quiet hours (Focus Assist).
//   - Title is cut to 63 UTF-16 units and Body to 255. With an empty
//     Body the title is shown as the body.
//   - Image, or else an Icon that is a path on a drive letter to an
//     .ico file, becomes the balloon's large icon; icon theme names and
//     network (UNC) paths are not used.
//   - Withdraw works only on the notification showing.
//   - Close removes the notification showing, with its icon.
package notify

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultAction is the action ID of a click on the notification itself
// rather than on a button. Include an Action with this ID (its label is
// usually not shown) to be told about such clicks on every system; the
// portal, Windows and, in an .app bundle, macOS report them without it.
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
	Body  string // plain text: markup in it is shown, not read

	// Icon is an icon theme name ("mail-unread") or an absolute file
	// path (on Windows, a path on a drive letter: a .png, .jpg or .gif
	// file for toasts and only an .ico file for balloons). Image, if set, is shown
	// instead, as a picture such as a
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
	// "transfer.complete" (hint only). In an .app bundle on macOS,
	// notifications of one Category are also grouped by it; a field of its
	// own may take that over.
	Category string
	// Sound is a sound theme name ("message-new-instant"); Silent asks
	// for no sound at all. In an .app bundle macOS plays its default sound
	// whatever the name is; outside one the name is handed to AppleScript,
	// which knows the names of macOS's sounds only.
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
	// notifications and apply the user's per-app settings. On Windows it
	// is the AppUserModelID that toasts need (see the package doc
	// "Windows").
	DesktopEntry string
	// Backend forces a backend; empty picks one (see the package doc).
	Backend Backend
	// StartOnClick keeps the program's notifications clickable after it
	// has ended, on Windows with the WinRT backend: they stay in
	// Notification Center, and a click there starts the program again,
	// with ActivationArg as its first argument. See "Clicks that start
	// the program" in the package doc. Other systems and backends ignore
	// it.
	//
	// Experimental: Windows only, tried by hand once, and how a click
	// starts a program on Linux and macOS is not designed yet.
	StartOnClick bool
	// CallTimeout bounds Send, Withdraw and Capabilities, and each of
	// New's setup requests, when the context they were given has no
	// deadline, so a call with context.Background() cannot hang on a
	// stuck notification server. It never shortens or lengthens a
	// deadline the caller set. Zero means DefaultCallTimeout (25 s) for
	// Send, Withdraw and Capabilities, and for New a
	// 5 s bound on each backend attempt; negative
	// means no bound. (It is
	// not Notification.Timeout, which is how long a notification stays
	// on screen.)
	CallTimeout time.Duration
}

// DefaultCallTimeout is the bound a zero Options.CallTimeout (or nil
// Options) gives: 25 seconds, the reply timeout libdbus and GDBus use.
const DefaultCallTimeout = 25 * time.Second

// defaultSetupTimeout is the bound on each backend attempt in New when
// ctx has no deadline and Options.CallTimeout is zero: 5 seconds, what
// 1.x used.
const defaultSetupTimeout = 5 * time.Second

// setupTimeout is defaultSetupTimeout; tests shorten it.
var setupTimeout = defaultSetupTimeout

// attempt returns ctx for one backend attempt in New: with its own
// setupTimeout bound when ctx has no deadline and CallTimeout is zero.
func attempt(ctx context.Context, o Options) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || o.CallTimeout != 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, setupTimeout)
}

// Backend names a way of showing notifications.
type Backend string

const (
	Freedesktop Backend = "freedesktop" // org.freedesktop.Notifications
	MacOS       Backend = "macos"       // UserNotifications or AppleScript

	// Portal is org.freedesktop.portal.Notification.
	//
	// Experimental: only run against a fake portal, never against
	// xdg-desktop-portal itself.
	Portal Backend = "portal"

	// Balloon is the Windows notification area balloon (Shell_NotifyIconW
	// with NIF_INFO).
	//
	// Experimental: no balloon has been seen on a real Windows desktop.
	Balloon Backend = "balloon"
)

// WinRT is the Windows toast backend (Windows.UI.Notifications): buttons,
// pictures, replacing by ID, Notification Center. It needs
// Options.DesktopEntry as the AppUserModelID; see the package doc
// "Windows".
const WinRT Backend = "winrt"

// Unregister removes what New registered for appID (an
// Options.DesktopEntry) so that toasts can be shown: the key
// HKEY_CURRENT_USER\Software\Classes\AppUserModelId\<appID>, which also
// removes the app from Windows' notification settings. It is meant for
// uninstallers. It returns nil when nothing is registered, and an error
// for an appID New would not accept. It does nothing and returns nil on
// other systems.
func Unregister(appID string) error { return unregister(appID) }

// Errors.
var (
	// ErrUnavailable: there is no notification service, or it cannot be
	// used. On macOS it also matches when the program may not notify (see
	// "macOS" in the package documentation). Windows does not report that.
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
	prefix  string // of the IDs Send makes up
	mu      sync.Mutex
	closed  bool
}

// New connects to the platform's notification service. A nil o means
// all defaults. ctx bounds the connection and setup calls (not later
// Send calls); cancel it or give it a deadline to stop a stuck
// notification server from blocking New.
//
// When ctx has no deadline and o.CallTimeout is zero, each backend
// attempt (freedesktop, then the portal, or the other way round in a
// sandbox) gets its own 5 seconds, so a
// stuck server delays the fallback by 5 seconds rather than 25. A
// positive CallTimeout instead bounds each setup request; a negative one
// and no deadline let a stuck server block New. A deadline on ctx covers
// the whole of New, fallbacks included, and replaces these bounds.
//
// The session bus is dialled with ctx, so a ctx deadline also bounds the
// dial; without one the dial stops after 2 seconds (dbus.SessionClient).
// If ctx is canceled or expires, New returns an error wrapping ctx.Err()
// (check it with errors.Is(err, context.Canceled)), not ErrUnavailable.
// The macOS backend does no waiting I/O and ignores ctx.
func New(ctx context.Context, o *Options) (*Notifier, error) {
	if o == nil {
		o = &Options{}
	}
	n := &Notifier{events: make(chan Event, 64), timeout: o.CallTimeout}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("notify: %w", err)
	}
	b, kind, err := open(ctx, *o, n.emit)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("notify: %w", cerr)
		}
		return nil, err
	}
	n.b, n.kind, n.prefix = b, kind, "n"
	if p, ok := b.(interface{ idPrefix() string }); ok {
		n.prefix = p.idPrefix()
	}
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

// Send shows a notification and returns its ID. It returns an error when
// the system does not take it; for what macOS refuses, see "macOS" in the
// package doc. With the WinRT backend of Windows it also succeeds when
// notifications are turned off, and nothing shows.
func (n *Notifier) Send(ctx context.Context, msg Notification) (string, error) {
	if n.isClosed() {
		return "", ErrClosed
	}
	if msg.Title == "" {
		return "", errors.New("notify: notification has no title")
	}
	id := msg.ID
	if id == "" {
		id = n.prefix + strconv.FormatUint(n.next.Add(1), 10)
	}
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return id, n.b.send(ctx, id, &msg)
}

// bound returns ctx with the CallTimeout deadline when it has none and
// CallTimeout is not negative.
func (n *Notifier) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	return bound(ctx, n.timeout)
}

// bound returns ctx with the timeout deadline when ctx has none and
// timeout is not negative; zero means DefaultCallTimeout.
func bound(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || timeout < 0 {
		return ctx, func() {}
	}
	if timeout == 0 {
		timeout = DefaultCallTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

func (n *Notifier) isClosed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.closed
}

// Withdraw removes a notification the program sent. For an ID that is not
// showing it returns ErrUnknownID where the backend can tell; the portal
// and macOS cannot, and it returns nil there. Outside an .app bundle on
// macOS it returns an error matching errors.ErrUnsupported.
func (n *Notifier) Withdraw(ctx context.Context, id string) error {
	if n.isClosed() {
		return ErrClosed
	}
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return n.b.withdraw(ctx, id)
}

// Capabilities lists the optional features the server supports, using
// the freedesktop names: "actions", "body", "body-markup", "icon-static",
// "persistence", "sound" and others. The portal, macOS and the Windows
// backends don't ask the system: they list what they can do ("actions"
// on macOS only where clicks are reported). "body-markup" is about the server only:
// Notification.Body is plain text all the same, as Send escapes it there.
func (n *Notifier) Capabilities(ctx context.Context) ([]string, error) {
	if n.isClosed() {
		return nil, ErrClosed
	}
	ctx, cancel := n.bound(ctx)
	defer cancel()
	return n.b.capabilities(ctx)
}

// Close disconnects and closes Events. Notifications already shown stay,
// except on Windows, where the balloon showing is removed with its
// notification area icon (an icon left behind would linger after the
// program exits), and the Notifier's toasts are hidden and removed from
// Notification Center unless Options.StartOnClick is set.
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
