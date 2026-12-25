// Package tray puts an icon with a menu in the system tray (the
// notification area on Linux desktops and Windows, the menu bar's status
// items on macOS).
//
// On Linux and the BSDs it implements the StatusNotifierItem protocol
// with a com.canonical.dbusmenu menu, which KDE Plasma, most other
// desktops and GNOME with the AppIndicator extension show. On macOS it
// creates an NSStatusItem. On Windows it adds a notification area icon
// (Shell_NotifyIconW) owned by a hidden window with a message loop on an
// OS thread of the tray's own; a left click runs OnActivate (or opens the
// menu when there is none), a right click or the menu key opens the menu,
// and the icon comes back by itself when Explorer restarts.
//
//	t, err := tray.New(ctx, &tray.Options{
//		ID:      "org.example.App",
//		Title:   "Example",
//		Icon:    "mail-unread",     // icon theme name (Linux)
//		Image:   img,               // or a picture, used everywhere
//		Tooltip: "3 unread messages",
//		OnActivate: func() { showWindow() },
//		Menu: []*tray.MenuItem{
//			{Label: "Open", OnClick: showWindow},
//			{Label: "Do not disturb", Check: tray.Checkbox, OnToggle: setDND},
//			{Separator: true},
//			{Label: "Quit", OnClick: quit},
//		},
//	})
//
// The setters (SetIcon, SetTooltip, SetMenu, ...) update the item while
// it shows. Callbacks run on a goroutine of the tray's own on Linux and
// the BSDs, and on the tray's own thread on Windows, where the setters
// may be called from any goroutine and return before the change shows.
// On macOS, AppKit requires New, Close and the setters to run on the
// main thread (SetMenu may also be called from another goroutine), and
// clicks are queued until the program calls Poll, which runs their
// callbacks; Poll does nothing elsewhere, so a portable program can
// always call it. OnMenu does not wait for Poll: see "An open menu".
//
// A choice runs the callbacks of the item the user saw, also when
// SetMenu has just replaced the menu, as when a program refreshes its
// menu while it is open. A check or radio mark flipped in a replaced
// menu is not copied to the new menu, which shows what SetMenu was
// given.
//
// Nothing calls Poll for you: radui does not, and until something does,
// menu clicks and OnActivate never run on macOS. Call it from the main
// thread's event loop. In a radui app, a repeating timer on the
// widget.Root does it, since its callbacks run on the UI goroutine,
// which radui keeps on the main thread on macOS:
//
//	var poll func()
//	poll = func() { t.Poll(); root.After(200*time.Millisecond, poll) }
//	poll()
//
// # An open menu
//
// Options.OnMenu runs with true when the menu opens and with false once
// it has closed. The two take turns, starting with true. OnMenu must
// return quickly: on Windows and Linux the menu waits for it.
//
// SetMenu may be called while the menu is open. Some changes need the
// new menu to have the same shape as the open one: at every level the
// same number of items, each at its position the same kind (separator,
// submenu or plain item). Labels, Disabled, Checked, Check and Image may
// differ.
//
// On Windows, OnMenu runs on the tray's thread. The menu opens once
// OnMenu(true) has returned, so a SetMenu made inside it is in the menu
// as it opens. A SetMenu while the menu is open changes it in place if
// the shape is the same, counting the items the menu shows (not Hidden
// ones or spare separators). The menu keeps its width, so a longer label
// may not fit. A menu of another shape shows the next time: until then
// the open menu stays, and a click runs what the user sees.
// OnMenu(false) runs before the callbacks of the choice. CloseMenu closes
// the menu.
//
// On Linux and the BSDs, OnMenu runs on a goroutine of the tray's own.
// On KDE Plasma a SetMenu made inside OnMenu(true) is in the menu as it
// opens. A later SetMenu changes the open menu in place if the shape is
// the same; here Hidden items count too, and Hidden and Check must not
// differ. A menu of another shape waits until the open one has closed,
// since Plasma's panel can crash when the items under an open submenu are
// replaced. The panel is another program: a click made just as SetMenu
// changes the item under it can run the new item. The panel also decides
// whether OnMenu(false) comes before or after the callbacks of the
// choice. CloseMenu does nothing: a program cannot ask a panel to close
// a menu. GNOME also asks for the menu once as it loads it, with nothing
// opened, so OnMenu(true) runs then and OnMenu(false) a second later.
// Such an OnMenu(false) runs on another goroutine and can run beside
// other callbacks. All that can happen before New has returned.
//
// On macOS, OnMenu runs on a goroutine of the tray's own, not from Poll,
// after the menu began to show. Of the Tray's methods it may call only
// SetMenu and CloseMenu, as the others need the main thread. While the
// menu is open, AppKit runs a loop of its own on the main thread: Poll
// does not run, and code on the main goroutine stands still. A SetMenu
// from OnMenu or another goroutine changes the open menu if the shape is
// the same; here Hidden items count too, except hidden separators. A
// menu of another shape, such as one with one more item, waits for Poll
// and shows the next time, also when OnMenu(true) sets it. The menu
// keeps its width here too. A program that reads the closed menu through
// accessibility makes OnMenu run with true and at once with false.
// OnMenu(false) and the callbacks of the choice, which Poll runs, come in
// no set order. CloseMenu closes the menu. In a radui app
// (radui/widget/tray) the UI goroutine is the main thread, so its changes
// show the next time the menu opens.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Names marked Experimental are outside it.
//
// The StatusNotifierItem and dbusmenu backend is tested
// against a fake StatusNotifierWatcher and host on a private bus. On KDE
// Plasma 6.8 the icon, its tooltip and its menu were tried by hand (0.2),
// and clicks, check and radio marks, a submenu and changes while open have
// been used in its panel since. On macOS a menu-bar icon with New Note and
// Quit was tried by hand through the Notes app (0.2), and the menu again by
// script on macOS 27 (Apple silicon). The Windows backend's message handling
// is tested with a fake shell; it compiles for 386, amd64 and arm64. The
// icon, its tooltip and its menu were tried by hand on Windows 11 x64 (0.3),
// and menu clicks again since. The menu opened at the bottom right of the
// screen instead of at the pointer in 0.3; that is fixed since (#113).
// Status, the attention icon, OnScroll, a middle click and the icon's return
// when Explorer restarts have not been checked on a real desktop.
//
// OnMenu, CloseMenu and changing an open menu are new in 0.6. They were
// tried on Windows 11, macOS 27 and KDE Plasma 6.8. GNOME was not tried:
// what it sends was read in the source of its AppIndicator extension 57.
//
// Options.WaitForHost is new in 0.7. It is tested against a fake watcher
// and a fake shell, and was tried with a panel already running on KDE
// Plasma, macOS and Windows 11, not at a real login.
//
// After Close the setters do nothing.
//
// # Windows limits
//
// Icon names a program icon resource ("APP", or "#101" for a numeric
// ID), not an icon theme; an unknown name shows the program's icon or
// the system's application icon. Template, OnScroll (the notification
// area reports no wheel) and the Image and Icon of menu items are not
// used. Tooltips show at most 127 UTF-16 units. If no taskbar runs when
// New is called, New returns ErrUnavailable; set Options.WaitForHost to
// wait for one.
package tray

