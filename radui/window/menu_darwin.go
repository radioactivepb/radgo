//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// menuState keeps the main menu (the system menu bar while the app is
// active): the application menu, the standard Edit and Window menus and
// the menus windows set with SetMenu, as planned by planMenuBar
// (menuplan.go). The bar shows the menus of the key window when it has
// some, else those it showed last, while their window is open.
//
// Items that need the app (Quit, Close and the app's own items) are
// pointed at the backend's actions array, like the windows' close
// buttons; pollState hands their senders to chosen. Items AppKit handles
// itself (Hide, Minimize, the About panel) keep their standard actions.
type menuState struct {
	b       *cocoaBackend
	appName string
	bar     darwin.ID // retained NSMenu set as the main menu
	plan    []nativeItem
	items   []darwin.ID // the bar's NSMenuItems, in plan order, depth first
	acts    map[darwin.ID]menuRef
	owner   *Window // whose menus the bar shows, nil for none
	byWin   map[*Window][]MenuItem
	dirty   bool        // byWin changed since the bar was planned
	sheet   bool        // a native sheet has the keyboard (setSheet)
	native  bool        // a window that is not the app's has the keyboard (setNative)
	modal   bool        // a native modal panel runs (setModal)
	edit    []darwin.ID // the items of setEditKeys, while they are in the bar
}

// menuRef is what a chosen item routed to the actions array means.
type menuRef struct {
	act  menuAction
	id   int
	quit bool // the app's Quit item
}

func (m *menuState) init(b *cocoaBackend) {
	m.b = b
	m.byWin = map[*Window][]MenuItem{}
	name := darwin.Class("NSBundle").Send("mainBundle").
		Send("objectForInfoDictionaryKey:", darwin.String("CFBundleName")).GoString()
	if name == "" {
		name = darwin.Class("NSProcessInfo").Send("processInfo").Send("processName").GoString()
	}
	m.appName = name
	m.show(planMenuBar(m.appName, nil))
}

// setMenu implements menuBackend.
func (b *cocoaBackend) setMenu(w *Window, menus []MenuItem) bool {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	m := &b.menus
	if len(menus) == 0 {
		if _, ok := m.byWin[w]; !ok {
			return true
		}
		delete(m.byWin, w)
	} else {
		m.byWin[w] = menus
	}
	m.dirty = true
	m.update()
	return true
}

// windowClosed forgets w's menus; the next update shows another's.
func (m *menuState) windowClosed(w *Window) {
	if _, ok := m.byWin[w]; ok {
		delete(m.byWin, w)
		m.dirty = true
	}
}

// update shows the menus of the key window, if it has some, or keeps
// showing the current owner's while that is open, else those of any
// window with menus (also while no window is key), else none.
func (m *menuState) update() {
	owner := m.owner
	if kf := m.b.kbFocus; kf != nil {
		if k := kf.w.Toplevel(); m.byWin[k] != nil {
			owner = k
		}
	}
	if owner == nil || m.byWin[owner] == nil {
		owner = nil
		for _, cw := range m.b.windows {
			if m.byWin[cw.w] != nil {
				owner = cw.w
				break
			}
		}
	}
	if owner == m.owner && !m.dirty {
		return
	}
	m.owner, m.dirty = owner, false
	var menus []MenuItem
	if owner != nil {
		menus = m.byWin[owner]
	}
	m.show(planMenuBar(m.appName, menus))
}

// chosen handles a sender from the actions array and reports whether it
// was one of the bar's items.
func (m *menuState) chosen(sender darwin.ID) bool {
	r, ok := m.acts[sender]
	if !ok {
		return false
	}
	b := m.b
	switch r.act {
	case actApp:
		if r.quit && (m.sheet || m.owner != nil && m.owner.sheet) {
			// The window it would go to is behind the sheet and gets
			// no events.
			m.quit()
		} else if m.owner != nil && !m.owner.closed {
			b.app.push(MenuEvent{Window: m.owner, ID: r.id})
		}
	case actQuit:
		m.quit()
	case actClose:
		if b.kbFocus != nil {
			b.app.push(CloseEvent{b.kbFocus.w})
		}
	}
	return true
}

// quit is the standard Quit item: it asks every window to close.
func (m *menuState) quit() {
	// The ask first: an OnClose that refuses then comes after it and
	// calls the quit off.
	m.b.app.push(QuitEvent{})
	for _, cw := range m.b.windows {
		m.b.app.push(CloseEvent{cw.w})
	}
}

// appKey reports whether the key press ev (with key and mods as the
// backend translated them) is one of the shown app items' key
// equivalents, which handle delivers as a KeyEvent instead of letting
// the menu choose the item (see appKey in menuplan.go).
func (m *menuState) appKey(ev darwin.ID, key Key, mods Mods, flags uint64) bool {
	if m.owner == nil {
		return false
	}
	return appKey(m.plan, key, mods, ev.Send("charactersIgnoringModifiers").GoString(), flags)
}

