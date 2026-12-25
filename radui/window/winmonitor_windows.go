//go:build windows

package window

import (
	"image"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Window size, icon and the monitor list on Windows.
//
// SetSize is SetWindowPos with the frame worked out for the window's DPI
// (AdjustWindowRectExForDpi); a maximized or fullscreen window keeps its
// size. The icon is a pair of HICONs made with CreateIconIndirect from
// 32-bit DIBs (straight alpha), the image nearest the system's small and
// big icon sizes at the window's DPI, sent with WM_SETICON; the window
// class icon (resource 1, or the system's) comes back with no images.
// Monitors come from EnumDisplayMonitors and GetMonitorInfoW
// (MONITORINFOEXW: the device name, such as \\.\DISPLAY1, which names the
// monitor when EnumDisplayDevicesW knows no model), their name from
// EnumDisplayDevicesW on that device (the monitor's DeviceString), their scale
// from GetDpiForMonitor and refresh rate from EnumDisplaySettingsW. A
// WM_DISPLAYCHANGE or WM_DPICHANGED that changes the list sends a
// MonitorEvent; a window whose MonitorFromWindow changes after a move
// or resize sends one with the window.

// These are not in radlib's sys/win32; user32, gdi32 and shcore load
// from System32.
var (
	user32w                    = win32.NewDLL("user32.dll")
	procEnumDisplayMonitors    = user32w.Proc("EnumDisplayMonitors")
	procGetMonitorInfoW        = user32w.Proc("GetMonitorInfoW")
	procEnumDisplaySettingsW   = user32w.Proc("EnumDisplaySettingsW")
	procEnumDisplayDevicesW    = user32w.Proc("EnumDisplayDevicesW")
	procCreateIconIndirect     = user32w.Proc("CreateIconIndirect")
	procDestroyIcon            = user32w.Proc("DestroyIcon")
	procGetSystemMetricsForDpi = user32w.Proc("GetSystemMetricsForDpi")
	procCreateBitmap           = win32.NewDLL("gdi32.dll").Proc("CreateBitmap")
	procGetDpiForMonitor       = win32.NewDLL("shcore.dll").Proc("GetDpiForMonitor")
)

const (
	wmSetIcon         = 0x0080
	wmDisplayChange   = 0x007E
	iconSmall         = 0
	iconBig           = 1
	smCXIcon          = 11
	smCXSmIcon        = 49
	monitorPrimary    = 1
	enumCurrentConfig = 0xFFFFFFFF // ENUM_CURRENT_SETTINGS
	devModeSize       = 220        // sizeof(DEVMODEW)
	devModeRotation   = 84         // offsetof(DEVMODEW, dmDisplayOrientation)
	devModeFreq       = 184        // offsetof(DEVMODEW, dmDisplayFrequency)
)

const (
	eddGetDeviceInterfaceName = 1 // EDD_GET_DEVICE_INTERFACE_NAME
	displayDeviceActive       = 1 // DISPLAY_DEVICE_ACTIVE
)

// displayDevice is DISPLAY_DEVICEW.
type displayDevice struct {
	Size         uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

// monitorModelName returns the friendly name of the monitor attached to
// the adapter device (such as "\\.\DISPLAY1"): the DeviceString of its
// first active monitor, for example "Generic PnP Monitor" or the model
// from the EDID. It returns "" if Windows gives none.
func monitorModelName(adapter *uint16) string {
	for i := uint32(0); i < 8; i++ { // an adapter has few monitors
		d := displayDevice{Size: uint32(unsafe.Sizeof(displayDevice{}))}
		if r, _, _ := procEnumDisplayDevicesW.Call(uintptr(unsafe.Pointer(adapter)), uintptr(i), uintptr(unsafe.Pointer(&d)), eddGetDeviceInterfaceName); r == 0 {
			return ""
		}
		if d.StateFlags&displayDeviceActive != 0 {
			return syscall.UTF16ToString(d.DeviceString[:])
		}
	}
	return ""
}

// monitorInfoEx is MONITORINFOEXW.
type monitorInfoEx struct {
	Size    uint32
	Monitor win32.Rect
	Work    win32.Rect
	Flags   uint32
	Device  [32]uint16
}

// iconInfo is ICONINFO.
type iconInfo struct {
	Icon     int32 // TRUE for an icon
	XHotspot uint32
	YHotspot uint32
	Mask     win32.HBITMAP
	Color    win32.HBITMAP
}

// enumMonitors collects the HMONITORs of EnumDisplayMonitors. The
// callback is made once for the process (callbacks are never freed);
// the lock covers its slice.
var (
	enumOnce sync.Once
	enumCB   uintptr
	enumMu   sync.Mutex
	enumList []win32.HMONITOR
)

func enumMonitors() []win32.HMONITOR {
	enumOnce.Do(func() {
		enumCB = syscall.NewCallback(func(m win32.HMONITOR, dc win32.HDC, r *win32.Rect, lp uintptr) uintptr {
			enumList = append(enumList, m)
			return 1
		})
	})
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	procEnumDisplayMonitors.Call(0, 0, enumCB, 0)
	return slices.Clone(enumList)
}

// describeMonitor makes a Monitor of m; ok is false if Windows no longer
// knows it.
func describeMonitor(m win32.HMONITOR) (Monitor, bool) {
	mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
	if r, _, _ := procGetMonitorInfoW.Call(uintptr(m), uintptr(unsafe.Pointer(&mi))); r == 0 {
		return Monitor{}, false
	}
	s := 1.0
	var dx, dy uint32
	if r, _, _ := procGetDpiForMonitor.Call(uintptr(m), 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
		s = float64(dx) / 96
	}
	rect := func(r win32.Rect) gfx.Rect {
		return gfx.Rect{X: float64(r.Left) / s, Y: float64(r.Top) / s, W: float64(r.Width()) / s, H: float64(r.Height()) / s}
	}
	name := monitorModelName(&mi.Device[0])
	if name == "" { // fall back to the GDI device name
		name = syscall.UTF16ToString(mi.Device[:])
	}
	mon := Monitor{
		Name:     name,
		Bounds:   rect(mi.Monitor),
		WorkArea: rect(mi.Work),
		Scale:    s,
		Primary:  mi.Flags&monitorPrimary != 0,
	}
	if dm, ok := displayMode(&mi.Device[0]); ok {
		if hz := *(*uint32)(unsafe.Pointer(&dm[devModeFreq])); hz > 1 { // 0 and 1 mean the hardware default
			mon.RefreshHz = float64(hz)
		}
	}
	return mon, true
}

// displayMode returns the DEVMODEW of the current mode of a display device.
func displayMode(device *uint16) (dm *[devModeSize]byte, ok bool) {
	dm = new([devModeSize]byte)
	*(*uint16)(unsafe.Pointer(&dm[68])) = devModeSize // dmSize
	r, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(device)), enumCurrentConfig, uintptr(unsafe.Pointer(dm)))
	return dm, r != 0
}

