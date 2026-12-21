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
	"time"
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
	procIsHungAppWindow              = user32.Proc("IsHungAppWindow")
	procSendMessageTimeoutW          = user32.Proc("SendMessageTimeoutW")
	procGetWindowThreadProcessId     = user32.Proc("GetWindowThreadProcessId")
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

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4, Windows 10 1703)
	// and _PER_MONITOR_AWARE (-3, 1607) as handle values.
	dpiPerMonitorV2 = ^uintptr(3)
	dpiPerMonitor   = ^uintptr(2)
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
		old, _, _ := procSetThreadDpiAwarenessContext.Call(dpiPerMonitorV2)
		if old == 0 {
			old, _, _ = procSetThreadDpiAwarenessContext.Call(dpiPerMonitor)
		}
		if old != 0 {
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
	capture := func(allowPrint bool) (*Shot, error) {
		var shot *Shot
		err := onThread(func() error {
			var err error
			shot, err = printWindow(ctx, hwnd, o, allowPrint)
			return err
		})
		return shot, err
	}
	var tid uint32
	if procGetWindowThreadProcessId.Find() == nil {
		r, _, _ := procGetWindowThreadProcessId.Call(id, 0)
		tid = uint32(r)
	}
	// A window of the calling thread draws itself in a direct call, and
	// this thread must stay free to answer it: capture here.
	runtime.LockOSThread()
	if tid != 0 && tid == win32.GetCurrentThreadId() {
		defer runtime.UnlockOSThread()
		return capture(true)
	}
	runtime.UnlockOSThread()

	// PrintWindow waits on another thread, which may stop answering at
	// any time: run it on a goroutine of its own, so the caller can
	// leave when ctx ends. An abandoned capture finishes (and frees what
	// it made) whenever that thread answers. Until then windows of that
	// thread are copied from the screen. Captures in flight are bounded
	// too (maxPerThread a thread, maxInFlight in all; past that the
	// screen is copied), so stuck ones cannot pile up.
	printMu.Lock()
	if abandoned[tid] > 0 || inFlight[tid] >= maxPerThread || inFlightAll >= maxInFlight {
		printMu.Unlock()
		return capture(false)
	}
	inFlight[tid]++
	inFlightAll++
	printMu.Unlock()
	type result struct {
		shot *Shot
		err  error
	}
	ch := make(chan result, 1)
	var finished, left bool // under printMu
	go func() {
		var r result
		r.shot, r.err = capture(true)
		printMu.Lock()
		finished = true
		if inFlight[tid]--; inFlight[tid] == 0 {
			delete(inFlight, tid)
		}
		inFlightAll--
		if left {
			if abandoned[tid]--; abandoned[tid] == 0 {
				delete(abandoned, tid)
			}
		}
		printMu.Unlock()
		ch <- r
	}()
	select {
	case r := <-ch:
		return r.shot, r.err
	case <-ctx.Done():
		printMu.Lock()
		if !finished {
			left = true
			abandoned[tid]++
		}
		printMu.Unlock()
		return nil, ctx.Err()
	}
}

// PrintWindow captures running on their own goroutine, by the window's
// thread and in all, and those whose caller left while they still
// waited, by thread.
var (
	printMu     sync.Mutex
	inFlight    = map[uint32]int{}
	inFlightAll int
	abandoned   = map[uint32]int{}
)

// Bounds on the captures in flight, each of which may hold an OS thread
// and its buffers while it waits.
const (
	maxPerThread = 2
	maxInFlight  = 8
)

// printWindow has the window draw itself, GPU content and covered parts
// included, and crops the result to its frame without the shadow. A
// window whose program is not responding, or that is drawn at another
// DPI than its monitor's (a DPI unaware program on a scaled monitor),
// is copied from the screen instead: PrintWindow would wait on the
// first and draw the second at the wrong size.
func printWindow(ctx context.Context, hwnd win32.HWND, o *Options, allowPrint bool) (*Shot, error) {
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
	usePrint := allowPrint && responds(ctx, hwnd) && win32.GetDpiForWindow(hwnd) == monitorDPI(win32.MonitorFromWindow(hwnd, win32.MONITOR_DEFAULTTONEAREST))
	err = withDIB(sdc, w, h, func(mdc win32.HDC, pix []byte) error {
		printed := false
		if usePrint {
			r, _, _ := procPrintWindow.Call(uintptr(hwnd), uintptr(mdc), pwRenderFullContent)
			printed = r != 0
		}
		if !printed {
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

// responds reports whether the window's thread answers a message
// within a second (less if ctx ends sooner). It narrows, but cannot
// close, the time in which PrintWindow may wait on a thread that stops
// answering.
func responds(ctx context.Context, hwnd win32.HWND) bool {
	if procIsHungAppWindow.Find() == nil {
		if r, _, _ := procIsHungAppWindow.Call(uintptr(hwnd)); r != 0 {
			return false
		}
	}
	ms := uintptr(1000)
	if d, ok := ctx.Deadline(); ok {
		ms = uintptr(min(max(time.Until(d).Milliseconds(), 1), 1000))
	}
	// SMTO_NORMAL waits as PrintWindow does, handling messages sent to
	// this thread meanwhile. Only a timeout or a hung thread counts: a
	// refusal (UIPI, for an elevated program's window) is no answer
	// either way, and PrintWindow is still tried.
	const wmNull, smtoNormal, smtoAbortIfHung = 0, 0, 2
	const errorTimeout = syscall.Errno(1460) // ERROR_TIMEOUT
	var res uintptr
	r, _, err := procSendMessageTimeoutW.Call(uintptr(hwnd), wmNull, 0, 0, smtoNormal|smtoAbortIfHung, ms, uintptr(unsafe.Pointer(&res)))
	return r != 0 || err != errorTimeout
}

// monitorDPI returns a monitor's effective DPI, or 0.
func monitorDPI(m win32.HMONITOR) uint32 {
	var dx, dy uint32
	if r, _, _ := procGetDpiForMonitor.Call(uintptr(m), 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r != 0 {
		return 0
	}
	return dx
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
			if dpi := monitorDPI(win32.HMONITOR(h)); dpi > 0 {
				scale = float64(dpi) / 96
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
