package window

import (
	"strings"
	"unicode/utf8"
)

// This file turns the menus given to Window.SetMenu into the full macOS
// menu bar: the application menu and the standard Edit and Window menus
// around the app's own. It has no build tag so its tests run everywhere;
// cocoa_darwin.go and menu_darwin.go build the NSMenus from the plan.

// menuAction is what a native menu item does when chosen.
type menuAction uint8

const (
	actNone       menuAction = iota // a separator or a submenu's title
	actApp                          // the app's item: MenuEvent with id
	actAbout                        // the standard About panel
	actHide                         // hide:
	actHideOthers                   // hideOtherApplications:
	actShowAll                      // unhideAllApplications:
	actQuit                         // CloseEvent to every window
	actMinimize                     // performMiniaturize:
	actZoom                         // performZoom:
	actClose                        // CloseEvent to the key window
	actEmoji                        // orderFrontCharacterPalette:
)

// menuSpecial marks the submenus NSApplication is told about.
type menuSpecial uint8

const (
	specialNone     menuSpecial = iota
	specialServices             // setServicesMenu:
	specialWindows              // setWindowsMenu:
	specialHelp                 // setHelpMenu:
)

// The NSEventModifierFlags bits of a key equivalent's modifier mask
// (platform/darwin's Flag constants, repeated here for other platforms).
const (
	nsShift   = 1 << 17
	nsControl = 1 << 18
	nsOption  = 1 << 19
	nsCommand = 1 << 20
)

// nativeItem is one NSMenuItem of the plan.
type nativeItem struct {
	title     string
	key       string // keyEquivalent, "" for none
	mask      uint64 // keyEquivalentModifierMask
	act       menuAction
	id        int // MenuEvent ID, for actApp
	disabled  bool
	forModal  bool // disabled only while a dialog is open (MenuItem.ForModal)
	checked   bool
	separator bool
	special   menuSpecial // of the submenu
	sub       []nativeItem
	hasSub    bool     // the item opens a submenu (sub may be empty: Services)
	app       bool     // the app's item or menu (its enabled state is the app's)
	sc        Shortcut // the app's Shortcut, for actApp (see appKey)
	quit      bool     // the app's item with MenuRoleQuit
}

// sameShape reports whether a and b differ at most in titles and in
// their disabled and checked states, which can be changed on the shown
// items without building the menus again.
func sameShape(a, b []nativeItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.key != y.key || x.mask != y.mask || x.act != y.act || x.id != y.id || x.sc != y.sc ||
			x.separator != y.separator || x.special != y.special || x.hasSub != y.hasSub || x.app != y.app || x.quit != y.quit ||
			!sameShape(x.sub, y.sub) {
			return false
		}
	}
	return true
}

