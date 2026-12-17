package notify

// The Windows balloon backend's logic: one notification area icon that
// carries one balloon (NIF_INFO) at a time. It builds on every platform
// so it can be tested with a fake shell; balloon_windows.go connects it
// to Shell_NotifyIcon.

import (
	"image"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

// balloonCallback is the message the icon's events arrive as.
const balloonCallback = win32.WM_APP + 0x3A3

// balloonAPI is what the balloon backend needs from the system; tests
// fake it.
type balloonAPI interface {
	notifyIcon(msg uint32, nid *win32.NotifyIconData) error
	// appIcon is the program's icon for the notification area.
	appIcon() win32.HICON
	// picture makes the balloon's large icon from img, or else from an
	// .ico file at the absolute path icon; 0 when there is none.
	picture(img image.Image, icon string) win32.HICON
	destroyIcon(win32.HICON)
}

// balloon is the backend's state, used on the window's thread only.
//
// Each balloon gets an icon of its own, with the next icon ID of a ring
// of balloonIDs: events name the icon (HIWORD of lParam), so a late
// timeout or hide of a replaced or withdrawn balloon cannot close the
// one showing now. The ring is small because Explorer remembers icons by
// program and ID (the taskbar's "Other system tray icons" list); a new
// ID per balloon would leave one stale entry per notification.
type balloon struct {
	api        balloonAPI
	hwnd       win32.HWND
	taskbarMsg uint32
	emit       func(Event)
	appName    string

	closed bool
	uid    uint32      // icon ID of the showing balloon, 0 when none
	sent   uint32      // balloons sent, which picks the next icon ID
	cur    string      // ID of the showing balloon
	icon   win32.HICON // the notification area icon
	pic    win32.HICON // the showing balloon's picture
}

// balloonIDs is the size of the icon ID ring, and firstBalloonID its
// first ID; sys/tray's icon is ID 1, so a program using both does not
// share one remembered entry. Only an event that was already queued
// when its icon was deleted can be stale, and it would need three more
// balloons sent before it is handled to hit a reused ID.
const (
	balloonIDs     = 4
	firstBalloonID = 0x100
)

var balloonCaps = []string{"body", "icon-static"}

func (b *balloon) nid(uid, flags uint32) *win32.NotifyIconData {
	return &win32.NotifyIconData{Wnd: b.hwnd, ID: uid, Flags: flags}
}

// drop removes the showing balloon's icon, and with it the balloon, and
// frees its picture.
func (b *balloon) drop() {
	if b.uid != 0 {
		uid := b.uid
		b.uid, b.cur = 0, ""
		_ = b.api.notifyIcon(win32.NIM_DELETE, b.nid(uid, 0))
	}
	if b.pic != 0 {
		b.api.destroyIcon(b.pic)
		b.pic = 0
	}
}

// sendOn shows n as the balloon. A balloon with another ID that still
// shows is replaced and reported closed.
func (b *balloon) sendOn(id string, n *Notification) error {
	if b.closed {
		return ErrClosed
	}
	old := b.cur
	b.drop()
	if old != "" && old != id {
		b.emit(Event{ID: old, Closed: true, Reason: ClosedUnknown})
	}
	if b.icon == 0 {
		b.icon = b.api.appIcon()
	}
	uid := firstBalloonID + b.sent%balloonIDs
	b.sent++
	m := b.nid(uid, win32.NIF_MESSAGE|win32.NIF_ICON|win32.NIF_TIP|win32.NIF_SHOWTIP|win32.NIF_INFO)
	m.CallbackMessage = balloonCallback
	m.Icon = b.icon
	m.SetTip(b.appName)
	title, body := n.Title, n.Body
	if body == "" {
		// An empty szInfo removes the balloon instead of showing it.
		title, body = "", n.Title
	}
	m.SetInfoTitle(title)
	m.SetInfo(body)
	pic := b.api.picture(n.Image, n.Icon)
	if pic != 0 {
		m.InfoFlags = win32.NIIF_USER | win32.NIIF_LARGE_ICON
		m.BalloonIcon = pic
	}
	if n.Silent {
		m.InfoFlags |= win32.NIIF_NOSOUND
	}
	if n.Urgency == Low {
		m.InfoFlags |= win32.NIIF_RESPECT_QUIET_TIME
	}
	if err := b.api.notifyIcon(win32.NIM_ADD, m); err != nil {
		if pic != 0 {
			b.api.destroyIcon(pic)
		}
		if old == id {
			b.emit(Event{ID: old, Closed: true, Reason: ClosedUnknown})
		}
		return ErrUnavailable
	}
	b.uid, b.cur, b.pic = m.ID, id, pic
	v := b.nid(m.ID, 0)
	v.TimeoutOrVersion = win32.NOTIFYICON_VERSION_4
	_ = b.api.notifyIcon(win32.NIM_SETVERSION, v)
	return nil
}

// withdrawOn removes the balloon id.
func (b *balloon) withdrawOn(id string) error {
	if b.closed {
		return ErrClosed
	}
	if id == "" || id != b.cur {
		return ErrUnknownID
	}
	b.drop()
	b.emit(Event{ID: id, Closed: true, Reason: ClosedWithdrawn})
	return nil
}

// closeOn removes the icon for good.
func (b *balloon) closeOn() {
	if b.closed {
		return
	}
	b.drop()
	if b.icon != 0 {
		b.api.destroyIcon(b.icon)
		b.icon = 0
	}
	b.closed = true
}

// handle processes a window message; it reports false for messages it
// leaves to DefWindowProc.
func (b *balloon) handle(msg uint32, wp, lp uintptr) (uintptr, bool) {
	if b.closed {
		return 0, false
	}
	if msg == b.taskbarMsg && b.taskbarMsg != 0 {
		// Explorer restarted: the icon and its balloon are gone.
		if id := b.cur; id != "" {
			b.uid, b.cur = 0, ""
			b.drop()
			b.emit(Event{ID: id, Closed: true, Reason: ClosedUnknown})
		}
		return 0, false
	}
	if msg != balloonCallback {
		return 0, false
	}
	id := b.cur
	if id == "" || uint32(win32.HIWORD(lp)) != b.uid {
		return 0, true // a balloon that is gone already
	}
	switch uint32(win32.LOWORD(lp)) {
	case win32.NIN_BALLOONUSERCLICK:
		b.drop()
		b.emit(Event{ID: id, Action: DefaultAction})
		b.emit(Event{ID: id, Closed: true, Reason: ClosedDismissed})
	case win32.NIN_BALLOONTIMEOUT, win32.NIN_BALLOONHIDE:
		// Timed out, closed with its X, or hidden by the shell:
		// Windows does not say which.
		b.drop()
		b.emit(Event{ID: id, Closed: true, Reason: ClosedUnknown})
	}
	return 0, true
}
