//go:build windows

package tray

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Tray is an icon in the Windows notification area. Its methods may be
// called from any goroutine.
type Tray struct {
	w *winshell.Window
	t *shellTray // used on w's thread only
}

// New adds an icon to the notification area. A nil o means all
// defaults; New keeps a copy of *o. The icon lives on a hidden window
// with a message loop on an OS thread of its own; callbacks run there,
// and the setters hand their change to it and return at once. The menu
// opens only when OnMenu(true) has returned.
//
// It returns ErrUnavailable when the shell refuses the icon, as when no
// taskbar runs (a service, or Explorer replaced or not started yet).
// ctx bounds the wait for the icon to be added.
//
// With Options.WaitForHost, New tries again while the shell refuses the
// icon, and a ctx that ends during the wait gives an error wrapping both
// ErrUnavailable and ctx.Err().
func New(ctx context.Context, o *Options) (tr *Tray, err error) {
	if o == nil {
		o = &Options{}
	}
	if o.WaitForHost {
		defer func() { err = unavailableAfterWait(ctx, err) }()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api := &winAPI{shared: map[win32.HICON]bool{}}
	st := &shellTray{api: api, o: *o}
	st.setMenu(copyMenu(o.Menu))
	if o.WaitForHost {
		st.restarted = make(chan struct{}, 1)
	}
	w, err := winshell.Start(shellCallback, st.handle)
	if err != nil {
		return nil, ErrUnavailable
	}
	call := func(f func() error) error {
		err := w.Call(ctx, f)
		if errors.Is(err, winshell.ErrClosed) {
			return errWindowGone
		}
		return err
	}
	err = call(func() error {
		st.hwnd, api.hwnd = w.HWND(), w.HWND()
		st.taskbarMsg = winshell.TaskbarCreated()
		return st.add()
	})
	if err != nil && o.WaitForHost && !errors.Is(err, errWindowGone) {
		err = st.waitAdded(ctx, call)
	}
	if err != nil {
		w.Close(st.remove)
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, ErrUnavailable
	}
	return &Tray{w: w, t: st}, nil
}

// Close removes the icon and ends the tray's thread. Called from a
// callback, it returns before the icon is gone.
func (t *Tray) Close() error {
	t.w.Close(t.t.remove)
	return nil
}

// Poll does nothing on Windows, where callbacks run on the tray's own
// thread.
func (*Tray) Poll() {}

// SetTitle changes the title, which is the tooltip while Tooltip is
// empty.
func (t *Tray) SetTitle(title string) {
	t.w.Post(func() { t.t.o.Title = title; t.t.update() })
}

// SetIcon shows an icon resource of the program (a name or "#123" for
// a numeric ID) instead of the image; an unknown name shows the
// program's first icon or the system's application icon, since Windows
// has no icon themes.
func (t *Tray) SetIcon(name string) {
	t.w.Post(func() { t.t.setIcons(func() { t.t.o.Icon, t.t.o.Image = name, nil }) })
}

// SetImage changes the icon to img, scaled to the notification area's
// icon size. template is ignored on Windows.
func (t *Tray) SetImage(img image.Image, template bool) {
	t.w.Post(func() { t.t.setIcons(func() { t.t.o.Image, t.t.o.Template = img, template }) })
}

// SetAttention changes the icon shown in the NeedsAttention state.
//
// Experimental: not seen on a real desktop, and there is no way to say
// whether the picture is a macOS template.
func (t *Tray) SetAttention(name string, img image.Image) {
	t.w.Post(func() { t.t.setIcons(func() { t.t.o.AttentionIcon, t.t.o.AttentionImage = name, img }) })
}

// SetTooltip changes the tooltip (at most 127 UTF-16 units show).
func (t *Tray) SetTooltip(text string) {
	t.w.Post(func() { t.t.o.Tooltip = text; t.t.update() })
}

// SetStatus changes the item's state: Passive hides the icon,
// NeedsAttention shows the attention icon.
//
// Experimental: not seen on a real desktop, and Passive hides the icon
// altogether on Windows and macOS.
func (t *Tray) SetStatus(s Status) {
	t.w.Post(func() { t.t.o.Status = s; t.t.update() })
}

// SetMenu replaces the menu. The items are copied now.
//
// While the menu is open, a menu of the same shape changes it where it
// is; the open menu keeps its width, whatever the new labels need.
// Another one shows the next time (see "An open menu" in the package
// doc).
func (t *Tray) SetMenu(items []*MenuItem) {
	t.t.pending.put(copyMenu(items))
	t.w.Post(t.t.applyPending)
}

// CloseMenu closes the menu if it is open, and else does nothing. It
// may be called from any goroutine and returns at once.
//
// Experimental: new in 0.6.
func (t *Tray) CloseMenu() { t.w.Post(t.t.closeMenu) }

// winAPI is shellAPI on Windows.
type winAPI struct {
	hwnd   win32.HWND
	shared map[win32.HICON]bool // icons that must not be destroyed
	menu   win32.HMENU          // the root menu while popup runs
}

func (*winAPI) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	return win32.Shell_NotifyIcon(msg, nid)
}

func (*winAPI) imageIcon(img image.Image) (win32.HICON, error) {
	return winshell.CreateIcon(img, winshell.SmallIconSize())
}

func (a *winAPI) namedIcon(name string) win32.HICON {
	h, shared := winshell.ResourceIcon(name, winshell.SmallIconSize())
	if shared {
		a.shared[h] = true
	}
	return h
}

func (a *winAPI) destroyIcon(h win32.HICON) {
	if a.shared[h] {
		return
	}
	_ = win32.DestroyIcon(h)
}

