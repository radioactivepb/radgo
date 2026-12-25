package window

// MenuItem describes an entry of a window's native menus (Window.SetMenu).
// The top-level items passed to SetMenu are the menus themselves: their
// Label is the menu's title and Submenu its items.
//
// The zero MenuItem is an enabled item with no label that reports ID 0.
type MenuItem struct {
	// Label is the item's text.
	Label string
	// ID is reported in the MenuEvent sent when the item is chosen. The
	// caller picks the numbers; give each item its own.
	ID int
	// Shortcut is the item's key equivalent, shown beside it. Pressing
	// its keys does not choose the item: they arrive as a KeyEvent like
	// any other key, so the focused part of the window sees them first
	// (Command-C in a text field copies even when an Edit menu item has
	// Command-C), and the app runs the item when nothing else used them
	// (Shortcut.Match; widget.MenuBar does this). The zero Shortcut is
	// none. Shortcuts the platform's menus can't show (keypad keys) are
	// left off. On macOS, while no window of the app has the keyboard
	// (for example all are minimised and the app is active), Command
	// shortcuts have no window to go to as a KeyEvent: the menu chooses
	// the item and a MenuEvent is sent to the window that owns the menu.
	Shortcut Shortcut
	// Disabled items are shown greyed and can't be chosen.
	Disabled bool
	// ForModal says that the item is Disabled only because a modal dialog
	// is open, not because the app disabled it. It changes nothing
	// unless Disabled is set. The Quit item then still answers its keys
	// while the dialog is open on macOS (see MenuRole). widget.MenuBar sets
	// it.
	//
	// Experimental: new in 0.4.
	ForModal bool
	// Checked shows a check mark beside the item.
	Checked bool
	// Separator makes the item a divider line; other fields are ignored.
	Separator bool
	// Role moves the item to the place the platform keeps for it (see
	// MenuRole). The zero Role leaves it where it is.
	Role MenuRole
	// Submenu, if not empty, opens beside the item, which then reports
	// no MenuEvent itself.
	Submenu []MenuItem
}

// MenuRole says that a menu item is one the platform has a fixed place
// for. On macOS the items with a role move to the application menu (the
// one named after the app): MenuRoleAbout replaces the standard "About"
// item, MenuRoleSettings items go below it (the first gets Command-Comma
// when it has no Shortcut), and MenuRoleQuit replaces the standard Quit
// item, so choosing it reports the item's ID instead of closing every
// window. A Settings or Quit item without a Shortcut gets Command-Comma
// or Command-Q, and those keys choose it like a click (a MenuEvent);
// a Shortcut of the app's own is a KeyEvent, as everywhere. While a modal
// window (Options.Modal) or a dialog inside the window (MenuItem.ForModal)
// is open, Command-Q asks every window to close,
// as the standard Quit item does; but it does nothing when the Quit item
// that has the key is disabled (other than for the dialog's sake, see
// MenuItem.ForModal), and when another of the app's items has
// it, it arrives as a KeyEvent in the modal window like that item's keys
// anywhere. An item called Quit or Exit counts as the Quit item there
// without the role; one with a name in another language needs it.
// SetShortcutCapture keeps every key from the menu bar.
//
// MenuRoleEdit, MenuRoleWindow and MenuRoleHelp are for top-level items
// (the menus themselves) and mark the app's Edit, Window and Help menus
// whatever their titles, so a localised "Bearbeiten" menu gets the
// standard Edit items instead of a second, English "Edit" menu beside
// it. Menus with none of these roles are recognised by their English
// titles "Edit", "Window" and "Help" as a fallback; a role wins over a
// title. On items inside a menu these three roles change nothing.
//
// Where menus are drawn in the window, roles change nothing.
type MenuRole uint8

// The menu roles; see MenuRole.
const (
	MenuRoleNone MenuRole = iota
	MenuRoleAbout
	MenuRoleSettings
	MenuRoleQuit
	MenuRoleEdit   // top level: the app's Edit menu
	MenuRoleWindow // top level: the app's Window menu
	MenuRoleHelp   // top level: the app's Help menu
)

