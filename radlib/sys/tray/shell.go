package tray

// The Windows backend's logic: the notification area icon's state, the
// menu and the handling of the icon's callback messages. It builds on
// every platform so it can be tested with a fake shell; shell_windows.go
// connects it to Shell_NotifyIcon and the Win32 menu calls.

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// shellCallback is the message the icon's events arrive as.
const shellCallback = win32.WM_APP + 0x3A2

// shellIconID is the uID of the tray's one icon on its own window.
const shellIconID = 1

// shellRetry is the first pause, and shellRetryMax the longest, between
// tries to add an icon the shell refuses (Options.WaitForHost). Tests
// change them.
var shellRetry, shellRetryMax = 250 * time.Millisecond, 2 * time.Second

// errWindowGone says that the tray's window no longer runs anything.
var errWindowGone = errors.New("tray: window closed")

// shellAPI is what the Windows backend needs from the system; tests
// fake it.
type shellAPI interface {
	notifyIcon(msg uint32, nid *win32.NotifyIconData) error
	// imageIcon makes a notification area icon from img.
	imageIcon(img image.Image) (win32.HICON, error)
	// namedIcon loads an icon resource of the program by name; an
	// empty or unknown name gives the program's own icon or the
	// system's application icon.
	namedIcon(name string) win32.HICON
	destroyIcon(win32.HICON)
	// popup shows the menu at the screen point x, y and returns the
	// chosen entry's ID, 0 when dismissed. refresh and endMenu are only
	// called while it runs, from its message loop.
	popup(menu []shellEntry, x, y int32) uint32
	// refresh changes the shown menu to these entries, which have its
	// shape. Without repaint only IDs differ.
	refresh(menu []shellEntry, repaint bool)
	// endMenu closes the shown menu.
	endMenu()
}

// shellEntry is one Win32 menu item to show.
type shellEntry struct {
	id    uint32 // 0 for separators and submenus
	label string // with & mnemonics
	flags uint32 // MF_*
	radio bool   // checked with a radio bullet (CheckMenuRadioItem)
	sub   []shellEntry
}

// menuBox holds the newest menu given to SetMenu until the window's
// thread takes it.
type menuBox struct {
	mu   sync.Mutex
	menu []*MenuItem
	full bool
}

func (b *menuBox) put(menu []*MenuItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.menu, b.full = menu, true
}

func (b *menuBox) take() ([]*MenuItem, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	menu, full := b.menu, b.full
	b.menu, b.full = nil, false
	return menu, full
}

// shellTray is the Windows backend's state. All of it but pending is
// used on the window's thread only.
type shellTray struct {
	api        shellAPI
	hwnd       win32.HWND
	taskbarMsg uint32
	o          Options
	added      bool
	versioned  bool // the shell also took the icon's version
	closed     bool
	// restarted, if not nil, hears of each TaskbarCreated.
	restarted chan struct{}

	icon, attention win32.HICON

	items   map[uint32]*MenuItem   // menu ID -> the tray's copy
	parents map[uint32][]*MenuItem // menu ID -> the copy's siblings
	ids     map[*MenuItem]uint32   // the copy -> its menu ID
	// nextID keeps counting across SetMenu, so an ID never names two
	// items (#339).
	nextID uint32

	pending menuBox // any goroutine

	// opening is true from OnMenu(true) until the popup returns, and up
	// while the popup runs. shown, shownItems and shownParents are then
	// the menu the user sees, which SetMenu may have left behind.
	opening, up  bool
	shown        []shellEntry
	shownItems   map[uint32]*MenuItem
	shownParents map[uint32][]*MenuItem
}

func (t *shellTray) tip() string {
	switch {
	case t.o.Tooltip != "":
		return t.o.Tooltip
	case t.o.Title != "":
		return t.o.Title
	}
	return t.o.ID
}

func (t *shellTray) nid(flags uint32) *win32.NotifyIconData {
	n := &win32.NotifyIconData{Wnd: t.hwnd, ID: shellIconID, Flags: flags}
	return n
}