func (b *winBackend) monitorList() []Monitor {
	var ms []Monitor
	for _, h := range enumMonitors() {
		if m, ok := describeMonitor(h); ok {
			ms = append(ms, m)
		}
	}
	return ms
}

// checkMonitors sends a MonitorEvent when the list changed.
func (b *winBackend) checkMonitors() {
	ms := b.monitorList()
	if !slices.Equal(ms, b.lastMons) {
		b.lastMons = ms
		b.app.push(MonitorEvent{})
	}
}

func (ww *winWindow) monitor() (Monitor, bool) {
	return describeMonitor(win32.MonitorFromWindow(ww.hwnd, win32.MONITOR_DEFAULTTONEAREST))
}

// checkMonitor sends a MonitorEvent when the window is on another
// monitor than before.
func (ww *winWindow) checkMonitor() {
	if ww.destroyed {
		return
	}
	m := win32.MonitorFromWindow(ww.hwnd, win32.MONITOR_DEFAULTTONEAREST)
	if m != ww.hmon {
		first := ww.hmon == 0
		ww.hmon = m
		ww.updateSubpixel()
		ww.refreshRate()
		if !first {
			ww.b.app.push(MonitorEvent{ww.w})
		}
	}
}

// frameSize is the window size, frame included, for a content size.
func (ww *winWindow) frameSize(cw, ch int) (int32, int32) {
	s := ww.w.scale
	r := win32.Rect{Right: int32(scaled(cw, s)), Bottom: int32(scaled(ch, s))}
	ww.adjustRect(&r, uint32(s*96))
	return r.Width(), r.Height()
}

