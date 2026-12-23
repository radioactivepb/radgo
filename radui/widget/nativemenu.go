package widget

import (
	"reflect"
	"slices"

	"git.radon.win/radon/radgo/radui/window"
)

// menuHost is implemented by hosts that can show menus in the system's
// menu bar (window.Window.SetMenu, which reports false where there is
// none).
type menuHost interface {
	SetMenu(menus []window.MenuItem) bool
}

// nativeMenuState is the Root's bookkeeping for the MenuBar shown in
// the system menu bar.
type nativeMenuState struct {
	bars   []*MenuBar                 // attached menu bars, in attach order
	bar    *MenuBar                   // the one shown natively, or nil
	sent   []window.MenuItem          // what the host was given last
	ids    []*MenuItem                // the items by MenuEvent ID - 1
	noHost bool                       // the host has no native menu bar
	scs    map[string]window.Shortcut // parsed MenuItem.Shortcut strings (shortcut)
}

func (r *Root) addMenuBar(b *MenuBar) {
	if !slices.Contains(r.menus.bars, b) {
		r.menus.bars = append(r.menus.bars, b)
	}
}

func (r *Root) removeMenuBar(b *MenuBar) {
	if i := slices.Index(r.menus.bars, b); i >= 0 {
		r.menus.bars = slices.Delete(r.menus.bars, i, i+1)
	}
}

// nativeCandidate returns the menu bar to show in the system menu bar:
// the first attached one in the Root's content that is not InWindow and
// not hidden (nor inside a hidden widget). disabled reports that it, or
// a widget around it, is disabled.
func (r *Root) nativeCandidate() (bar *MenuBar, disabled bool) {
	for _, b := range r.menus.bars {
		if b.InWindow || b.root != r {
			continue
		}
		ok, dis := true, false
		var top Widget = b
		for w := Widget(b); w != nil; w = w.WidgetBase().parent {
			wb := w.WidgetBase()
			if wb.hidden {
				ok = false
				break
			}
			dis = dis || wb.disabled
			top = w
		}
		if ok && top == r.content {
			return b, dis
		}
	}
	return nil, false
}

// menuOffState is why every item of the native menus is disabled.
type menuOffState uint8

const (
	menuOn    menuOffState = iota // it isn't
	menuOff                       // the menu bar is disabled
	menuModal                     // a modal dialog is open (MenuItem.ForModal)
)

// syncMenu gives the host the native menus of the bar to show, when
// they changed since it last did, and moves bars between the window and
// the system menu bar. Frame calls it, so changes to the items made in
// event handlers, timers and posted functions show at the next frame.
// While nothing changed it only compares the items with what it sent,
// without allocating: Frame runs for every input event and animation
// frame.
func (r *Root) syncMenu() {
	m := &r.menus
	h, ok := r.host.(menuHost)
	if !ok || m.noHost {
		return
	}
	bar, disabled := r.nativeCandidate()
	if bar == nil {
		if m.bar != nil {
			m.bar.setNative(false)
			m.bar, m.ids = nil, nil
		}
		if m.sent != nil {
			h.SetMenu(nil)
			m.sent = nil
		}
		return
	}
	off := menuOn
	switch {
	case disabled:
		off = menuOff
	case r.modalOpen():
		off = menuModal
	}
	for _, items := range bar.menus {
		syncActionItems(items)
	}
	if bar == m.bar && m.sent != nil && m.same(bar, off) {
		return
	}
	desc, ids := nativeMenus(bar.titles, bar.roles, bar.menus, off, m.shortcut)
	m.ids = ids
	if bar == m.bar && reflect.DeepEqual(desc, m.sent) {
		return
	}
	if !h.SetMenu(desc) {
		// No native menu bar here (or the window has closed): every bar
		// stays in the window.
		m.noHost = true
		if m.bar != nil {
			m.bar.setNative(false)
		}
		m.bar, m.sent, m.ids = nil, nil, nil
		return
	}
	if m.bar != bar {
		if m.bar != nil {
			m.bar.setNative(false)
		}
		bar.setNative(true)
		m.bar = bar
	}
	m.sent = desc
}

// maxShortcutCache bounds nativeMenuState.scs; an app that keeps making
// new shortcut strings only costs a parse each.
const maxShortcutCache = 256

// shortcut returns s parsed, the zero Shortcut for none or a bad one,
// from a cache: the same strings are parsed again and again.
func (m *nativeMenuState) shortcut(s string) window.Shortcut {
	if s == "" {
		return window.Shortcut{}
	}
	if sc, ok := m.scs[s]; ok {
		return sc
	}
	sc, err := window.ParseShortcut(s)
	if err != nil {
		sc = window.Shortcut{}
	}
	if m.scs == nil || len(m.scs) >= maxShortcutCache {
		m.scs = map[string]window.Shortcut{}
	}
	m.scs[s] = sc
	return sc
}