import (
	"context"
	"errors"
	"fmt"
	"image"
)

// Status is how prominently the item shows.
//
// Experimental: not seen on a real desktop, and Passive hides the icon
// altogether on Windows and macOS.
type Status string

const (
	// Active is the normal state.
	Active Status = "Active"
	// Passive items may be hidden in an overflow area.
	Passive Status = "Passive"
	// NeedsAttention items show their attention icon, or blink.
	NeedsAttention Status = "NeedsAttention"
)

// Check is the kind of check mark a menu item has.
type Check byte

// Check mark kinds of a menu item.
const (
	NoCheck  Check = iota
	Checkbox       // toggles on each click
	Radio          // selects one of a run of adjacent Radio items
)

// MenuItem is an entry in the tray's menu. Fields are read when the
// menu is given to New or SetMenu; to change an item, change it and call
// SetMenu again.
type MenuItem struct {
	Label     string // an underscore before a letter marks its mnemonic: "_Open"
	Icon      string // icon theme name (Linux)
	Image     image.Image
	Disabled  bool
	Hidden    bool
	Separator bool // a line between items; other fields are ignored

	Check   Check
	Checked bool // the initial state of a Checkbox or Radio item

	Submenu []*MenuItem

	// OnClick runs when the item is chosen.
	OnClick func()
	// OnToggle runs when a Checkbox or Radio item's state changes, with
	// the new state. The tray flips the check itself.
	OnToggle func(checked bool)
}

