//go:build windows

package screenshot

import (
	"context"
	"fmt"
	"image"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32                           = win32.NewDLL("user32.dll")
	procIsWindow                     = user32.Proc("IsWindow")
	procPrintWindow                  = user32.Proc("PrintWindow")
	procEnumDisplayMonitors          = user32.Proc("EnumDisplayMonitors")
	procGetMonitorInfoW              = user32.Proc("GetMonitorInfoW")
	procSetThreadDpiAwarenessContext = user32.Proc("SetThreadDpiAwarenessContext")
	procGetDpiForMonitor             = win32.NewDLL("shcore.dll").Proc("GetDpiForMonitor")
	procDwmGetWindowAttribute        = win32.NewDLL("dwmapi.dll").Proc("DwmGetWindowAttribute")
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	captureBlt          = 0x40000000 // CAPTUREBLT: include layered windows
	pwRenderFullContent = 2          // PW_RENDERFULLCONTENT (Windows 8.1)
	dwmwaExtendedFrame  = 9          // DWMWA_EXTENDED_FRAME_BOUNDS
	monitorInfoPrimary  = 1          // MONITORINFOF_PRIMARY

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 as a handle value.
	dpiPerMonitorV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
)

// winStripBytes bounds the DIB section one BitBlt fills.
const winStripBytes = 16 << 20

// onThread runs f locked to its OS thread with per monitor DPI
// awareness for the thread, so GDI works in physical pixels, and puts
// the thread's old awareness back afterwards. The process's awareness
// is left alone.
func onThread(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procSetThreadDpiAwarenessContext.Find() == nil { // Windows 10 1607
		if old, _, _ := procSetThreadDpiAwarenessContext.Call(dpiPerMonitorV2); old != 0 {
			defer procSetThreadDpiAwarenessContext.Call(old)
		}
	}
	return f()
}

func virtualScreen() image.Rectangle {
	x, y := int(win32.GetSystemMetrics(smXVirtualScreen)), int(win32.GetSystemMetrics(smYVirtualScreen))
	w, h := int(win32.GetSystemMetrics(smCXVirtualScreen)), int(win32.GetSystemMetrics(smCYVirtualScreen))
	return image.Rect(x, y, x+w, y+h)
}

func screen(ctx context.Context, o *Options) (*Shot, error) {
	var shot *Shot
	err := onThread(func() error {
		var err error
		shot, err = gdiArea(ctx, virtualScreen(), o)
		return err
	})
	return shot, err
}

func area(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	var shot *Shot
	err := onThread(func() error {
		var err error
		shot, err = gdiArea(ctx, r.Intersect(virtualScreen()), o)
		return err
	})
	return shot, err
}

// gdiArea copies r of the screen in strips.
func gdiArea(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	if r.Empty() {
		return nil, ErrNoArea
	}
	w, h := r.Dx(), r.Dy()
	img, err := newRGBA(w, h, o.maxPixels())
	if err != nil {
		return nil, err
	}
	sdc := win32.GetDC(0)
	if sdc == 0 {
		return nil, fmt.Errorf("%w: GetDC of the screen failed", ErrUnavailable)
	}
	defer win32.ReleaseDC(0, sdc)
	rows := max(winStripBytes/(4*w), 1)
	err = withDIB(sdc, w, min(rows, h), func(mdc win32.HDC, pix []byte) error {
		for y := 0; y < h; y += rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := min(rows, h-y)
			if err := win32.BitBlt(mdc, 0, 0, int32(w), int32(n), sdc, int32(r.Min.X), int32(r.Min.Y+y), win32.SRCCOPY|captureBlt); err != nil {
				return fmt.Errorf("screenshot: BitBlt: %w", err)
			}
			win32.GdiFlush()
			bgrx(img, y, pix, w, n)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img, Bounds: r, Scale: 1}, nil
}

// withDIB makes a top-down 32-bit DIB section of w by h pixels selected
// into a memory DC like dc, and runs f with them.
func withDIB(dc win32.HDC, w, h int, f func(mdc win32.HDC, pix []byte) error) error {
	mdc, err := win32.CreateCompatibleDC(dc)
	if err != nil {
		return fmt.Errorf("screenshot: CreateCompatibleDC: %w", err)
	}
	defer win32.DeleteDC(mdc)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32,
	}}
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	bmp, pix, err := win32.CreateDIBSection(mdc, &bi, 0)
	if err != nil {
		return fmt.Errorf("screenshot: CreateDIBSection: %w", err)
	}
	defer win32.DeleteObject(win32.HGDIOBJ(bmp))
	old := win32.SelectObject(mdc, win32.HGDIOBJ(bmp))
	defer win32.SelectObject(mdc, old)
	return f(mdc, pix)
}