// same reports whether nativeMenus would describe bar's menus (with
// every item disabled unless off is menuOn) as m.sent, with the same items behind
// the IDs in m.ids, without building the description.
func (m *nativeMenuState) same(bar *MenuBar, off menuOffState) bool {
	n, ids := 0, 0
	for i, title := range bar.titles {
		if i >= len(bar.menus) {
			break
		}
		if n >= len(m.sent) {
			return false
		}
		top := &m.sent[n]
		n++
		var role window.MenuRole
		if i < len(bar.roles) {
			role = bar.roles[i]
		}
		if top.Label != title || top.Role != role || top.ID != 0 || top.Disabled || top.Checked ||
			top.Separator || top.Shortcut != (window.Shortcut{}) {
			return false
		}
		if !m.sameItems(bar.menus[i], top.Submenu, off, &ids) {
			return false
		}
	}
	return n == len(m.sent) && ids == len(m.ids)
}

// sameItems is same for one menu's items; id counts the IDs so far
// (nativeMenus numbers them depth first across the whole bar, so it
// continues from the menus before).
func (m *nativeMenuState) sameItems(items []*MenuItem, sent []window.MenuItem, off menuOffState, id *int) bool {
	k := 0
	for _, it := range items {
		if it == nil {
			continue
		}
		if k >= len(sent) {
			return false
		}
		n := &sent[k]
		k++
		if it.Separator {
			if !n.Separator {
				return false
			}
			continue
		}
		if n.Separator || n.Label != it.Label || n.Disabled != (it.Disabled || off != menuOn) ||
			n.ForModal != (!it.Disabled && off == menuModal) || n.Role != it.Role {
			return false
		}
		if len(it.Submenu) > 0 {
			if n.ID != 0 || !m.sameItems(it.Submenu, n.Submenu, off, id) {
				return false
			}
			continue
		}
		if len(n.Submenu) != 0 || *id >= len(m.ids) || m.ids[*id] != it {
			return false
		}
		*id++
		if n.ID != *id || n.Checked != (it.Checked != nil && *it.Checked) || n.Shortcut != m.shortcut(it.Shortcut) {
			return false
		}
	}
	return k == len(sent)
}

// menuChosen runs the action of the native menu item e names and
// reports whether e was for the Root's native menus.
func (r *Root) menuChosen(e window.MenuEvent) bool {
	m := &r.menus
	if m.bar == nil {
		return false
	}
	if e.ID < 1 || e.ID > len(m.ids) {
		return true // from menus since replaced
	}
	it := m.ids[e.ID-1]
	_, disabled := r.nativeCandidate()
	if it.Disabled || it.Action == nil || disabled || r.modalOpen() {
		return true
	}
	it.Action()
	return true
}

// nativeMenus describes a menu bar's menus (titles[i] opening menus[i],
// with roles[i] if there is one) as native menus. Every item that can be
// chosen gets the next MenuEvent ID, from 1; ids[ID-1] is the item. off
// disables every item unless it is menuOn. parse turns Shortcut strings into Shortcuts.
func nativeMenus(titles []string, roles []window.MenuRole, menus [][]*MenuItem, off menuOffState,
	parse func(string) window.Shortcut) (desc []window.MenuItem, ids []*MenuItem) {
	var conv func(items []*MenuItem) []window.MenuItem
	conv = func(items []*MenuItem) []window.MenuItem {
		var out []window.MenuItem
		for _, it := range items {
			switch {
			case it == nil:
				continue
			case it.Separator:
				out = append(out, window.MenuItem{Separator: true})
				continue
			}
			n := window.MenuItem{Label: it.Label, Disabled: it.Disabled || off != menuOn,
				ForModal: !it.Disabled && off == menuModal, Role: it.Role}
			if len(it.Submenu) > 0 {
				n.Submenu = conv(it.Submenu)
				out = append(out, n)
				continue
			}
			ids = append(ids, it)
			n.ID = len(ids)
			n.Checked = it.Checked != nil && *it.Checked
			n.Shortcut = parse(it.Shortcut)
			out = append(out, n)
		}
		return out
	}
	for i, title := range titles {
		if i >= len(menus) {
			break
		}
		top := window.MenuItem{Label: title, Submenu: conv(menus[i])}
		if i < len(roles) {
			top.Role = roles[i]
		}
		desc = append(desc, top)
	}
	return desc, ids
}
