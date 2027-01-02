// Package tray is opt-in glue between a radui app and radlib's system
// tray (sys/tray), desktop notifications (sys/notify) and the app
// icon's badge (sys/launcher): the tray's menu is made of
// widget.MenuItem values, including items that show a widget.Action,
// and every callback runs on the UI goroutine, so it may touch widgets,
// Actions and the Root like any other event handler.
//
//	t, err := tray.New(ctx, root, &tray.Options{
//		ID:         "org.example.Chat",
//		Title:      "Chat",
//		Icon:       "chat",       // icon theme name (Linux)
//		Image:      icon64,       // or a picture, used everywhere
//		Tooltip:    "Chat",
//		OnActivate: func() { root.Window().Activate("") },
//		Menu: []*widget.MenuItem{
//			showAction.MenuItem(),
//			muteAction.MenuItem(), // checkable: the tray shows its check
//			widget.Sep(),
//			{Label: "Quit", Action: root.App().Quit},
//		},
//	})
//	if err == nil {
//		defer t.Close()
//	}
//
// It is a separate package so that widget does not import sys/tray
// or sys/launcher (DECISIONS 2026-12-13): only apps that show a tray
// icon or a badge link them.
//
// # The menu
//
// Each item's Label, Disabled, Checked (a check box when not nil),
// Separator and Submenu are shown; Shortcut, Icon and Role are not, as
// trays have no room for them. A click runs the item's Action on the UI
// goroutine, unless the item is disabled by then. Items made by
// Action.MenuItem follow their action: disable, relabel or check the
// action and the tray shows it. The Tray looks at its menu every
// Options.PollEvery (and right after each click) and sends it to the
// tray again only when something it shows has changed, so items may
// also be changed in place. SetMenu replaces the list.
//
// # Polling
//
// On macOS radlib's tray queues clicks until Tray.Poll runs on the main
// thread; radui's UI goroutine is that thread. The Tray does it for
// you: a goroutine of its own wakes the UI loop every PollEvery (Root.Post),
// and the posted function polls the tray and looks at the menu. The wake
// goes through the Root's App, so it keeps working after the Root's own
// window has closed, as long as the app's loop runs. A negative
// PollEvery turns the timer off; the app then calls Update itself, for
// instance from AppOptions.OnTick.
//
// # Notifications
//
// NotifyEvents delivers a notify.Notifier's clicks and closes on the UI
// goroutine. Notifier.Send waits for the notification server, so call it
// off the UI goroutine (Root.Go, or a goroutine of your own).
//
// # Badge
//
// NewBadge shows a count, a progress bar and an urgent flag on the
// app's own icon in the dock, task bar or launcher (radlib's
// sys/launcher): the Unity LauncherEntry signal on Linux (KDE Plasma,
// Ubuntu's dock, Dash to Dock, Plank), the task bar button of the
// Root's window on Windows, the dock tile on macOS. It needs no tray.
// To ask for attention on one window, window.Window.RequestAttention
// marks that window instead.
//
//	b, err := tray.NewBadge(ctx, root, &tray.BadgeOptions{DesktopID: "org.example.Chat"})
//	if err == nil {
//		defer b.Close()
//		b.SetCount(unread)
//	}
//
// # Threads
//
// Call New, the Tray's methods and Close on the UI goroutine: on macOS
// AppKit needs them on the main thread. New waits for the tray host to
// accept the icon (on Linux, a D-Bus round trip bounded by ctx, or by
// 5 seconds when ctx has no deadline), so give ctx a short deadline if a
// slow session bus must not hold up the first frame.
//
// A program started at login may run before the panel or task bar is
// up. With Options.WaitForHost, New returns at once, the icon appears
// when the tray does, and Options.OnReady tells how the wait ended.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Names marked Experimental are outside it: the
// badge, NotifyEvents, and what shows the names of sys/tray that are not
// Stable yet (Status, the attention icon and the scroll wheel).
//
// It is a thin layer over radlib's sys/tray, which was tried on real
// desktops, and iCloud Mount and RadMusic show their icons with it. Tested
// on Linux against a fake StatusNotifierWatcher and menu host on a private
// D-Bus bus and with a stand-in tray, on macOS with the stand-in, and on a
// Windows 11 PC by test. Badge is tested on Linux against a listener on a
// private bus; on Windows it ran by test, unwatched; on macOS it has not
// run.
package tray