// Options describe the tray item.
type Options struct {
	// ID is a stable identifier, usually the app ID.
	ID string
	// Title is the program's name; hosts show it in settings and lists,
	// and macOS shows it in the menu bar when there is no Image.
	Title string
	// Icon is an icon theme name (Linux) or a program icon resource name
	// (Windows). Image is a picture, the only icon macOS shows. If both
	// are set, Linux panels show Icon where the theme has it, and Windows
	// Image. SetIcon and SetImage replace whichever is shown. Small
	// images (22 to 64 pixels) work best. On macOS a black-and-alpha Image
	// set as Template adapts to light and dark menu bars.
	Icon     string
	Image    image.Image
	Template bool
	// AttentionIcon and AttentionImage show while Status is
	// NeedsAttention (Linux, Windows).
	//
	// Experimental: not seen on a real desktop, and there is no way to say
	// whether the picture is a macOS template.
	AttentionIcon  string
	AttentionImage image.Image
	// Tooltip is the text shown while the pointer rests on the icon.
	Tooltip string
	// Status is how prominently the item shows; see the Status type.
	//
	// Experimental: not seen on a real desktop, and Passive hides the icon
	// altogether on Windows and macOS.
	Status Status // empty is Active
	// Menu holds the entries of the item's menu.
	Menu []*MenuItem

	// OnActivate runs on a primary click (Linux and Windows; on macOS
	// only when the item has no menu). OnSecondaryActivate runs on a
	// middle click (Linux, Windows). OnScroll gets wheel movement over
	// the icon (Linux), with the delta as the panel sends it.
	OnActivate          func()
	OnSecondaryActivate func()
	// Experimental: panels disagree on the unit and the direction of delta
	// (Plasma sends 120 a notch, GNOME 1, with opposite signs), and no real one
	// was tried.
	OnScroll func(delta int, horizontal bool)

	// OnMenu runs with true when the menu opens and with false once it
	// has closed. The two take turns, starting with true. It must return
	// quickly. The package doc says on which thread it runs and what each
	// system does ("An open menu").
	//
	// Experimental: new in 0.6.
	OnMenu func(open bool)

	// WaitForHost makes New wait for the tray to appear instead of
	// returning ErrUnavailable, for a program started at login, before
	// the panel or taskbar is up. On Linux and the BSDs New waits for a
	// StatusNotifierWatcher and for a host registered with it; on
	// Windows it waits while the shell refuses the icon. macOS ignores
	// the field.
	//
	// New waits until its context ends: the 5 seconds it otherwise
	// allows a context without a deadline do not apply. With a context
	// that never ends, such as context.Background(), New waits for ever
	// on a desktop without a tray (GNOME without the AppIndicator
	// extension, for instance). When the context ends during the wait,
	// New returns an error that matches both ErrUnavailable and the
	// context's error with errors.Is. New blocks while it waits, so on
	// Linux and Windows a program with a window of its own calls it on
	// another goroutine (on macOS it does not wait, and must be on the
	// main thread). On Linux and the BSDs, New does not wait for a
	// session bus: without one it returns ErrUnavailable at once.
	//
	// Experimental: new in 0.7.
	WaitForHost bool
}

// ErrUnavailable is returned when the desktop has no tray: on Linux,
// when no StatusNotifierWatcher runs (GNOME without the AppIndicator
// extension, for instance); on Windows, when the shell refuses the icon
// (no taskbar, as in a service). Options.WaitForHost waits for a tray
// instead.
var ErrUnavailable = errors.New("tray: no system tray")

// unavailableAfterWait makes the error of a New that waited for a host
// (Options.WaitForHost) and whose ctx ended match ErrUnavailable as well as
// ctx.Err().
func unavailableAfterWait(ctx context.Context, err error) error {
	if cerr := ctx.Err(); err != nil && cerr != nil && !errors.Is(err, ErrUnavailable) {
		return fmt.Errorf("%w: %w", ErrUnavailable, cerr)
	}
	return err
}