// MenuEvent reports that the user chose the item with ID from the menus
// set with Window.SetMenu, by the mouse or by its key equivalent.
type MenuEvent struct {
	// Window is the window whose menus the item came from.
	Window *Window
	ID     int
}

// Target returns the window whose menus the item came from.
func (e MenuEvent) Target() *Window { return e.Window }

// menuBackend is implemented by backends that show menus in the
// system's menu bar.
type menuBackend interface {
	// setMenu sets the menus of w (nil for none) and reports whether
	// the system has a native menu bar.
	setMenu(w *Window, menus []MenuItem) bool
}

// SetMenu makes menus the window's native menus and reports whether the
// platform has a native menu bar; it returns false, and does nothing,
// where it has none (everywhere but macOS for now). A true result does
// not mean the menus are showing right now: on macOS another window's
// may be. Each top-level item is a menu: its Label is the title (give
// each a non-empty, distinct title; an empty one makes an invisible
// menu) and its Submenu the items. Choosing an item with the mouse sends
// a MenuEvent with its ID; its Shortcut arrives as a KeyEvent (see
// MenuItem.Shortcut; on macOS, with no window holding the keyboard, a
// shortcut chooses the item itself).
//
// On macOS the menus go into the system menu bar while the window (or a
// popup of it) is the key window, after the application menu (About,
// Settings, Services, Hide, Hide Others, Show All and Quit) and with
// the standard Edit and Window menus kept: the Edit menu (MenuRoleEdit,
// else the menu titled "Edit") gets the Emoji & Symbols item, the Window
// menu (MenuRoleWindow or "Window") the Minimize, Zoom and Close items
// and the window list, and the Help menu (MenuRoleHelp or "Help") the
// help search; when there is no Edit or Window menu the standard one is
// added (Edit after the first menu, Window before Help or at the end). A
// standard item whose key equivalent one of menus' items also uses gives
// the key up to that item. The standard items' and menus' titles are
// English for now. macOS adds items of its own too, for window tabs and
// full screen; AppOptions turns those off. When another window is key
// the menus stay until a window with menus of its own takes over, and
// while no window is key the bar shows those of a window that has some;
// nil or empty menus give the window none, and closing it removes them.
// While a native file dialog is open the app's items (and Quit and
// Close) are disabled.
//
// Call SetMenu again to change the menus, also to enable, disable,
// check or uncheck items: when only those (and labels) change, the
// shown items are updated in place, so an open menu stays open. The
// window keeps a copy of menus.
func (w *Window) SetMenu(menus []MenuItem) bool {
	if w.closed || w.app.err != nil {
		return false
	}
	mb, ok := w.app.be.(menuBackend)
	if !ok {
		return false
	}
	return mb.setMenu(w.Toplevel(), copyMenu(menus))
}

// copyMenu returns a deep copy of items, nil when it is empty.
func copyMenu(items []MenuItem) []MenuItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]MenuItem, len(items))
	for i, it := range items {
		it.Submenu = copyMenu(it.Submenu)
		out[i] = it
	}
	return out
}

// SetShortcutCapture, while on, gives the window the key presses that the
// system's menu bar would otherwise take, such as Command-Q, Command-H,
// Command-M and Command-W: they arrive as KeyEvents and choose no menu
// item, also in a modal window. It is for recording a shortcut; turn it
// off again when the recording ends. It reports whether there is such a
// menu bar: macOS only. Elsewhere, and on a closed window, it does
// nothing and returns false. On a popup it applies to the window the
// popup belongs to.
//
// Experimental: this method may change in a later release.
func (w *Window) SetShortcutCapture(on bool) bool {
	t := w.Toplevel()
	if w.closed || t.closed || t.be == nil {
		return false
	}
	return t.be.setShortcutCapture(on)
}