import (
	"context"
	"errors"
	"image"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/notify"
	systray "git.radon.win/radon/radgo/radlib/sys/tray"
	"git.radon.win/radon/radgo/radui/widget"
)

// DefaultPollEvery is the interval a zero Options.PollEvery means:
// how often the Tray polls radlib's tray (macOS clicks) and looks for
// changes to its menu.
const DefaultPollEvery = 200 * time.Millisecond

// ErrUnavailable is returned by New when the desktop has no system
// tray. It is radlib's sys/tray.ErrUnavailable, so errors.Is matches
// either.
var ErrUnavailable = systray.ErrUnavailable

// Status is how prominently the tray icon shows. It is sys/tray's
// Status, so a value from either package goes into both. It is a string,
// and the empty string shows as Active.
//
// Experimental: as sys/tray, not seen on a real desktop.
type Status = systray.Status

// Status values, the same as sys/tray's.
const (
	// Active is the normal state.
	//
	// Experimental: as sys/tray, not seen on a real desktop.
	Active = systray.Active
	// Passive icons may be hidden in an overflow area.
	//
	// Experimental: as sys/tray, not seen on a real desktop.
	Passive = systray.Passive
	// NeedsAttention shows the attention icon (Options.AttentionIcon or
	// AttentionImage), or makes the icon blink, where the tray can.
	//
	// Experimental: as sys/tray, not seen on a real desktop.
	NeedsAttention = systray.NeedsAttention
)

// Options describe the tray icon. The callbacks run on the UI goroutine.
type Options struct {
	// ID is a stable identifier, usually the app ID.
	ID string
	// Title is the app's name; hosts show it in settings and lists,
	// and macOS shows it in the menu bar when there is no Image.
	Title string
	// Icon is an icon theme name (Linux) or a program icon resource
	// name (Windows). Image, if set, is used instead and is the only
	// icon macOS shows; 22 to 64 pixels work best. A black-and-alpha
	// Image with Template set adapts to light and dark menu bars on
	// macOS.
	Icon     string
	Image    image.Image
	Template bool
	Tooltip  string
	// AttentionIcon and AttentionImage show while the Status is
	// NeedsAttention (Linux, Windows).
	//
	// Experimental: as sys/tray, not seen on a real desktop.
	AttentionIcon  string
	AttentionImage image.Image
	// Status is how prominently the icon shows; empty is Active.
	//
	// Experimental: as sys/tray, not seen on a real desktop.
	Status Status
	// Menu is the tray's menu; see "The menu" in the package doc.
	Menu []*widget.MenuItem

	// OnActivate runs on a primary click (Linux and Windows; on macOS
	// only when there is no menu), OnSecondaryActivate on a middle
	// click (Linux, Windows).
	OnActivate          func()
	OnSecondaryActivate func()
	// OnScroll runs on wheel movement over the icon (Linux).
	//
	// Experimental: as sys/tray, panels disagree on the unit and the direction of delta.
	OnScroll func(delta int, horizontal bool)

	// PollEvery is how often the Tray polls the tray and looks at its
	// menu. Zero means DefaultPollEvery; negative means never, and the
	// app calls Update. Shorter is quicker to answer clicks on macOS,
	// at the cost of waking the app more often.
	PollEvery time.Duration

	// WaitForHost waits for the tray to appear instead of returning
	// ErrUnavailable, as sys/tray's field of that name does, without
	// holding up the UI goroutine. New returns a Tray at once; its
	// setters, SetMenu included, are remembered and shown with the
	// icon, and Close gives up the wait.
	//
	// The ctx given to New bounds the wait, which goes on after New has
	// returned: do not cancel it on the way out. context.Background()
	// waits until Close, for ever on a desktop without a tray.
	//
	// macOS has its menu bar from the start: New shows the icon there
	// before it returns, and returns its error, as without this field.
	WaitForHost bool
	// OnReady, with WaitForHost, is called once on the UI goroutine when
	// the wait is over: with nil when the icon shows, else with why it
	// never will (ErrUnavailable and ctx's error when ctx ended). It is
	// not called after Close.
	OnReady func(err error)
}

// backend is what the Tray uses of radlib's *sys/tray.Tray; tests put
// a stand-in in its place through newBackend.
type backend interface {
	Poll()
	Close() error
	SetTitle(string)
	SetIcon(string)
	SetImage(image.Image, bool)
	SetAttention(string, image.Image)
	SetTooltip(string)
	SetStatus(systray.Status)
	SetMenu([]*systray.MenuItem)
}