// fill sets everything the icon shows.
func (t *shellTray) fill() *win32.NotifyIconData {
	n := t.nid(win32.NIF_MESSAGE | win32.NIF_ICON | win32.NIF_TIP | win32.NIF_SHOWTIP | win32.NIF_STATE)
	n.CallbackMessage = shellCallback
	n.Icon = t.icon
	if t.o.Status == NeedsAttention && t.attention != 0 {
		n.Icon = t.attention
	}
	n.SetTip(t.tip())
	n.StateMask = win32.NIS_HIDDEN
	if t.o.Status == Passive {
		n.State = win32.NIS_HIDDEN
	}
	return n
}

// loadIcons (re)creates the icon handles from the options, at the
// current icon size.
func (t *shellTray) loadIcons() {
	t.freeIcons()
	t.icon = t.makeIcon(t.o.Image, t.o.Icon)
	if t.o.AttentionImage != nil || t.o.AttentionIcon != "" {
		t.attention = t.makeIcon(t.o.AttentionImage, t.o.AttentionIcon)
	}
}

func (t *shellTray) makeIcon(img image.Image, name string) win32.HICON {
	if img != nil {
		if h, err := t.api.imageIcon(img); err == nil {
			return h
		}
	}
	return t.api.namedIcon(name)
}

func (t *shellTray) freeIcons() {
	for _, h := range []win32.HICON{t.icon, t.attention} {
		if h != 0 {
			t.api.destroyIcon(h)
		}
	}
	t.icon, t.attention = 0, 0
}

// add puts the icon in the notification area.
func (t *shellTray) add() error {
	if t.icon == 0 {
		t.loadIcons()
	}
	if err := t.api.notifyIcon(win32.NIM_ADD, t.fill()); err != nil {
		return err
	}
	t.added = true
	v := t.nid(0)
	v.TimeoutOrVersion = win32.NOTIFYICON_VERSION_4
	err := t.api.notifyIcon(win32.NIM_SETVERSION, v)
	t.versioned = err == nil
	return err
}

// addAgain adds an icon the shell refused before, unless TaskbarCreated
// has done it by now.
func (t *shellTray) addAgain() error {
	if t.added && t.versioned {
		return nil
	}
	// A shell that is busy can take the icon and still report a failure,
	// and then refuses to add it twice.
	_ = t.api.notifyIcon(win32.NIM_DELETE, t.nid(0))
	t.added = false
	return t.add()
}