// setModal disables the items that need the app (its own, Quit and
// Close) while a native modal panel runs (on), and gives them their
// planned state back afterwards. AppKit can't do it: the menus holding
// app items don't auto-enable, and the actions array answers every
// action, so a click or key equivalent during the panel would be queued
// and acted on after it.
func (m *menuState) setModal(on bool) {
	m.modal = on
	m.setEditKeys()
	i := 0
	m.walk(m.plan, &i, func(it *nativeItem, ni darwin.ID) {
		switch it.act {
		case actApp, actQuit, actClose:
			ni.Send("setEnabled:", !on && m.enabled(it))
		}
	})
}

// setSheet disables the app's own items and Close while a native sheet
// is the key window: they would act on the window behind it. Quit stays,
// as with the app's own dialogs (#111); the app's own Quit item then does
// what the standard one does.
func (m *menuState) setSheet(on bool) {
	if m.sheet == on {
		return
	}
	m.sheet = on
	i := 0
	m.walk(m.plan, &i, func(it *nativeItem, ni darwin.ID) {
		switch it.act {
		case actApp, actClose:
			ni.Send("setEnabled:", m.enabled(it))
		}
	})
}

// setNative says whether a native window, such as a sheet or the About
// window, is the key window.
func (m *menuState) setNative(on bool) {
	m.native = on
	m.setEditKeys()
}

// editKeys are the standard Edit menu's items.
var editKeys = []struct {
	title, sel, key string
	mask            uint64
}{
	{"Undo", "undo:", "z", nsCommand},
	{"Redo", "redo:", "z", nsCommand | nsShift},
	{"Cut", "cut:", "x", nsCommand},
	{"Copy", "copy:", "c", nsCommand},
	{"Paste", "paste:", "v", nsCommand},
	{"Select All", "selectAll:", "a", nsCommand},
}

// setEditKeys puts the standard editing items into the bar while a native
// window has the keyboard (a sheet, a panel, the About window), and takes
// them out after it. Cocoa's text fields have no Command-C of their own:
// they rely on a menu item with the action copy:. That holds for the
// panels macOS runs in another process (Save) too, which ask the main menu
// for it.
// The app's own Edit items are no help: they go to the app, and AppKit
// prefers one with the same key to ours even when it is disabled. So
// those have no keys meanwhile. Ours are hidden, in the application menu.
//
// They can't stay: a Command key goes to the bar before it goes to the
// app's window, which has no use for these actions.
func (m *menuState) setEditKeys() {
	on := m.bar != 0 && (m.native || m.modal)
	if on == (len(m.edit) > 0) {
		return
	}
	if !on {
		m.dropEditKeys()
		m.clashing(func(it *nativeItem, ni darwin.ID) {
			ni.Send("setKeyEquivalent:", darwin.String(it.key))
		})
		return
	}
	m.clashing(func(_ *nativeItem, ni darwin.ID) {
		ni.Send("setKeyEquivalent:", darwin.String(""))
	})
	menu := m.bar.Send("itemAtIndex:", 0).Send("submenu")
	for i, k := range editKeys {
		ni := darwin.Class("NSMenuItem").Send("alloc").Send("initWithTitle:action:keyEquivalent:",
			darwin.String(k.title), darwin.Sel(k.sel), darwin.String(k.key))
		ni.Send("setKeyEquivalentModifierMask:", k.mask)
		ni.Send("setHidden:", true)
		ni.Send("setAllowsKeyEquivalentWhenHidden:", true)
		menu.Send("insertItem:atIndex:", ni, i)
		m.edit = append(m.edit, ni)
	}
}

// clashing calls f for the bar's items that have the key of one of
// editKeys.
func (m *menuState) clashing(f func(it *nativeItem, ni darwin.ID)) {
	i := 0
	m.walk(m.plan, &i, func(it *nativeItem, ni darwin.ID) {
		for _, k := range editKeys {
			if it.key == k.key && it.mask == k.mask {
				f(it, ni)
				return
			}
		}
	})
}

// dropEditKeys takes the items of setEditKeys out of the bar.
func (m *menuState) dropEditKeys() {
	for _, ni := range m.edit {
		ni.Send("menu").Send("removeItem:", ni)
		ni.Release()
	}
	m.edit = nil
}

// enabled reports whether it is to be enabled in the bar now.
func (m *menuState) enabled(it *nativeItem) bool {
	return !it.disabled && !(m.sheet && (it.act == actApp && !it.quit || it.act == actClose))
}

// walk calls f for each item of plan and its NSMenuItem, depth first,
// as fill recorded them in m.items; i walks m.items.
func (m *menuState) walk(plan []nativeItem, i *int, f func(it *nativeItem, ni darwin.ID)) {
	for k := range plan {
		ni := m.items[*i]
		*i++
		f(&plan[k], ni)
		m.walk(plan[k].sub, i, f)
	}
}