// trayOnThread says that the tray must be made on the UI goroutine,
// which is the main thread AppKit wants; it has nothing to wait for
// there. Tests change it.
var trayOnThread = runtime.GOOS == "darwin"

var newBackend = func(ctx context.Context, o *systray.Options) (backend, error) {
	t, err := systray.New(ctx, o)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Tray is an icon in the system tray whose menu shows widget.MenuItems
// and whose callbacks run on the UI goroutine. Use it on the UI
// goroutine only.
type Tray struct {
	r     *widget.Root
	be    backend // nil until the icon shows (Options.WaitForHost)
	menu  []*widget.MenuItem
	shown []itemState // what the tray shows, flattened
	next  []itemState // scratch for the next look
	force bool        // send the menu at the next look even if unchanged
	done  bool

	stop     chan struct{}
	stopOnce sync.Once
	posted   atomic.Bool // a tick is waiting in the Root's queue

	// While the tray is awaited: the setters' changes, the latest of
	// each, and how to give up.
	held   [heldCount]func(backend)
	cancel context.CancelFunc

	mu      sync.Mutex
	arrived backend // made, and not yet taken by the UI goroutine
	closed  bool    // Close ran: a backend that comes now is closed
}

// The places in Tray.held, in the order they are shown.
const (
	heldTitle = iota
	heldIcon
	heldImage
	heldAttention
	heldTooltip
	heldStatus
	heldCount
)

// itemState is what the tray shows of one item, in a depth-first walk.
type itemState struct {
	it       *widget.MenuItem
	label    string
	sep      bool
	disabled bool
	check    uint8 // 0 none, 1 unchecked, 2 checked
	kids     int   // non-nil items in its submenu
}

// New shows an icon in the system tray for the app whose UI goroutine
// runs r. ctx bounds the registration with the tray host, as for
// radlib's tray.New. It returns ErrUnavailable when there is no tray
// (on Linux, no StatusNotifierWatcher runs, as on GNOME without the
// AppIndicator extension); Options.WaitForHost waits for one instead.
// A nil o means all defaults. New keeps o.Menu, not a copy (see "The
// menu"); the rest of *o is copied.
func New(ctx context.Context, r *widget.Root, o *Options) (*Tray, error) {
	if r == nil {
		return nil, errors.New("tray: nil Root")
	}
	if o == nil {
		o = &Options{}
	}
	t := &Tray{r: r, menu: o.Menu, stop: make(chan struct{})}
	widget.SyncMenuItems(t.menu)
	t.shown = t.flatten(t.shown[:0], t.menu)
	so := &systray.Options{
		ID: o.ID, Title: o.Title, Icon: o.Icon, Image: o.Image, Template: o.Template,
		AttentionIcon: o.AttentionIcon, AttentionImage: o.AttentionImage,
		Tooltip: o.Tooltip, Status: o.Status,
		Menu:                t.convert(t.menu),
		OnActivate:          t.later(o.OnActivate),
		OnSecondaryActivate: t.later(o.OnSecondaryActivate),
	}
	if f := o.OnScroll; f != nil {
		so.OnScroll = func(delta int, horizontal bool) {
			r.Post(func() {
				if !t.done {
					f(delta, horizontal)
				}
			})
		}
	}
	every := o.PollEvery
	if every == 0 {
		every = DefaultPollEvery
	}
	onReady := o.OnReady
	if o.WaitForHost && !trayOnThread {
		so.WaitForHost = true
		t.await(ctx, so, every, onReady)
		return t, nil
	}
	be, err := newBackend(ctx, so)
	if err != nil {
		return nil, err
	}
	t.show(be, every)
	if o.WaitForHost && onReady != nil {
		r.Post(func() {
			if !t.done {
				onReady(nil)
			}
		})
	}
	return t, nil
}

// show takes be as the tray's icon and starts the polling.
func (t *Tray) show(be backend, every time.Duration) {
	t.be = be
	if every > 0 {
		go t.wake(every)
	}
}

// await makes the backend on a goroutine of its own, as it may wait for
// the desktop's tray, and takes it up on the UI goroutine.
func (t *Tray) await(ctx context.Context, so *systray.Options, every time.Duration, onReady func(error)) {
	ctx, t.cancel = context.WithCancel(ctx)
	create, cancel := newBackend, t.cancel
	go func() {
		defer cancel() // it bounds only the registration
		be, err := create(ctx, so)
		t.mu.Lock()
		closed := t.closed
		if !closed && err == nil {
			t.arrived = be
		}
		t.mu.Unlock()
		if closed {
			if err == nil {
				be.Close()
			}
			return
		}
		t.r.Post(func() { t.ready(err, every, onReady) })
	}()
}

// ready ends the wait on the UI goroutine.
func (t *Tray) ready(err error, every time.Duration, onReady func(error)) {
	if t.done {
		return
	}
	if err == nil {
		t.mu.Lock()
		be := t.arrived
		t.arrived = nil
		t.mu.Unlock()
		t.show(be, every)
		for i, set := range t.held {
			if set != nil {
				set(be)
				t.held[i] = nil
			}
		}
		t.refresh() // the menu may have changed during the wait
	}
	if onReady != nil {
		onReady(err)
	}
}

// set makes a change to the icon, or remembers it in place at while the
// tray is awaited.
func (t *Tray) set(at int, change func(backend)) {
	switch {
	case t.done:
	case t.be == nil:
		t.held[at] = change
	default:
		change(t.be)
	}
}

// later returns a function, safe to call from any goroutine, that runs
// f on the UI goroutine while the Tray is open; nil for a nil f.
func (t *Tray) later(f func()) func() {
	if f == nil {
		return nil
	}
	return func() {
		t.r.Post(func() {
			if !t.done {
				f()
			}
		})
	}
}

// wake posts a tick to the UI goroutine every d until Close, skipping
// a beat while the last one has not run yet (a busy or ended loop).
func (t *Tray) wake(d time.Duration) {
	tk := time.NewTicker(d)
	defer tk.Stop()
	for {
		select {
		case <-t.stop:
			return
		case <-tk.C:
			if t.posted.CompareAndSwap(false, true) {
				t.r.Post(t.tick)
			}
		}
	}
}

func (t *Tray) tick() {
	t.posted.Store(false)
	t.Update()
}

// Update polls the tray (on macOS it runs the clicks queued since the
// last poll) and sends the menu to the tray again if anything it shows
// has changed. The Tray's own timer calls it every PollEvery; call it
// yourself when PollEvery is negative.
func (t *Tray) Update() {
	if t.done || t.be == nil {
		return
	}
	t.be.Poll()
	t.refresh()
}

// refresh sends the menu to the tray if what it shows has changed.
func (t *Tray) refresh() {
	if t.done || t.be == nil {
		return
	}
	widget.SyncMenuItems(t.menu)
	t.next = t.flatten(t.next[:0], t.menu)
	if !t.force && equalStates(t.next, t.shown) {
		return
	}
	t.force = false
	t.shown, t.next = t.next, t.shown
	t.be.SetMenu(t.convert(t.menu))
}

func equalStates(a, b []itemState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// flatten appends what the tray shows of items to dst.
func (t *Tray) flatten(dst []itemState, items []*widget.MenuItem) []itemState {
	for _, it := range items {
		if it == nil {
			continue
		}
		if it.Separator {
			dst = append(dst, itemState{it: it, sep: true})
			continue
		}
		s := itemState{it: it, label: it.Label, disabled: it.Disabled}
		if it.Checked != nil {
			s.check = 1
			if *it.Checked {
				s.check = 2
			}
		}
		for _, k := range it.Submenu {
			if k != nil {
				s.kids++
			}
		}
		dst = append(dst, s)
		dst = t.flatten(dst, it.Submenu)
	}
	return dst
}

// convert makes radlib's menu from items.
func (t *Tray) convert(items []*widget.MenuItem) []*systray.MenuItem {
	var out []*systray.MenuItem
	for _, it := range items {
		if it == nil {
			continue
		}
		if it.Separator {
			out = append(out, &systray.MenuItem{Separator: true})
			continue
		}
		m := &systray.MenuItem{Label: escapeMnemonic(it.Label), Disabled: it.Disabled}
		check := it.Checked != nil
		if check {
			m.Check = systray.Checkbox
			m.Checked = *it.Checked
		}
		if sub := t.convert(it.Submenu); len(sub) > 0 {
			m.Submenu = sub
		} else {
			item, label, action := it, it.Label, it.Action
			m.OnClick = func() { t.r.Post(func() { t.click(item, label, action, check) }) }
		}
		out = append(out, m)
	}
	return out
}

// click runs item's Action on the UI goroutine and shows what changed.
// shown and action are the item's label and Action when the menu that
// was clicked was made. A click can come from a menu that has since been
// replaced (#390): if the item now says something else, it is what the
// user saw that runs.
func (t *Tray) click(it *widget.MenuItem, shown string, action func(), check bool) {
	if t.done {
		return
	}
	widget.SyncMenuItems([]*widget.MenuItem{it})
	if check {
		// The tray flipped its check mark itself; make it show the
		// item's state again even if the Action left it as it was.
		t.force = true
	}
	if it.Label == shown {
		action = it.Action // it may have been changed without a new menu
	}
	if !it.Disabled && action != nil {
		action()
	}
	t.refresh()
}

// escapeMnemonic doubles underscores: radlib's tray reads "_" as a
// mnemonic mark, and widget labels have none.
func escapeMnemonic(s string) string {
	return strings.ReplaceAll(s, "_", "__")
}

// SetMenu replaces the menu and shows it at once.
func (t *Tray) SetMenu(items []*widget.MenuItem) {
	if t.done {
		return
	}
	t.menu = items
	t.force = true
	t.refresh()
}

// Menu returns the menu given to New or SetMenu.
func (t *Tray) Menu() []*widget.MenuItem { return t.menu }

// SetTitle changes the icon's title.
func (t *Tray) SetTitle(title string) {
	t.set(heldTitle, func(be backend) { be.SetTitle(title) })
}

// SetIcon changes the icon to a theme icon (Linux) or program icon
// resource (Windows), dropping any image.
func (t *Tray) SetIcon(name string) {
	t.held[heldImage] = nil // the name drops it
	t.set(heldIcon, func(be backend) { be.SetIcon(name) })
}

// SetImage changes the icon to a picture. template marks a black and
// alpha image that macOS tints for the menu bar.
func (t *Tray) SetImage(img image.Image, template bool) {
	t.set(heldImage, func(be backend) { be.SetImage(img, template) })
}

// SetAttention changes the icon shown while the Status is
// NeedsAttention: a theme name, or img if it is not nil.
//
// Experimental: as sys/tray, not seen on a real desktop.
func (t *Tray) SetAttention(name string, img image.Image) {
	t.set(heldAttention, func(be backend) { be.SetAttention(name, img) })
}

// SetTooltip changes the tooltip.
func (t *Tray) SetTooltip(text string) {
	t.set(heldTooltip, func(be backend) { be.SetTooltip(text) })
}

// SetStatus changes how prominently the icon shows; NeedsAttention is
// how a chat app marks unread messages in the tray.
//
// Experimental: as sys/tray, not seen on a real desktop.
func (t *Tray) SetStatus(s Status) {
	t.set(heldStatus, func(be backend) { be.SetStatus(s) })
}

// Close removes the icon, or gives up waiting for the tray, and stops
// the timer. Callbacks still queued on the UI goroutine are dropped.
// Close after Close does nothing and returns nil.
func (t *Tray) Close() error {
	if t.done {
		return nil
	}
	t.done = true
	t.stopOnce.Do(func() { close(t.stop) })
	be := t.be
	if t.cancel != nil {
		t.cancel()
		t.mu.Lock()
		t.closed = true
		if be == nil {
			be, t.arrived = t.arrived, nil
		}
		t.mu.Unlock()
	}
	if be == nil {
		return nil
	}
	return be.Close()
}

// NotifyEvents calls fn on r's UI goroutine with each click and close
// that n reports (notify.Notifier.Events), in order, until n is closed.
// Like the Tray's callbacks, fn runs after r's window has closed as
// long as the app's loop runs. Call it once per Notifier: it takes the
// Notifier's events for itself.
//
// Experimental: no app uses it yet.
func NotifyEvents(r *widget.Root, n *notify.Notifier, fn func(notify.Event)) {
	if r == nil || n == nil || fn == nil {
		return
	}
	go forward(r, n.Events(), fn)
}

func forward(r *widget.Root, events <-chan notify.Event, fn func(notify.Event)) {
	for ev := range events {
		r.Post(func() { fn(ev) })
	}
}