// planMenuBar returns the menu bar for menus (Window.SetMenu's, nil for
// none) in an app called appName.
func planMenuBar(appName string, menus []MenuItem) []nativeItem {
	// Items with a role leave their menus for the application menu.
	var about, quit *MenuItem
	var settings []MenuItem
	var take func(items []MenuItem) []MenuItem
	take = func(items []MenuItem) []MenuItem {
		var out []MenuItem
		for _, it := range items {
			if it.Separator {
				out = append(out, it)
				continue
			}
			switch it.Role {
			case MenuRoleAbout:
				if about == nil {
					about = &it
					continue
				}
			case MenuRoleQuit:
				if quit == nil {
					quit = &it
					continue
				}
			case MenuRoleSettings:
				settings = append(settings, it)
				continue
			}
			if len(it.Submenu) > 0 {
				it.Submenu = tidySeparators(take(it.Submenu))
				if len(it.Submenu) == 0 {
					continue // only role items: nothing left to open
				}
			}
			out = append(out, it)
		}
		return out
	}
	var appMenus []MenuItem
	for _, m := range menus {
		if m.Separator {
			continue
		}
		m.Submenu = tidySeparators(take(m.Submenu))
		if len(m.Submenu) == 0 {
			continue
		}
		appMenus = append(appMenus, m)
	}

	// The key equivalents the app's own items take; standard items give
	// those up. Role items count: they are the app's too.
	used := map[[2]string]bool{}
	var collect func(items []MenuItem)
	collect = func(items []MenuItem) {
		for _, it := range items {
			if k, m, ok := keyEquivalent(it.Shortcut); ok && !it.Separator && len(it.Submenu) == 0 {
				used[[2]string{k, modsKey(m)}] = true
			}
			collect(it.Submenu)
		}
	}
	collect(appMenus)
	for _, it := range settings {
		collect([]MenuItem{it})
	}
	if about != nil {
		collect([]MenuItem{*about})
	}
	if quit != nil {
		collect([]MenuItem{*quit})
	}
	std := func(title string, act menuAction, key string, mask uint64) nativeItem {
		if key != "" && used[[2]string{key, modsKey(mask)}] {
			key, mask = "", 0
		}
		return nativeItem{title: title, act: act, key: key, mask: mask}
	}
	sep := nativeItem{separator: true}

	// The application menu.
	var app []nativeItem
	if about != nil {
		it := appItem(*about)
		it.title = "About " + appName
		app = append(app, it)
	} else {
		app = append(app, std("About "+appName, actAbout, "", 0))
	}
	app = append(app, sep)
	if len(settings) > 0 {
		for i, s := range settings {
			it := appItem(s)
			if i == 0 && s.Shortcut == (Shortcut{}) {
				d := std("", actNone, ",", nsCommand) // Command-Comma, unless the app took it
				it.key, it.mask = d.key, d.mask
			}
			app = append(app, it)
		}
		app = append(app, sep)
	}
	app = append(app,
		nativeItem{title: "Services", special: specialServices, hasSub: true},
		sep,
		std("Hide "+appName, actHide, "h", nsCommand),
		std("Hide Others", actHideOthers, "h", nsCommand|nsOption),
		std("Show All", actShowAll, "", 0),
		sep)
	if quit != nil {
		it := appItem(*quit)
		it.title, it.quit = "Quit "+appName, true
		if quit.Shortcut == (Shortcut{}) {
			q := std("", actNone, "q", nsCommand)
			it.key, it.mask = q.key, q.mask
		}
		app = append(app, it)
	} else {
		app = append(app, std("Quit "+appName, actQuit, "q", nsCommand))
	}
	bar := []nativeItem{{title: appName, hasSub: true, sub: app}}

	emoji := std("Emoji & Symbols", actEmoji, " ", nsCommand|nsControl)
	winItems := []nativeItem{
		std("Minimize", actMinimize, "m", nsCommand),
		std("Zoom", actZoom, "", 0),
		std("Close", actClose, "w", nsCommand),
	}
	// The Edit, Window and Help menus: the first with the role, else
	// (for apps that set no role) the first with the English title.
	edit, window, help := -1, -1, -1
	for i, m := range appMenus {
		switch {
		case m.Role == MenuRoleEdit && edit < 0:
			edit = i
		case m.Role == MenuRoleWindow && window < 0:
			window = i
		case m.Role == MenuRoleHelp && help < 0:
			help = i
		}
	}
	byTitle := func(at *int, title string) {
		if *at >= 0 {
			return
		}
		for i, m := range appMenus {
			if i != edit && i != window && i != help && strings.EqualFold(strings.TrimSpace(m.Label), title) {
				*at = i
				return
			}
		}
	}
	byTitle(&edit, "Edit")
	byTitle(&window, "Window")
	byTitle(&help, "Help")
	for i, m := range appMenus {
		top := nativeItem{title: m.Label, hasSub: true, sub: appItems(m.Submenu), app: true}
		switch i {
		case edit:
			top.sub = append(top.sub, sep, emoji)
		case window:
			top.special = specialWindows
			top.sub = append(append(append([]nativeItem(nil), winItems...), sep), top.sub...)
		case help:
			top.special = specialHelp
			if window < 0 {
				bar = append(bar, nativeItem{title: "Window", hasSub: true, special: specialWindows, sub: winItems})
			}
		}
		bar = append(bar, top)
		if i == 0 && edit < 0 {
			bar = append(bar, nativeItem{title: "Edit", hasSub: true, sub: []nativeItem{emoji}})
		}
	}
	if len(appMenus) == 0 {
		bar = append(bar, nativeItem{title: "Edit", hasSub: true, sub: []nativeItem{emoji}})
	}
	if window < 0 && help < 0 {
		bar = append(bar, nativeItem{title: "Window", hasSub: true, special: specialWindows, sub: winItems})
	}
	return bar
}