// waitAdded tries to add the icon the shell refused until it takes it:
// when the taskbar is (re)created, and every so often, as a shell that
// is starting may refuse an icon with its taskbar already there. call
// runs a function on the window's thread. It returns ctx's error if ctx
// ends first, or errWindowGone.
func (t *shellTray) waitAdded(ctx context.Context, call func(func() error) error) error {
	delay := shellRetry
	for {
		select {
		case <-t.restarted:
			delay = shellRetry
		case <-time.After(delay):
			delay = min(2*delay, shellRetryMax)
		case <-ctx.Done():
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := call(t.addAgain); err == nil || errors.Is(err, errWindowGone) {
			return err
		}
	}
}

// update shows the current options.
func (t *shellTray) update() {
	if t.added && !t.closed {
		_ = t.api.notifyIcon(win32.NIM_MODIFY, t.fill())
	}
}

// remove takes the icon away and frees it.
func (t *shellTray) remove() {
	if t.closed {
		return
	}
	t.closed = true
	if t.up {
		t.api.endMenu()
	}
	if t.added {
		_ = t.api.notifyIcon(win32.NIM_DELETE, t.nid(0))
		t.added = false
	}
	t.freeIcons()
}

func (t *shellTray) setIcons(f func()) {
	f()
	t.loadIcons()
	t.update()
}

func (t *shellTray) setMenu(items []*MenuItem) {
	t.items = map[uint32]*MenuItem{}
	t.parents = map[uint32][]*MenuItem{}
	t.ids = map[*MenuItem]uint32{}
	t.o.Menu = t.number(items)
	if !t.up || t.closed {
		return
	}
	// The menu shows. One of the same shape changes it where it is;
	// another one waits, and a click stays with what the user sees (#390).
	m := t.entries(t.o.Menu)
	if !sameShape(t.shown, m) {
		return
	}
	t.api.refresh(m, !sameLooks(t.shown, m))
	t.shown, t.shownItems, t.shownParents = m, t.items, t.parents
}

// applyPending takes the menu SetMenu left, if there is one.
func (t *shellTray) applyPending() {
	if items, ok := t.pending.take(); ok {
		t.setMenu(items)
	}
}

// closeMenu closes the menu if it shows.
func (t *shellTray) closeMenu() {
	if t.up {
		t.api.endMenu()
	}
}

// sameShape reports whether a shown menu of the entries a can be changed
// into b: the same number of entries at every level, each at its
// position the same kind (separator, submenu or plain item).
func sameShape(a, b []shellEntry) bool {
	if len(a) != len(b) {
		return false
	}
	const kind = win32.MF_SEPARATOR | win32.MF_POPUP
	for i := range a {
		if a[i].flags&kind != b[i].flags&kind || !sameShape(a[i].sub, b[i].sub) {
			return false
		}
	}
	return true
}

// sameLooks reports whether two menus of the same shape look alike:
// only their IDs may differ.
func sameLooks(a, b []shellEntry) bool {
	for i := range a {
		if a[i].label != b[i].label || a[i].flags != b[i].flags || a[i].radio != b[i].radio || !sameLooks(a[i].sub, b[i].sub) {
			return false
		}
	}
	return true
}

// number gives every item of the copied tree a new ID.
func (t *shellTray) number(items []*MenuItem) []*MenuItem {
	for _, it := range items {
		if it.Separator {
			continue
		}
		t.nextID++
		if t.nextID == 0 { // never 0, which means "dismissed"
			t.nextID++
		}
		t.items[t.nextID] = it
		t.parents[t.nextID] = items
		t.ids[it] = t.nextID
		t.number(it.Submenu)
	}
	return items
}

// copyMenu deep-copies a menu, dropping nil items, so later changes by
// the program do not reach the tray's thread.
func copyMenu(items []*MenuItem) []*MenuItem {
	var out []*MenuItem
	for _, it := range items {
		if it == nil {
			continue
		}
		c := *it
		c.Submenu = copyMenu(it.Submenu)
		out = append(out, &c)
	}
	return out
}

// entries builds the Win32 menu from the tray's copies.
func (t *shellTray) entries(items []*MenuItem) []shellEntry {
	var out []shellEntry
	for _, it := range items {
		if it.Hidden {
			continue
		}
		if it.Separator {
			if len(out) > 0 && out[len(out)-1].flags&win32.MF_SEPARATOR == 0 {
				out = append(out, shellEntry{flags: win32.MF_SEPARATOR})
			}
			continue
		}
		e := shellEntry{label: mnemonic(it.Label)}
		if it.Disabled {
			e.flags |= win32.MF_GRAYED
		}
		if len(it.Submenu) > 0 {
			e.flags |= win32.MF_POPUP
			e.sub = t.entries(it.Submenu)
		} else {
			e.id = t.ids[it]
			switch {
			case it.Check == Checkbox && it.Checked:
				e.flags |= win32.MF_CHECKED
			case it.Check == Radio && it.Checked:
				e.radio = true
			}
		}
		out = append(out, e)
	}
	if n := len(out); n > 0 && out[n-1].flags&win32.MF_SEPARATOR != 0 {
		out = out[:n-1]
	}
	return out
}

// mnemonic turns the portable "_Open" mnemonic mark into Win32's
// "&Open": "__" is a literal underscore and "&" is doubled.
func mnemonic(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			b.WriteString("&&")
		case '_':
			if i+1 < len(s) && s[i+1] == '_' {
				b.WriteByte('_')
				i++
			} else if i+1 < len(s) {
				b.WriteByte('&')
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// handle processes a window message; it reports false for messages it
// leaves to DefWindowProc.
func (t *shellTray) handle(msg uint32, wp, lp uintptr) (uintptr, bool) {
	if t.closed {
		return 0, false
	}
	if msg == t.taskbarMsg && t.taskbarMsg != 0 {
		// Explorer restarted: the icon is gone. The DPI may have
		// changed too, so the icons are made again.
		t.added = false
		t.loadIcons()
		_ = t.add()
		select {
		case t.restarted <- struct{}{}: // not on a nil channel
		default:
		}
		return 0, false
	}
	if msg != shellCallback {
		return 0, false
	}
	x, y := win32.XLParam(wp), win32.YLParam(wp) // NOTIFYICON_VERSION_4 anchor
	switch uint32(win32.LOWORD(lp)) {
	case win32.NIN_SELECT, win32.NIN_KEYSELECT:
		if t.o.OnActivate != nil {
			t.o.OnActivate()
		} else {
			t.showMenu(x, y)
		}
	case win32.WM_CONTEXTMENU:
		if len(t.entries(t.o.Menu)) > 0 {
			t.showMenu(x, y)
		} else if t.o.OnActivate != nil {
			t.o.OnActivate()
		}
	case win32.WM_MBUTTONUP:
		if t.o.OnSecondaryActivate != nil {
			t.o.OnSecondaryActivate()
		}
	}
	return 0, true
}

func (t *shellTray) showMenu(x, y int32) {
	// One menu at a time: the icon can be clicked again while the menu
	// shows, or while OnMenu runs a message loop of its own.
	if t.opening || len(t.entries(t.o.Menu)) == 0 {
		return
	}
	t.opening = true
	t.onMenu(true)
	// A SetMenu made in OnMenu(true) is in the menu that opens.
	t.applyPending()
	var id uint32
	var items map[uint32]*MenuItem
	var parents map[uint32][]*MenuItem
	if m := t.entries(t.o.Menu); len(m) > 0 && !t.closed {
		t.shown, t.shownItems, t.shownParents = m, t.items, t.parents
		t.up = true
		id = t.api.popup(m, x, y)
		t.up = false
		// SetMenu can run while the menu shows, in the popup's message
		// loop. It makes new maps, and the choice is one of those shown.
		items, parents = t.shownItems, t.shownParents
		t.shown, t.shownItems, t.shownParents = nil, nil, nil
	}
	t.opening = false
	if t.closed {
		return
	}
	t.onMenu(false)
	if id != 0 && !t.closed {
		click(items[id], parents[id])
	}
}

func (t *shellTray) onMenu(open bool) {
	if t.o.OnMenu != nil {
		t.o.OnMenu(open)
	}
}

// click flips checks and runs the callbacks of it, whose siblings are
// sibs.
func click(it *MenuItem, sibs []*MenuItem) {
	if it == nil || it.Disabled {
		return
	}
	type toggled struct {
		f  func(bool)
		on bool
	}
	var toggles []toggled
	switch it.Check {
	case Checkbox:
		it.Checked = !it.Checked
		toggles = append(toggles, toggled{it.OnToggle, it.Checked})
	case Radio:
		if !it.Checked {
			i := 0
			for sibs[i] != it {
				i++
			}
			lo, hi := i, i
			for lo > 0 && sibs[lo-1].Check == Radio {
				lo--
			}
			for hi+1 < len(sibs) && sibs[hi+1].Check == Radio {
				hi++
			}
			for _, s := range sibs[lo : hi+1] {
				if s.Checked {
					s.Checked = false
					toggles = append(toggles, toggled{s.OnToggle, false})
				}
			}
			it.Checked = true
			toggles = append(toggles, toggled{it.OnToggle, true})
		}
	}
	for _, tg := range toggles {
		if tg.f != nil {
			tg.f(tg.on)
		}
	}
	if it.OnClick != nil {
		it.OnClick()
	}
}
