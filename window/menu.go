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
	// Shortcut is the item's key equivalent, shown beside it and, on
	// macOS, chosen by its keys when they are held with Command. The zero
	// Shortcut is none. Shortcuts the platform's menus can't show (keypad
	// keys) are left off.
	Shortcut Shortcut
	// Disabled items are shown greyed and can't be chosen.
	Disabled bool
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
// when it has no Shortcut), and MenuRoleQuit replaces the standard Quit item's
// action, so Command-Q reports the item's ID instead of closing every
// window. Where menus are drawn in the window, roles change nothing.
type MenuRole uint8

// The menu roles; see MenuRole.
const (
	MenuRoleNone MenuRole = iota
	MenuRoleAbout
	MenuRoleSettings
	MenuRoleQuit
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
	// the system shows them.
	setMenu(w *Window, menus []MenuItem) bool
}

// SetMenu makes menus the window's native menus and reports whether the
// platform shows them; it returns false, and does nothing, where it has
// no native menu bar (everywhere but macOS for now). Each top-level item
// is a menu: its Label is the title and its Submenu the items. Choosing
// an item sends a MenuEvent with its ID.
//
// On macOS the menus go into the system menu bar while the window (or a
// popup of it) is the key window, after the application menu (About,
// Settings, Services, Hide, Hide Others, Show All and Quit) and with
// the standard Edit and Window menus kept: a menu titled "Edit" gets the
// Emoji & Symbols item, one titled "Window" the Minimize, Zoom and Close
// items and the window list, and one titled "Help" the help search; when
// there is no "Edit" or "Window" menu the standard one is added (Edit
// after the first menu, Window before "Help" or at the end). A standard
// item whose key equivalent one of menus' items also uses gives the key
// up to that item. When another window is key the menus stay until a
// window with menus of its own takes over; nil or empty menus give the
// window none, and closing it removes them.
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