// appItems turns the app's items into native ones.
func appItems(items []MenuItem) []nativeItem {
	out := make([]nativeItem, 0, len(items))
	for _, it := range items {
		out = append(out, appItem(it))
	}
	return out
}

func appItem(it MenuItem) nativeItem {
	if it.Separator {
		return nativeItem{separator: true}
	}
	n := nativeItem{title: it.Label, disabled: it.Disabled, forModal: it.Disabled && it.ForModal,
		checked: it.Checked, app: true}
	if len(it.Submenu) > 0 {
		n.hasSub = true
		n.sub = appItems(it.Submenu)
		return n
	}
	n.act, n.id = actApp, it.ID
	if k, m, ok := keyEquivalent(it.Shortcut); ok {
		n.key, n.mask, n.sc = k, m, it.Shortcut
	}
	return n
}

// appKey reports whether a key press is one of plan's app items' key
// equivalents. Such presses must not go to NSMenu's performKeyEquivalent:,
// which would choose the item before the focused widget saw the key;
// they are delivered as KeyEvents instead (see MenuItem.Shortcut). The
// press matches when key and mods match the item's Shortcut, as the app
// will match it, or when chars (the event's charactersIgnoringModifiers)
// and the NSEventModifierFlags in flags match its key equivalent, as
// NSMenu would match it (other layouts, where the two can differ).
// Disabled items count too: their keys belong to the app either way.
// Key equivalents the plan added itself don't count.
func appKey(plan []nativeItem, key Key, mods Mods, chars string, flags uint64) bool {
	ev := KeyEvent{Key: key, Mods: mods, Pressed: true}
	mask := flags & (nsShift | nsControl | nsOption | nsCommand)
	for i := range plan {
		it := &plan[i]
		// sc is zero where the plan gave the item its key equivalent
		// (Settings' Command-Comma, Quit's Command-Q): the app doesn't
		// know those keys, so the menu chooses the item.
		if it.act == actApp && it.sc != (Shortcut{}) {
			if it.sc.Match(ev) || (chars != "" && it.mask == mask && strings.ToLower(chars) == it.key) {
				return true
			}
		}
		if appKey(it.sub, key, mods, chars, flags) {
			return true
		}
	}
	return false
}

// quitChord reports whether a key press is Command-Q: chars is the
// event's characters, flags its NSEventModifierFlags. With Command held
// a layout without Latin letters types them, and "Dvorak - QWERTY
// Command" types QWERTY's, so chars counts. plain, the event's
// charactersIgnoringModifiers, stands in where chars is no letter.
func quitChord(chars, plain string, flags uint64) bool {
	if len(chars) != 1 || !(chars[0]|0x20 >= 'a' && chars[0]|0x20 <= 'z') {
		chars = plain
	}
	return strings.EqualFold(chars, "q") && flags&(nsShift|nsControl|nsOption|nsCommand) == nsCommand
}

// quitAnswer is what Command-Q does while a modal window is open.
type quitAnswer uint8

const (
	quitNow     quitAnswer = iota // as the standard Quit item
	quitNothing                   // the app disabled its Quit item
	quitToApp                     // an app item's key: a KeyEvent
)

// modalQuit returns what Command-Q does while a modal window is open,
// by the first item of plan that holds it, as NSMenu would look. An
// ordinary app item's key stays the app's, also while the item is
// disabled (see appKey). With no such item it quits, so that a dialog
// never takes the way out away by accident. An item without
// MenuRoleQuit that is called Quit or Exit is the app's Quit item too.
func modalQuit(plan []nativeItem) quitAnswer {
	switch it := itemWithKey(plan, "q", nsCommand); {
	case it == nil:
		return quitNow
	case it.act == actApp && !it.quit && !quitTitle(it.title):
		return quitToApp
	case it.disabled && !it.forModal:
		return quitNothing
	}
	return quitNow
}

