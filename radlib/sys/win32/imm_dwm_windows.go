//go:build windows

package win32

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	procImmGetContext            = imm32.Proc("ImmGetContext")
	procImmReleaseContext        = imm32.Proc("ImmReleaseContext")
	procImmAssociateContextEx    = imm32.Proc("ImmAssociateContextEx")
	procImmGetCompositionStringW = imm32.Proc("ImmGetCompositionStringW")
	procImmSetCompositionWindow  = imm32.Proc("ImmSetCompositionWindow")
	procImmSetCandidateWindow    = imm32.Proc("ImmSetCandidateWindow")
	procImmNotifyIME             = imm32.Proc("ImmNotifyIME")

	procDwmSetWindowAttribute   = dwmapi.Proc("DwmSetWindowAttribute")
	procDwmGetColorizationColor = dwmapi.Proc("DwmGetColorizationColor")
	procDwmFlush                = dwmapi.Proc("DwmFlush")

	procDwmExtendFrameIntoClientArea = dwmapi.Proc("DwmExtendFrameIntoClientArea")
	procDwmEnableBlurBehindWindow    = dwmapi.Proc("DwmEnableBlurBehindWindow")
	procCreateRectRgn                = gdi32.Proc("CreateRectRgn")
)

// ImmGetContext returns the window's input method context; release it
// with ImmReleaseContext.
func ImmGetContext(h HWND) HIMC { r, _, _ := procImmGetContext.Call(uintptr(h)); return HIMC(r) }

// ImmReleaseContext releases a context from ImmGetContext.
func ImmReleaseContext(h HWND, c HIMC) { procImmReleaseContext.Call(uintptr(h), uintptr(c)) }

// ImmAssociateContextEx attaches (IACE_DEFAULT) or detaches (c 0, flags
// 0) the input method for a window.
func ImmAssociateContextEx(h HWND, c HIMC, flags uint32) error {
	return boolErr(procImmAssociateContextEx.Call(uintptr(h), uintptr(c), uintptr(flags)))
}

// ImmCompositionString reads a composition string (GCS_COMPSTR,
// GCS_RESULTSTR).
func ImmCompositionString(c HIMC, index uint32) string {
	n, _, _ := procImmGetCompositionStringW.Call(uintptr(c), uintptr(index), 0, 0)
	if int32(n) < 2 {
		return "" // empty, an error (negative), or less than one unit
	}
	n = min(n, 1<<20) &^ 1
	buf := make([]uint16, n/2)
	// The second call returns the bytes it copied, which can be fewer if
	// the composition changed in between.
	got, _, _ := procImmGetCompositionStringW.Call(uintptr(c), uintptr(index), uintptr(unsafe.Pointer(&buf[0])), n)
	if int32(got) <= 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:min(got, n)/2])
}

// ImmCompositionCursor returns the caret position in the composition
// string, in UTF-16 units (GCS_CURSORPOS).
func ImmCompositionCursor(c HIMC) int {
	r, _, _ := procImmGetCompositionStringW.Call(uintptr(c), GCS_CURSORPOS, 0, 0)
	return int(int32(r))
}

// ImmSetCompositionWindow places the composition window.
func ImmSetCompositionWindow(c HIMC, f *CompositionForm) error {
	return boolErr(procImmSetCompositionWindow.Call(uintptr(c), uintptr(unsafe.Pointer(f))))
}

// ImmSetCandidateWindow places a candidate window.
func ImmSetCandidateWindow(c HIMC, f *CandidateForm) error {
	return boolErr(procImmSetCandidateWindow.Call(uintptr(c), uintptr(unsafe.Pointer(f))))
}

// ImmNotifyIME tells the input method something (NI_COMPOSITIONSTR with
// CPS_CANCEL cancels the composition).
func ImmNotifyIME(c HIMC, action, index, value uint32) error {
	return boolErr(procImmNotifyIME.Call(uintptr(c), uintptr(action), uintptr(index), uintptr(value)))
}

// Input method notifications for ImmNotifyIME.
const (
	NI_COMPOSITIONSTR = 0x0015
	CPS_COMPLETE      = 0x0001
	CPS_CANCEL        = 0x0004
)

// DwmSetWindowAttribute sets a DWM attribute to a 32-bit value
// (DWMWA_USE_IMMERSIVE_DARK_MODE: 1 for a dark title bar).
func DwmSetWindowAttribute(h HWND, attr uint32, value uint32) error {
	return hresultCall(procDwmSetWindowAttribute, uintptr(h), uintptr(attr), uintptr(unsafe.Pointer(&value)), 4)
}

// Margins is MARGINS: how far a window's frame reaches into its client area.
type Margins struct{ Left, Right, Top, Bottom int32 }

// DwmExtendFrameIntoClientArea draws the window's frame, with its backdrop,
// behind the client area too; a margin of -1 means all of it. It shows where
// the client area's pixels are not opaque.
func DwmExtendFrameIntoClientArea(h HWND, m Margins) error {
	return hresultCall(procDwmExtendFrameIntoClientArea, uintptr(h), uintptr(unsafe.Pointer(&m)))
}

// blurBehind is DWM_BLURBEHIND. The header packs it to single bytes, which
// moves no field and only leaves out the padding at the end.
type blurBehind struct {
	flags, enable         uint32
	region                uintptr
	transitionOnMaximized uint32
}

// DwmSetClientAlpha has the desktop take the alpha of the client area's
// pixels, which it ignores otherwise, for premultiplied alpha (on), or not
// (off). It is DwmEnableBlurBehindWindow with a region that holds no pixel:
// outside the region the window's alpha counts, and since Windows 8 that
// function blurs nothing. BitBlt copies the alpha of 32-bit bitmaps; most
// other GDI functions write 0.
func DwmSetClientAlpha(h HWND, on bool) error {
	const dwmBBEnable, dwmBBBlurRegion = 1, 2
	bb := blurBehind{flags: dwmBBEnable}
	if on {
		if err := procCreateRectRgn.Find(); err != nil {
			return err
		}
		m := ^uintptr(0) // -1
		rgn, _, _ := procCreateRectRgn.Call(m, m, 0, 0)
		if rgn == 0 {
			return errors.New("win32: CreateRectRgn failed")
		}
		defer DeleteObject(HGDIOBJ(rgn))
		bb.flags, bb.enable, bb.region = dwmBBEnable|dwmBBBlurRegion, 1, rgn
	}
	return hresultCall(procDwmEnableBlurBehindWindow, uintptr(h), uintptr(unsafe.Pointer(&bb)))
}

// DwmGetColorizationColor returns the window frame colour as 0xAARRGGBB.
func DwmGetColorizationColor() (argb uint32, err error) {
	var opaque int32
	err = hresultCall(procDwmGetColorizationColor, uintptr(unsafe.Pointer(&argb)), uintptr(unsafe.Pointer(&opaque)))
	return argb, err
}

// DwmFlush waits until the compositor has shown the next frame.
func DwmFlush() error { return hresultCall(procDwmFlush) }

// hresultCall calls a function that returns an HRESULT. Like Proc.Call
// it keeps pointer arguments alive and on the heap.
//
//go:uintptrescapes
func hresultCall(p *Proc, args ...uintptr) error {
	if err := p.Find(); err != nil {
		return err
	}
	r, _, _ := p.Call(args...)
	if int32(r) < 0 {
		return HRESULT(int32(r))
	}
	return nil
}
