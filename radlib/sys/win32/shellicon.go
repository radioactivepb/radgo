package win32

import "unsafe"

// GUID is a Windows GUID (CLSIDs, IIDs, NOTIFYICONDATAW.guidItem).
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// NotifyIconData is NOTIFYICONDATAW in its Vista and later layout, for
// Shell_NotifyIcon. Shell_NotifyIcon sets Size. Tip, Info and InfoTitle
// are NUL-terminated UTF-16; SetTip, SetInfo and SetInfoTitle fill them.
type NotifyIconData struct {
	Size            uint32
	Wnd             HWND
	ID              uint32
	Flags           uint32 // NIF_*
	CallbackMessage uint32
	Icon            HICON
	Tip             [128]uint16
	State           uint32 // NIS_*
	StateMask       uint32
	Info            [256]uint16
	// TimeoutOrVersion is the union of uTimeout (ignored since Vista)
	// and uVersion (NOTIFYICON_VERSION_4 with NIM_SETVERSION).
	TimeoutOrVersion uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32 // NIIF_*
	GUIDItem         GUID
	BalloonIcon      HICON
}

// SetTip copies s into Tip, cut to fit (see PutUTF16).
func (n *NotifyIconData) SetTip(s string) { PutUTF16(n.Tip[:], s) }

// SetInfo copies s into Info, cut to fit (see PutUTF16).
func (n *NotifyIconData) SetInfo(s string) { PutUTF16(n.Info[:], s) }

// SetInfoTitle copies s into InfoTitle, cut to fit (see PutUTF16).
func (n *NotifyIconData) SetInfoTitle(s string) { PutUTF16(n.InfoTitle[:], s) }

// PutUTF16 writes s into dst as NUL-terminated UTF-16 and clears the rest
// of dst. It stops at a NUL in s, and when s does not fit it is cut at
// the last whole character that leaves room for the NUL (a surrogate pair
// is never split). It reports whether all of s fitted. An empty dst is
// left alone.
func PutUTF16(dst []uint16, s string) bool {
	if len(dst) == 0 {
		return s == ""
	}
	n, all := 0, true
	for _, r := range s {
		if r == 0 {
			all = false
			break
		}
		var u [2]uint16
		k := 1
		if r >= 0x10000 { // ranging over a string never yields a lone surrogate
			r -= 0x10000
			u[0], u[1], k = uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)), 2
		} else {
			u[0] = uint16(r)
		}
		if n+k > len(dst)-1 {
			all = false
			break
		}
		copy(dst[n:], u[:k])
		n += k
	}
	clear(dst[n:])
	return all
}

// IconInfo is ICONINFO, for CreateIconIndirect.
type IconInfo struct {
	Icon     int32 // TRUE for an icon, FALSE for a cursor
	XHotspot uint32
	YHotspot uint32
	Mask     HBITMAP
	Color    HBITMAP
}

var sizeofNotifyIconData = uint32(unsafe.Sizeof(NotifyIconData{}))

// Shell_NotifyIcon messages (NIM_*).
const (
	NIM_ADD        = 0x0
	NIM_MODIFY     = 0x1
	NIM_DELETE     = 0x2
	NIM_SETFOCUS   = 0x3
	NIM_SETVERSION = 0x4
)

// NotifyIconData.Flags (NIF_*).
const (
	NIF_MESSAGE  = 0x01
	NIF_ICON     = 0x02
	NIF_TIP      = 0x04
	NIF_STATE    = 0x08
	NIF_INFO     = 0x10
	NIF_GUID     = 0x20
	NIF_REALTIME = 0x40
	NIF_SHOWTIP  = 0x80
)

// NotifyIconData.State and StateMask (NIS_*).
const (
	NIS_HIDDEN     = 0x1
	NIS_SHAREDICON = 0x2
)

// NotifyIconData.InfoFlags (NIIF_*), the balloon's icon and options.
const (
	NIIF_NONE               = 0x00
	NIIF_INFO               = 0x01
	NIIF_WARNING            = 0x02
	NIIF_ERROR              = 0x03
	NIIF_USER               = 0x04 // BalloonIcon (or Icon) is the balloon's picture
	NIIF_NOSOUND            = 0x10
	NIIF_LARGE_ICON         = 0x20
	NIIF_RESPECT_QUIET_TIME = 0x80
)

// NOTIFYICON_VERSION_4 is the NotifyIconData version (NIM_SETVERSION)
// whose callback message carries the event in LOWORD(lParam), the icon ID
// in HIWORD(lParam) and the anchor point in wParam.
const NOTIFYICON_VERSION_4 = 4

// Notification icon callback events (NIN_*), in LOWORD(lParam) of the
// callback message. Mouse events arrive as WM_* messages, a right click
// or the menu key as WM_CONTEXTMENU.
const (
	NIN_SELECT           = WM_USER + 0
	NIN_KEYSELECT        = WM_USER + 1
	NIN_BALLOONSHOW      = WM_USER + 2
	NIN_BALLOONHIDE      = WM_USER + 3
	NIN_BALLOONTIMEOUT   = WM_USER + 4
	NIN_BALLOONUSERCLICK = WM_USER + 5
	NIN_POPUPOPEN        = WM_USER + 6
	NIN_POPUPCLOSE       = WM_USER + 7
)

// Menu messages.
const (
	WM_CONTEXTMENU = 0x007B
	WM_COMMAND     = 0x0111
)

// Menu item flags for AppendMenu (MF_*).
const (
	MF_STRING     = 0x0000
	MF_BYCOMMAND  = 0x0000
	MF_GRAYED     = 0x0001
	MF_DISABLED   = 0x0002
	MF_CHECKED    = 0x0008
	MF_POPUP      = 0x0010
	MF_BYPOSITION = 0x0400
	MF_SEPARATOR  = 0x0800
)

// TrackPopupMenuEx flags (TPM_*).
const (
	TPM_LEFTALIGN    = 0x0000
	TPM_RIGHTBUTTON  = 0x0002
	TPM_CENTERALIGN  = 0x0004
	TPM_RIGHTALIGN   = 0x0008
	TPM_TOPALIGN     = 0x0000
	TPM_VCENTERALIGN = 0x0010
	TPM_BOTTOMALIGN  = 0x0020
	TPM_NONOTIFY     = 0x0080
	TPM_RETURNCMD    = 0x0100
)

// GetSystemMetrics indexes (SM_*).
const (
	SM_CXICON            = 11
	SM_CYICON            = 12
	SM_MENUDROPALIGNMENT = 40
	SM_CXSMICON          = 49
	SM_CYSMICON          = 50
)

// LoadImage types and flags.
const (
	IMAGE_BITMAP = 0
	IMAGE_ICON   = 1
	IMAGE_CURSOR = 2

	LR_DEFAULTCOLOR = 0x0000
	LR_LOADFROMFILE = 0x0010
	LR_DEFAULTSIZE  = 0x0040
	LR_SHARED       = 0x8000
)

// ChangeWindowMessageFilterEx actions.
const (
	MSGFLT_RESET    = 0
	MSGFLT_ALLOW    = 1
	MSGFLT_DISALLOW = 2
)