// close takes the bar down (App.Close).
func (m *menuState) close() {
	if m.bar == 0 {
		return
	}
	m.b.nsapp.Send("setHelpMenu:", darwin.ID(0))
	m.b.nsapp.Send("setMainMenu:", darwin.ID(0))
	m.dropEditKeys()
	m.bar.Release()
	m.bar, m.plan, m.items, m.acts = 0, nil, nil, nil
}

// show makes plan the main menu. When only titles and the enabled and
// checked states differ from the bar shown, it changes those on the
// shown items, so a menu the user has open stays open; otherwise it
// builds the bar again.
func (m *menuState) show(plan []nativeItem) {
	if m.bar != 0 && sameShape(m.plan, plan) {
		i := 0
		m.patch(m.plan, plan, &i)
		m.plan = plan
		return
	}
	nsapp := m.b.nsapp
	nsapp.Send("setHelpMenu:", darwin.ID(0))
	bar := darwin.Alloc("NSMenu")
	m.items = m.items[:0]
	m.acts = map[darwin.ID]menuRef{}
	m.fill(bar, plan)
	nsapp.Send("setMainMenu:", bar)
	m.dropEditKeys()
	if m.bar != 0 {
		m.bar.Release()
	}
	m.bar, m.plan = bar, plan
	m.setEditKeys()
}

// fill adds items to menu, recording each NSMenuItem in m.items.
func (m *menuState) fill(menu darwin.ID, items []nativeItem) {
	for _, it := range items {
		if it.app {
			// AppKit would enable every item whose target answers its
			// action, as the actions array always does, and might
			// enable a submenu parent the app disabled.
			menu.Send("setAutoenablesItems:", false)
			break
		}
	}
	for _, it := range items {
		if it.separator {
			sep := darwin.Class("NSMenuItem").Send("separatorItem")
			menu.Send("addItem:", sep)
			m.items = append(m.items, sep)
			continue
		}
		var sel darwin.SEL
		var target darwin.ID
		switch it.act {
		case actApp, actQuit, actClose:
			sel, target = darwin.Sel("addObject:"), m.b.actions
		case actAbout:
			sel, target = darwin.Sel("orderFrontStandardAboutPanel:"), m.b.nsapp
		case actHide:
			sel = darwin.Sel("hide:")
		case actHideOthers:
			sel = darwin.Sel("hideOtherApplications:")
		case actShowAll:
			sel = darwin.Sel("unhideAllApplications:")
		case actMinimize:
			sel = darwin.Sel("performMiniaturize:")
		case actZoom:
			sel = darwin.Sel("performZoom:")
		case actEmoji:
			sel, target = darwin.Sel("orderFrontCharacterPalette:"), m.b.nsapp
		}
		ni := darwin.Class("NSMenuItem").Send("alloc").Send("initWithTitle:action:keyEquivalent:",
			darwin.String(it.title), sel, darwin.String(it.key))
		if it.key != "" {
			ni.Send("setKeyEquivalentModifierMask:", it.mask)
		}
		if target != 0 {
			ni.Send("setTarget:", target)
		}
		if !m.enabled(&it) {
			ni.Send("setEnabled:", false)
		}
		if it.checked {
			ni.Send("setState:", 1) // NSControlStateValueOn
		}
		switch it.act {
		case actApp, actQuit, actClose:
			m.acts[ni] = menuRef{it.act, it.id, it.quit}
		}
		m.items = append(m.items, ni)
		if it.hasSub {
			sub := darwin.Class("NSMenu").Send("alloc").Send("initWithTitle:", darwin.String(it.title))
			m.fill(sub, it.sub)
			ni.Send("setSubmenu:", sub)
			switch it.special {
			case specialServices:
				m.b.nsapp.Send("setServicesMenu:", sub)
			case specialWindows:
				m.b.nsapp.Send("setWindowsMenu:", sub)
			case specialHelp:
				m.b.nsapp.Send("setHelpMenu:", sub)
			}
			sub.Release()
		}
		menu.Send("addItem:", ni)
		ni.Release()
	}
}

// patch changes the shown items of old into those of plan, which has
// the same shape (sameShape). i walks m.items.
func (m *menuState) patch(old, plan []nativeItem, i *int) {
	for k, it := range plan {
		ni := m.items[*i]
		*i++
		was := old[k]
		if !it.separator {
			if it.title != was.title {
				ni.Send("setTitle:", darwin.String(it.title))
				if it.hasSub {
					ni.Send("submenu").Send("setTitle:", darwin.String(it.title))
				}
			}
			if it.disabled != was.disabled {
				ni.Send("setEnabled:", m.enabled(&it))
			}
			if it.checked != was.checked {
				state := 0
				if it.checked {
					state = 1
				}
				ni.Send("setState:", state)
			}
		}
		m.patch(was.sub, it.sub, i)
	}
}
