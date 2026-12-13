package widget

import (
	"reflect"
	"slices"

	"git.radon.win/radon/radui-go/window"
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
	bars   []*MenuBar        // attached menu bars, in attach order
	bar    *MenuBar          // the one shown natively, or nil
	sent   []window.MenuItem // what the host was given last
	ids    []*MenuItem       // the items by MenuEvent ID - 1
	noHost bool              // the host has no native menu bar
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

// syncMenu gives the host the native menus of the bar to show, when
// they changed since it last did, and moves bars between the window and
// the system menu bar. Frame calls it, so changes to the items made in
// event handlers, timers and posted functions show at the next frame.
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
	desc, ids := nativeMenus(bar.titles, bar.menus, disabled || r.modalOpen())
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

// nativeMenus describes a menu bar's menus (titles[i] opening menus[i])
// as native menus. Every item that can be chosen gets the next MenuEvent
// ID, from 1; ids[ID-1] is the item. off disables every item.
func nativeMenus(titles []string, menus [][]*MenuItem, off bool) (desc []window.MenuItem, ids []*MenuItem) {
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
			n := window.MenuItem{Label: it.Label, Disabled: it.Disabled || off, Role: it.Role}
			if len(it.Submenu) > 0 {
				n.Submenu = conv(it.Submenu)
				out = append(out, n)
				continue
			}
			ids = append(ids, it)
			n.ID = len(ids)
			n.Checked = it.Checked != nil && *it.Checked
			if sc, err := window.ParseShortcut(it.Shortcut); err == nil {
				n.Shortcut = sc
			}
			out = append(out, n)
		}
		return out
	}
	for i, title := range titles {
		if i >= len(menus) {
			break
		}
		desc = append(desc, window.MenuItem{Label: title, Submenu: conv(menus[i])})
	}
	return desc, ids
}