func window(ctx context.Context, id uintptr, o *Options) (*Shot, error) {
	hwnd := win32.HWND(id)
	if r, _, _ := procIsWindow.Call(id); r == 0 || !win32.IsWindowVisible(hwnd) || win32.IsIconic(hwnd) {
		return nil, ErrNoWindow
	}
	var shot *Shot
	err := onThread(func() error {
		var err error
		shot, err = printWindow(ctx, hwnd, o)
		return err
	})
	return shot, err
}

// printWindow has the window draw itself, GPU content and covered parts
// included, and crops the result to its frame without the shadow.
func printWindow(ctx context.Context, hwnd win32.HWND, o *Options) (*Shot, error) {
	wr, err := win32.GetWindowRect(hwnd)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoWindow, err)
	}
	whole := image.Rect(int(wr.Left), int(wr.Top), int(wr.Right), int(wr.Bottom))
	frame := whole
	var fr win32.Rect
	if r, _, _ := procDwmGetWindowAttribute.Call(uintptr(hwnd), dwmwaExtendedFrame,
		uintptr(unsafe.Pointer(&fr)), unsafe.Sizeof(fr)); r == 0 {
		if b := image.Rect(int(fr.Left), int(fr.Top), int(fr.Right), int(fr.Bottom)).Intersect(whole); !b.Empty() {
			frame = b
		}
	}
	if frame.Empty() {
		return nil, ErrNoWindow
	}
	img, err := newRGBA(frame.Dx(), frame.Dy(), o.maxPixels())
	if err != nil {
		return nil, err
	}
	if err := checkSize(whole.Dx(), whole.Dy(), o.maxPixels()); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sdc := win32.GetDC(0)
	if sdc == 0 {
		return nil, fmt.Errorf("%w: GetDC of the screen failed", ErrUnavailable)
	}
	defer win32.ReleaseDC(0, sdc)
	w, h := whole.Dx(), whole.Dy()
	err = withDIB(sdc, w, h, func(mdc win32.HDC, pix []byte) error {
		if r, _, _ := procPrintWindow.Call(uintptr(hwnd), uintptr(mdc), pwRenderFullContent); r == 0 {
			// Fall back to the screen's pixels over the window.
			if err := win32.BitBlt(mdc, 0, 0, int32(w), int32(h), sdc, int32(whole.Min.X), int32(whole.Min.Y), win32.SRCCOPY|captureBlt); err != nil {
				return fmt.Errorf("screenshot: BitBlt: %w", err)
			}
		}
		win32.GdiFlush()
		off := frame.Min.Sub(whole.Min)
		fw := frame.Dx()
		for j := range frame.Dy() {
			row := pix[((off.Y+j)*w+off.X)*4:][:4*fw]
			bgrx(img, j, row, fw, 1)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img, Bounds: frame, Scale: 1}, nil
}

func pick(context.Context, *Options) (*Shot, error) { return nil, ErrUnsupported }

type monitorInfoEx struct {
	Size    uint32
	Monitor win32.Rect
	Work    win32.Rect
	Flags   uint32
	Device  [32]uint16
}

var (
	enumOnce sync.Once
	enumCB   uintptr
	enumMu   sync.Mutex
	enumList []uintptr
)

func monitors(ctx context.Context) ([]Monitor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var ms []Monitor
	err := onThread(func() error {
		enumOnce.Do(func() {
			enumCB = syscall.NewCallback(func(m, dc uintptr, r *win32.Rect, lp uintptr) uintptr {
				enumList = append(enumList, m)
				return 1
			})
		})
		enumMu.Lock()
		enumList = nil
		r, _, err := procEnumDisplayMonitors.Call(0, 0, enumCB, 0)
		hs := slices.Clone(enumList)
		enumMu.Unlock()
		if r == 0 {
			return fmt.Errorf("screenshot: EnumDisplayMonitors: %w", err)
		}
		for _, h := range hs {
			mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
			if r, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); r == 0 {
				continue
			}
			scale := 1.0
			var dx, dy uint32
			if r, _, _ := procGetDpiForMonitor.Call(h, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
				scale = float64(dx) / 96
			}
			ms = append(ms, Monitor{
				Name:    syscall.UTF16ToString(mi.Device[:]),
				Bounds:  image.Rect(int(mi.Monitor.Left), int(mi.Monitor.Top), int(mi.Monitor.Right), int(mi.Monitor.Bottom)),
				Scale:   scale,
				Primary: mi.Flags&monitorInfoPrimary != 0,
			})
		}
		return nil
	})
	return ms, err
}

func hasPermission() bool     { return true }
func requestPermission() bool { return true }