func (a *winAPI) popup(menu []shellEntry, x, y int32) uint32 {
	m, err := buildWinMenu(menu)
	if err != nil {
		return 0
	}
	defer win32.DestroyMenu(m)
	a.menu = m
	defer func() { a.menu = 0 }()
	flags := uint32(win32.TPM_RIGHTBUTTON | win32.TPM_RETURNCMD | win32.TPM_NONOTIFY)
	if win32.GetSystemMetrics(win32.SM_MENUDROPALIGNMENT) != 0 {
		flags |= win32.TPM_RIGHTALIGN
	}
	if x == 0 && y == 0 {
		if p, err := win32.GetCursorPos(); err == nil {
			x, y = p.X, p.Y
		}
	}
	// Without the foreground and the WM_NULL afterwards the menu stays
	// open when the user clicks elsewhere (KB135788).
	win32.SetForegroundWindow(a.hwnd)
	id, _ := win32.TrackPopupMenuEx(m, flags, x, y, a.hwnd)
	_ = win32.PostMessage(a.hwnd, win32.WM_NULL, 0, 0)
	return id
}

var (
	menuUser32            = win32.NewDLL("user32.dll")
	procGetSubMenu        = menuUser32.Proc("GetSubMenu")
	procSetMenuItemInfo   = menuUser32.Proc("SetMenuItemInfoW")
	procCheckMenuItem     = menuUser32.Proc("CheckMenuItem")
	procEnableMenuItem    = menuUser32.Proc("EnableMenuItem")
	procEndMenu           = menuUser32.Proc("EndMenu")
	procEnumThreadWindows = menuUser32.Proc("EnumThreadWindows")
	procGetClassName      = menuUser32.Proc("GetClassNameW")

	// repaintProc is EnumThreadWindows' callback. A callback is never
	// freed, so there is one for the process.
	repaintProc = sync.OnceValue(func() uintptr { return syscall.NewCallback(repaintMenu) })
)

const (
	miimID     = 0x0002
	miimString = 0x0040
	miimFType  = 0x0100

	mftRadioCheck = 0x0200

	menuClass = "#32768" // the class of a window that shows a menu
)

// menuItemInfo is MENUITEMINFOW.
type menuItemInfo struct {
	size, mask, ftype, state, id uint32
	subMenu, checked, unchecked  win32.HMENU // the last two are bitmaps
	itemData                     uintptr
	typeData                     *uint16
	cch                          uint32
	bitmap                       uintptr
}

func (a *winAPI) refresh(menu []shellEntry, repaint bool) {
	if a.menu == 0 {
		return
	}
	setWinMenu(a.menu, menu)
	if repaint {
		// The menu's windows are this thread's; nothing repaints them by
		// itself. They keep their size.
		procEnumThreadWindows.Call(uintptr(win32.GetCurrentThreadId()), repaintProc(), 0)
	}
}

func (*winAPI) endMenu() { procEndMenu.Call() }

func repaintMenu(h, _ uintptr) uintptr {
	var name [len(menuClass) + 2]uint16
	n, _, _ := procGetClassName.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	if n != 0 && syscall.UTF16ToString(name[:]) == menuClass {
		_ = win32.InvalidateRect(win32.HWND(h), nil, true)
		_ = win32.UpdateWindow(win32.HWND(h))
	}
	return 1 // the next window
}

// setWinMenu changes the items of m to entries of the same shape, by
// position. It sets no MIIM_STATE, which would drop the highlight.
func setWinMenu(m win32.HMENU, entries []shellEntry) {
	for i, e := range entries {
		if e.flags&win32.MF_SEPARATOR != 0 {
			continue
		}
		pos := uintptr(i)
		label, err := syscall.UTF16PtrFromString(strings.ReplaceAll(e.label, "\x00", ""))
		if err != nil {
			continue
		}
		info := menuItemInfo{mask: miimFType | miimString, typeData: label}
		info.size = uint32(unsafe.Sizeof(info))
		if e.radio {
			info.ftype = mftRadioCheck
		}
		if e.flags&win32.MF_POPUP == 0 {
			info.mask |= miimID
			info.id = e.id
		}
		procSetMenuItemInfo.Call(uintptr(m), pos, 1, uintptr(unsafe.Pointer(&info))) // 1: by position
		check := uintptr(win32.MF_BYPOSITION)
		if e.radio || e.flags&win32.MF_CHECKED != 0 {
			check |= win32.MF_CHECKED
		}
		procCheckMenuItem.Call(uintptr(m), pos, check)
		procEnableMenuItem.Call(uintptr(m), pos, uintptr(win32.MF_BYPOSITION|e.flags&win32.MF_GRAYED))
		if e.flags&win32.MF_POPUP != 0 {
			if sub, _, _ := procGetSubMenu.Call(uintptr(m), pos); sub != 0 {
				setWinMenu(win32.HMENU(sub), e.sub)
			}
		}
	}
}

func buildWinMenu(entries []shellEntry) (win32.HMENU, error) {
	m, err := win32.CreatePopupMenu()
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		id := uintptr(e.id)
		if e.flags&win32.MF_POPUP != 0 {
			sub, err := buildWinMenu(e.sub)
			if err != nil {
				win32.DestroyMenu(m)
				return 0, err
			}
			id = uintptr(sub)
		}
		label := strings.ReplaceAll(e.label, "\x00", "")
		if err := win32.AppendMenu(m, e.flags, id, label); err != nil {
			if e.flags&win32.MF_POPUP != 0 {
				win32.DestroyMenu(win32.HMENU(id))
			}
			win32.DestroyMenu(m)
			return 0, err
		}
		if e.radio {
			_ = win32.CheckMenuRadioItem(m, e.id, e.id, e.id, win32.MF_BYCOMMAND)
		}
	}
	return m, nil
}
