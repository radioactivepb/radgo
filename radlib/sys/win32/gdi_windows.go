//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

var (
	procCreateDIBSection   = gdi32.Proc("CreateDIBSection")
	procCreateCompatibleDC = gdi32.Proc("CreateCompatibleDC")
	procDeleteDC           = gdi32.Proc("DeleteDC")
	procSelectObject       = gdi32.Proc("SelectObject")
	procDeleteObject       = gdi32.Proc("DeleteObject")
	procBitBlt             = gdi32.Proc("BitBlt")
	procGetPixel           = gdi32.Proc("GetPixel")
	procGetDeviceCaps      = gdi32.Proc("GetDeviceCaps")
	procGdiFlush           = gdi32.Proc("GdiFlush")
	procCreateSolidBrush   = gdi32.Proc("CreateSolidBrush")
)

// CreateDIBSection creates a device-independent bitmap and returns its
// pixels, which stay valid until DeleteObject. For 32 bits per pixel
// with BI_RGB the bytes are B, G, R, X (or premultiplied alpha for
// layered windows); a negative height makes it top-down.
func CreateDIBSection(dc HDC, bi *BitmapInfo, usage uint32) (HBITMAP, []byte, error) {
	var bits unsafe.Pointer
	r, _, err := procCreateDIBSection.Call(uintptr(dc), uintptr(unsafe.Pointer(bi)), uintptr(usage),
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if r == 0 || bits == nil {
		return 0, nil, lastErr(err)
	}
	h := bi.Header.Height
	if h < 0 {
		h = -h
	}
	stride := ((int(bi.Header.Width)*int(bi.Header.BitCount) + 31) / 32) * 4
	return HBITMAP(r), unsafe.Slice((*byte)(bits), stride*int(h)), nil
}

// CreateCompatibleDC creates a memory device context like dc (0: the
// screen).
func CreateCompatibleDC(dc HDC) (HDC, error) {
	r, _, err := procCreateCompatibleDC.Call(uintptr(dc))
	if r == 0 {
		return 0, lastErr(err)
	}
	return HDC(r), nil
}

// DeleteDC deletes a memory device context.
func DeleteDC(dc HDC) error { return boolErr(procDeleteDC.Call(uintptr(dc))) }

// SelectObject selects a GDI object into dc and returns the one it
// replaced.
func SelectObject(dc HDC, obj HGDIOBJ) HGDIOBJ {
	r, _, _ := procSelectObject.Call(uintptr(dc), uintptr(obj))
	return HGDIOBJ(r)
}

// DeleteObject deletes a GDI object (bitmap, brush, ...).
func DeleteObject(obj HGDIOBJ) error { return boolErr(procDeleteObject.Call(uintptr(obj))) }

// GetPixel returns the colour (a COLORREF) of a pixel. It reports false for
// a pixel outside of the clipping region.
func GetPixel(dc HDC, x, y int32) (uint32, bool) {
	r, _, _ := procGetPixel.Call(uintptr(dc), uintptr(x), uintptr(y))
	return uint32(r), uint32(r) != 0xffffffff
}

// BitBlt copies pixels between device contexts (rop SRCCOPY).
func BitBlt(dst HDC, x, y, w, h int32, src HDC, sx, sy int32, rop uint32) error {
	return boolErr(procBitBlt.Call(uintptr(dst), uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		uintptr(src), uintptr(sx), uintptr(sy), uintptr(rop)))
}

// GetDeviceCaps returns a device capability (HORZRES, VREFRESH, ...).
func GetDeviceCaps(dc HDC, index int32) int32 {
	r, _, _ := procGetDeviceCaps.Call(uintptr(dc), uintptr(index))
	return int32(r)
}

// GdiFlush finishes pending GDI drawing, before touching DIB pixels.
func GdiFlush() { procGdiFlush.Call() }

// CreateSolidBrush creates a brush of one colour (RGB).
func CreateSolidBrush(color uint32) (HBRUSH, error) {
	r, _, err := procCreateSolidBrush.Call(uintptr(color))
	if r == 0 {
		return 0, lastErr(err)
	}
	return HBRUSH(r), nil
}

var _ = syscall.Errno(0)
