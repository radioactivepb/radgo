//go:build windows

package window

import (
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const (
	spiGetFontSmoothing            = 0x004A
	spiGetFontSmoothingType        = 0x200A
	spiGetFontSmoothingOrientation = 0x2012
)

// updateSubpixel reads the answer of Window.Subpixel again and asks for a
// redraw when it has changed. It runs on the UI thread: for a new monitor,
// a changed display mode and WM_SETTINGCHANGE.
func (ww *winWindow) updateSubpixel() {
	if ww.destroyed {
		return
	}
	var on int32 // a BOOL
	var kind, orientation uint32
	_ = win32.SystemParametersInfo(spiGetFontSmoothing, 0, unsafe.Pointer(&on), 0)
	_ = win32.SystemParametersInfo(spiGetFontSmoothingType, 0, unsafe.Pointer(&kind), 0)
	_ = win32.SystemParametersInfo(spiGetFontSmoothingOrientation, 0, unsafe.Pointer(&orientation), 0)
	rotation := monitorRotation(win32.MonitorFromWindow(ww.hwnd, win32.MONITOR_DEFAULTTONEAREST))
	s := winSubpixel(on != 0, kind, orientation, rotation)
	if old := Subpixel(ww.subpix.Swap(uint32(s))); old != s && old != SubpixelUnknown {
		ww.w.frameReady = true
	}
}

// subpixel is called on the app's goroutine, once per frame, so it only
// goes to the UI thread before the first answer is there.
func (h winWin) subpixel() Subpixel {
	if s := Subpixel(h.ww.subpix.Load()); s != SubpixelUnknown {
		return s
	}
	h.call(h.ww.updateSubpixel)
	return Subpixel(h.ww.subpix.Load())
}

// monitorRotation returns the DMDO_* value by which m is turned.
func monitorRotation(m win32.HMONITOR) uint32 {
	mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
	if r, _, _ := procGetMonitorInfoW.Call(uintptr(m), uintptr(unsafe.Pointer(&mi))); r == 0 {
		return dmdoDefault
	}
	dm, ok := displayMode(&mi.Device[0])
	if !ok {
		return dmdoDefault
	}
	return *(*uint32)(unsafe.Pointer(&dm[devModeRotation]))
}