// quitForModal reports whether the item of plan that holds Command-Q is
// disabled only for a dialog. That can be one drawn inside the window,
// which the window itself knows nothing of.
func quitForModal(plan []nativeItem) bool {
	it := itemWithKey(plan, "q", nsCommand)
	return it != nil && it.forModal
}

// quitTitle reports whether title is the English name of a Quit item, as
// menus without roles go by their English titles.
func quitTitle(title string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(title), " ") // "Quit Notes"
	return strings.EqualFold(word, "Quit") || strings.EqualFold(word, "Exit")
}

// itemWithKey returns the first item of plan, depth first, with the key
// equivalent key and mask, or nil.
func itemWithKey(plan []nativeItem, key string, mask uint64) *nativeItem {
	for i := range plan {
		if it := &plan[i]; it.key == key && it.mask == mask {
			return it
		}
		if it := itemWithKey(plan[i].sub, key, mask); it != nil {
			return it
		}
	}
	return nil
}

// tidySeparators drops separators at the start and end of items and
// runs of more than one, which taking role items out can leave.
func tidySeparators(items []MenuItem) []MenuItem {
	out := items[:0:0]
	for _, it := range items {
		if it.Separator && (len(out) == 0 || out[len(out)-1].Separator) {
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	return out
}

// modsKey makes a mask part of a map key.
func modsKey(m uint64) string {
	return string(rune('0' + m>>17&0xf))
}

// keyEquivalent returns sc as an NSMenuItem key equivalent and modifier
// mask. ok is false for the zero Shortcut and for keys a key equivalent
// can't name (keypad keys, modifiers, Caps Lock); such items get no key
// equivalent.
func keyEquivalent(sc Shortcut) (key string, mask uint64, ok bool) {
	if sc == (Shortcut{}) {
		return "", 0, false
	}
	k := sc.Key
	switch {
	case k >= KeyA && k <= KeyZ:
		key = string(rune('a' + int(k-KeyA)))
	case k >= Key0 && k <= Key9:
		key = string(rune('0' + int(k-Key0)))
	case k >= KeyF1 && k <= KeyF24:
		key = string(rune(0xF704 + int(k-KeyF1))) // NSF1FunctionKey
	default:
		var r rune
		switch k {
		case KeySpace:
			r = ' '
		case KeyApostrophe, KeyComma, KeyMinus, KeyPeriod, KeySlash, KeySemicolon,
			KeyEqual, KeyLeftBracket, KeyBackslash, KeyRightBracket, KeyGrave:
			r, _ = utf8.DecodeRuneInString(keyNames[k])
			if sc.Plus {
				r = '+'
			}
		case KeyEscape:
			r = 0x1b
		case KeyEnter:
			r = '\r'
		case KeyTab:
			r = '\t'
		case KeyBackspace:
			// NSBackspaceCharacter, shown as ⌫. The Mac Delete key
			// types 0x7F, so NSMenu would never match this; the key
			// reaches the app as a KeyEvent anyway (appKey).
			r = 0x08
		case KeyDelete:
			r = 0xF728 // NSDeleteFunctionKey
		case KeyInsert:
			r = 0xF727
		case KeyUp:
			r = 0xF700
		case KeyDown:
			r = 0xF701
		case KeyLeft:
			r = 0xF702
		case KeyRight:
			r = 0xF703
		case KeyHome:
			r = 0xF729
		case KeyEnd:
			r = 0xF72B
		case KeyPageUp:
			r = 0xF72C
		case KeyPageDown:
			r = 0xF72D
		case KeyPrintScreen:
			r = 0xF72E
		case KeyScrollLock:
			r = 0xF72F
		case KeyPause:
			r = 0xF730
		case KeyMenu:
			r = 0xF735
		default:
			return "", 0, false
		}
		key = string(r)
	}
	m := sc.Mods
	if m.Has(ModSuper) {
		mask |= nsCommand
	}
	if m.Has(ModCtrl) {
		mask |= nsControl
	}
	if m.Has(ModAlt) {
		mask |= nsOption
	}
	if m.Has(ModShift) {
		mask |= nsShift
	}
	return key, mask, true
}