func (ww *winWindow) setSize(width, height int) error {
	if ww.fullscreen || win32.IsZoomed(ww.hwnd) {
		return nil
	}
	fw, fh := ww.frameSize(width, height)
	err := win32.SetWindowPos(ww.hwnd, 0, 0, 0, fw, fh, win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	ww.sync()
	return err
}

func (ww *winWindow) setSizeLimits(minW, minH, maxW, maxH int) error {
	ww.opts.MinWidth, ww.opts.MinHeight, ww.opts.MaxWidth, ww.opts.MaxHeight = minW, minH, maxW, maxH
	return nil // WM_GETMINMAXINFO reads them at the next resize
}

func (ww *winWindow) setIcon(icons []*image.NRGBA) error {
	var small, big win32.HICON
	if len(icons) > 0 {
		dpi := uintptr(ww.w.scale*96 + 0.5)
		metric := func(i uintptr, def int) int {
			if r, _, _ := procGetSystemMetricsForDpi.Call(i, dpi); r != 0 {
				return int(r)
			}
			return def
		}
		var err error
		if big, err = makeIcon(nearestIcon(icons, metric(smCXIcon, 32))); err != nil {
			return err
		}
		if small, err = makeIcon(nearestIcon(icons, metric(smCXSmIcon, 16))); err != nil {
			procDestroyIcon.Call(uintptr(big))
			return err
		}
	}
	win32.SendMessage(ww.hwnd, wmSetIcon, iconSmall, uintptr(small))
	win32.SendMessage(ww.hwnd, wmSetIcon, iconBig, uintptr(big))
	ww.freeIcons()
	ww.icons = [2]win32.HICON{small, big}
	return nil
}

// freeIcons destroys the icons set last (after the window stopped
// using them).
func (ww *winWindow) freeIcons() {
	for _, h := range ww.icons {
		if h != 0 {
			procDestroyIcon.Call(uintptr(h))
		}
	}
	ww.icons = [2]win32.HICON{}
}

// nearestIcon picks the smallest image at least size pixels wide, or the
// largest. icons is sorted largest first.
func nearestIcon(icons []*image.NRGBA, size int) *image.NRGBA {
	best := icons[0]
	for _, im := range icons {
		if im.Rect.Dx() >= size {
			best = im
		}
	}
	return best
}

// makeIcon makes an HICON from a 32-bit top-down DIB with straight alpha
// and an all-zero mask.
func makeIcon(im *image.NRGBA) (win32.HICON, error) { return makeIconInfo(im, true, image.Point{}) }

// makeIconInfo is makeIcon for an icon (icon true) or a cursor with its
// hot spot at hot.
func makeIconInfo(im *image.NRGBA, icon bool, hot image.Point) (win32.HICON, error) {
	w, h := im.Rect.Dx(), im.Rect.Dy()
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32, Compression: win32.BI_RGB,
	}}
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	color, bits, err := win32.CreateDIBSection(0, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return 0, err
	}
	defer win32.DeleteObject(win32.HGDIOBJ(color))
	for y := range h {
		src := im.Pix[y*im.Stride:][:4*w]
		dst := bits[y*4*w:][:4*w]
		for x := 0; x < 4*w; x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], src[x+3]
		}
	}
	mask, _, err := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if mask == 0 {
		return 0, err
	}
	defer win32.DeleteObject(win32.HGDIOBJ(mask))
	ii := iconInfo{Icon: 1, Mask: win32.HBITMAP(mask), Color: color}
	if !icon {
		ii.Icon, ii.XHotspot, ii.YHotspot = 0, uint32(hot.X), uint32(hot.Y)
	}
	r, _, err := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if r == 0 {
		return 0, err
	}
	return win32.HICON(r), nil
}
