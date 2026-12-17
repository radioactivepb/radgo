//go:build windows

package tray

import (
	"context"
	"image"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/internal/winshell"
	"git.radon.win/radon/radlib-go/v2/sys/win32"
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
// and the setters hand their change to it and return at once.
//
// It returns ErrUnavailable when the shell refuses the icon, as when no
// taskbar runs (a service, or Explorer replaced or not started yet).
// ctx bounds the wait for the icon to be added.
func New(ctx context.Context, o *Options) (*Tray, error) {
	if o == nil {
		o = &Options{}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api := &winAPI{shared: map[win32.HICON]bool{}}
	st := &shellTray{api: api, o: *o}
	st.setMenu(copyMenu(o.Menu))
	w, err := winshell.Start(st.handle)
	if err != nil {
		return nil, ErrUnavailable
	}
	err = w.Call(ctx, func() error {
		st.hwnd, api.hwnd = w.HWND(), w.HWND()
		st.taskbarMsg = winshell.TaskbarCreated()
		return st.add()
	})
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
func (t *Tray) SetAttention(name string, img image.Image) {
	t.w.Post(func() { t.t.setIcons(func() { t.t.o.AttentionIcon, t.t.o.AttentionImage = name, img }) })
}

// SetTooltip changes the tooltip (at most 127 UTF-16 units show).
func (t *Tray) SetTooltip(text string) {
	t.w.Post(func() { t.t.o.Tooltip = text; t.t.update() })
}

// SetStatus changes the item's state: Passive hides the icon,
// NeedsAttention shows the attention icon.
func (t *Tray) SetStatus(s Status) {
	t.w.Post(func() { t.t.o.Status = s; t.t.update() })
}

// SetMenu replaces the menu. The items are copied now.
func (t *Tray) SetMenu(items []*MenuItem) {
	c := copyMenu(items)
	t.w.Post(func() { t.t.setMenu(c) })
}

// winAPI is shellAPI on Windows.
type winAPI struct {
	hwnd   win32.HWND
	shared map[win32.HICON]bool // icons that must not be destroyed
}

func (*winAPI) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	return win32.Shell_NotifyIcon(msg, nid)
}

func (*winAPI) imageIcon(img image.Image) (win32.HICON, error) {
	return winshell.CreateIcon(img, winshell.SmallIconSize())
}

func (a *winAPI) namedIcon(name string) win32.HICON {
	size := int32(winshell.SmallIconSize())
	inst := win32.GetModuleHandle()
	load := func(id uint16, name string) win32.HICON {
		res, p := win32.MakeIntResource(id), (*uint16)(nil)
		if name != "" {
			p = win32.UTF16Ptr(name)
			res = uintptr(unsafe.Pointer(p))
		}
		h, err := win32.LoadImage(inst, res, win32.IMAGE_ICON, size, size, 0)
		runtime.KeepAlive(p)
		if err != nil {
			return 0
		}
		return win32.HICON(h)
	}
	if n, ok := strings.CutPrefix(name, "#"); ok {
		if id, err := strconv.ParseUint(n, 10, 16); err == nil && id > 0 {
			if h := load(uint16(id), ""); h != 0 {
				return h
			}
		}
	} else if name != "" && !strings.ContainsRune(name, 0) {
		if h := load(0, name); h != 0 {
			return h
		}
	}
	// The program's own icon, under the ID or name resource tools
	// usually give the main icon group.
	if h := load(1, ""); h != 0 {
		return h
	}
	if h := load(0, "APP"); h != 0 {
		return h
	}
	h, err := win32.LoadIcon(0, win32.MakeIntResource(win32.IDI_APPLICATION))
	if err != nil {
		return 0
	}
	a.shared[h] = true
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
