package win32

import "unsafe"

// Handle types. They are distinct types so a device context cannot be
// passed where a window is wanted; zero is the null handle.
type (
	Handle    uintptr // HANDLE: events, global memory, other kernel objects
	HWND      uintptr // window
	HINSTANCE uintptr // module (HMODULE)
	HDC       uintptr // device context
	HGDIOBJ   uintptr // any GDI object
	HBITMAP   uintptr // bitmap (an HGDIOBJ)
	HBRUSH    uintptr // brush (an HGDIOBJ)
	HICON     uintptr // icon
	HCURSOR   uintptr // cursor
	HMENU     uintptr // menu
	HMONITOR  uintptr // display monitor
	HIMC      uintptr // input method context
	HKEY      uintptr // registry key
)

// Point is POINT.
type Point struct{ X, Y int32 }

// Size is SIZE.
type Size struct{ CX, CY int32 }

// Rect is RECT. Right and Bottom are exclusive.
type Rect struct{ Left, Top, Right, Bottom int32 }

// Width returns Right-Left.
func (r Rect) Width() int32 { return r.Right - r.Left }

// Height returns Bottom-Top.
func (r Rect) Height() int32 { return r.Bottom - r.Top }

// Msg is MSG.
type Msg struct {
	Hwnd    HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32 // milliseconds since the system started (GetTickCount)
	Pt      Point  // cursor position in screen coordinates
}

// WndClassEx is WNDCLASSEXW. RegisterClassEx sets Size.
type WndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr // from NewWndProc
	ClsExtra   int32
	WndExtra   int32
	Instance   HINSTANCE
	Icon       HICON
	Cursor     HCURSOR
	Background HBRUSH
	MenuName   *uint16
	ClassName  *uint16
	IconSm     HICON
}

// BitmapInfoHeader is BITMAPINFOHEADER.
type BitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32 // negative for a top-down bitmap
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// BitmapInfo is BITMAPINFO with one colour table entry.
type BitmapInfo struct {
	Header BitmapInfoHeader
	Colors [1]uint32 // RGBQUAD
}

// MinMaxInfo is MINMAXINFO, which WM_GETMINMAXINFO's lParam points to.
// Sizes are of the whole window, frame included, in pixels.
type MinMaxInfo struct {
	Reserved     Point
	MaxSize      Point
	MaxPosition  Point
	MinTrackSize Point
	MaxTrackSize Point
}

// TrackMouseEvent is TRACKMOUSEEVENT. TrackMouseEventFor sets Size.
type TrackMouseEvent struct {
	Size      uint32
	Flags     uint32
	Track     HWND
	HoverTime uint32
}

// FlashWInfo is FLASHWINFO. FlashWindowEx sets Size.
type FlashWInfo struct {
	Size    uint32
	Window  HWND
	Flags   uint32
	Count   uint32
	Timeout uint32
}

// WindowPlacement is WINDOWPLACEMENT. Get/SetWindowPlacement set Length.
type WindowPlacement struct {
	Length      uint32
	Flags       uint32
	ShowCmd     uint32
	MinPosition Point
	MaxPosition Point
	NormalPos   Rect
}

// MonitorInfo is MONITORINFO. GetMonitorInfo sets Size.
type MonitorInfo struct {
	Size    uint32
	Monitor Rect // the whole monitor, in virtual-screen coordinates
	Work    Rect // without the task bar and docked app bars
	Flags   uint32
}

// PaintStruct is PAINTSTRUCT.
type PaintStruct struct {
	Hdc        HDC
	Erase      int32
	Paint      Rect
	Restore    int32
	IncUpdate  int32
	RGBReserve [32]byte
}

// BlendFunction is BLENDFUNCTION, for UpdateLayeredWindow.
type BlendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

// CompositionForm is COMPOSITIONFORM (ImmSetCompositionWindow).
type CompositionForm struct {
	Style      uint32
	CurrentPos Point
	Area       Rect
}

// CandidateForm is CANDIDATEFORM (ImmSetCandidateWindow).
type CandidateForm struct {
	Index      uint32
	Style      uint32
	CurrentPos Point
	Area       Rect
}

// OpenFileName is OPENFILENAMEW. GetOpenFileName and GetSaveFileName set
// StructSize.
type OpenFileName struct {
	StructSize    uint32
	Owner         HWND
	Instance      HINSTANCE
	Filter        *uint16 // pairs of NUL-terminated strings, ending with an extra NUL
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32 // 1-based
	File          *uint16
	MaxFile       uint32 // in UTF-16 units
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	Reserved      uintptr
	Reserved2     uint32
	FlagsEx       uint32
}

// BrowseInfo is BROWSEINFOW (SHBrowseForFolder).
type BrowseInfo struct {
	Owner       HWND
	Root        uintptr // PCIDLIST_ABSOLUTE
	DisplayName *uint16 // at least MAX_PATH units
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

// Struct sizes the functions pass to Windows.
var (
	sizeofWndClassEx      = uint32(unsafe.Sizeof(WndClassEx{}))
	sizeofTrackMouseEvent = uint32(unsafe.Sizeof(TrackMouseEvent{}))
	sizeofWindowPlacement = uint32(unsafe.Sizeof(WindowPlacement{}))
	sizeofFlashWInfo      = uint32(unsafe.Sizeof(FlashWInfo{}))
	sizeofMonitorInfo     = uint32(unsafe.Sizeof(MonitorInfo{}))
	sizeofOpenFileName    = uint32(unsafe.Sizeof(OpenFileName{}))
)

// LOWORD returns the low 16 bits of v.
func LOWORD(v uintptr) uint16 { return uint16(v) }

// HIWORD returns bits 16 to 31 of v.
func HIWORD(v uintptr) uint16 { return uint16(v >> 16) }

// XLParam returns the signed x coordinate packed in a mouse message's
// lParam (GET_X_LPARAM).
func XLParam(lp uintptr) int32 { return int32(int16(uint16(lp))) }

// YLParam returns the signed y coordinate packed in a mouse message's
// lParam (GET_Y_LPARAM).
func YLParam(lp uintptr) int32 { return int32(int16(uint16(lp >> 16))) }

// WheelDelta returns the signed wheel rotation in a WM_MOUSEWHEEL or
// WM_MOUSEHWHEEL wParam (GET_WHEEL_DELTA_WPARAM); 120 is one notch.
func WheelDelta(wp uintptr) int16 { return int16(uint16(wp >> 16)) }

// MakeIntResource returns the pseudo-pointer MAKEINTRESOURCE(id), as
// LoadCursor takes for system cursors.
func MakeIntResource(id uint16) uintptr { return uintptr(id) }

// RGB returns a COLORREF.
func RGB(r, g, b byte) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

// HRESULT is a COM-style result code; negative values are failures.
type HRESULT int32

// Error returns the code in hexadecimal, as Windows documents them.
func (h HRESULT) Error() string {
	const hex = "0123456789ABCDEF"
	u := uint32(h)
	b := []byte("win32: HRESULT 0x00000000")
	for i := 0; i < 8; i++ {
		b[len(b)-1-i] = hex[u&0xF]
		u >>= 4
	}
	return string(b)
}

// Failed reports whether h is a failure code.
func (h HRESULT) Failed() bool { return h < 0 }

// FromLParam reads a message's lParam as a pointer to T, for messages
// whose lParam points at a structure Windows owns (WM_GETMINMAXINFO's
// MinMaxInfo, WM_DPICHANGED's Rect). It is valid only while the message
// is being handled.
func FromLParam[T any](lp uintptr) *T { return (*T)(*(*unsafe.Pointer)(unsafe.Pointer(&lp))) }
