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
// On macOS, AppKit requires New and the setters to run on the
// main thread, and clicks are queued until the program calls Poll, which
// runs their callbacks; Poll does nothing elsewhere, so a portable
// program can always call it.
//
// A choice made in a menu that SetMenu has just replaced, as when a
// program refreshes its menu while it is open, runs the callbacks of the
// item the user saw. A check or radio mark flipped that way is not copied
// to the new menu, which shows what SetMenu was given.
//
// On Linux and the BSDs, SetMenu changes an open menu in place if the new
// one has the same number and kind of items at every level. Any other menu
// waits until the open one has closed, since KDE Plasma's panel can crash
// when the items under an open submenu are replaced. The panel is another
// program: a click made just as SetMenu changes the item under it can run
// the new item.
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
// # Status
//
// Experimental: the StatusNotifierItem and dbusmenu backend has been tested
// against a fake StatusNotifierWatcher and host on a private bus, not
// against a real panel. On macOS a menu-bar icon with New Note and Quit was
// tried by hand through the Notes app (0.2). The Windows backend's message
// handling is tested with a fake shell; it compiles for 386, amd64 and
// arm64. The icon, its tooltip and its menu were tried by hand on Windows
// 11 (0.3), where the menu opened at the bottom right of the screen instead
// of at the pointer; that is fixed since (#113), not tried by hand again.
//
// # Windows limits
//
// Icon names a program icon resource ("APP", or "#101" for a numeric
// ID), not an icon theme; an unknown name shows the program's icon or
// the system's application icon. Template, OnScroll (the notification
// area reports no wheel) and the Image and Icon of menu items are not
// used. Tooltips show at most 127 UTF-16 units. If no taskbar runs when
// New is called, New returns ErrUnavailable rather than waiting for one.
package tray

import (
	"errors"
	"image"
)

// Status is how prominently the item shows.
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
	// (Windows); Image, if set, is used instead and is the only icon
	// macOS shows. Small images (22 to 64 pixels)
	// work best. On macOS a black-and-alpha Image set as Template adapts
	// to light and dark menu bars.
	Icon     string
	Image    image.Image
	Template bool
	// AttentionIcon and AttentionImage show while Status is
	// NeedsAttention (Linux, Windows).
	AttentionIcon  string
	AttentionImage image.Image
	Tooltip        string
	Status         Status // empty is Active
	Menu           []*MenuItem

	// OnActivate runs on a primary click (Linux and Windows; on macOS
	// only when the item has no menu). OnSecondaryActivate runs on a
	// middle click (Linux, Windows). OnScroll gets wheel movement over
	// the icon (Linux).
	OnActivate          func()
	OnSecondaryActivate func()
	OnScroll            func(delta int, horizontal bool)
}

// ErrUnavailable is returned when the desktop has no tray: on Linux,
// when no StatusNotifierWatcher runs (GNOME without the AppIndicator
// extension, for instance); on Windows, when the shell refuses the icon
// (no taskbar, as in a service).
var ErrUnavailable = errors.New("tray: no system tray")
