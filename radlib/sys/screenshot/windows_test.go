//go:build windows

package screenshot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsLive opens a window filled with one colour and captures it
// with Window and with Area over its rectangle. It needs an interactive
// desktop and RADLIB_SCREENSHOT_LIVE=1; it skips when the session has
// none (an all-black capture or a failing GetDC).
func TestWindowsLive(t *testing.T) {
	if os.Getenv("RADLIB_SCREENSHOT_LIVE") == "" {
		t.Skip("set RADLIB_SCREENSHOT_LIVE=1 on a machine with a desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx := context.Background()

	ms, err := Monitors(ctx)
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors = %v, %v", ms, err)
	}
	t.Logf("monitors: %+v", ms)

	want := color.RGBA{0x99, 0x66, 0x33, 255}
	brush, err := win32.CreateSolidBrush(0x00336699) // COLORREF is 0x00BBGGRR
	if err != nil {
		t.Fatal(err)
	}
	defer win32.DeleteObject(win32.HGDIOBJ(brush))
	inst := win32.GetModuleHandle()
	class := fmt.Sprintf("radlibScreenshotTest%d", time.Now().UnixNano())
	wc := win32.WndClassEx{
		WndProc:    win32.NewWndProc(win32.DefWindowProc),
		Instance:   inst,
		Background: brush,
		ClassName:  win32.UTF16Ptr(class),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		t.Fatal(err)
	}
	defer win32.UnregisterClass(class, inst)
	hwnd, err := win32.CreateWindowEx(win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW, class, "screenshot test",
		win32.WS_POPUP|win32.WS_VISIBLE, 100, 100, 160, 120, 0, 0, inst, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer win32.DestroyWindow(hwnd)
	win32.UpdateWindow(hwnd)
	pump := func(d time.Duration) {
		var m win32.Msg
		for end := time.Now().Add(d); time.Now().Before(end); {
			for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
				win32.TranslateMessage(&m)
				win32.DispatchMessage(&m)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	pump(500 * time.Millisecond)

	shot, err := Window(ctx, uintptr(hwnd), nil)
	if errors.Is(err, ErrUnavailable) {
		t.Skip("no interactive desktop:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Window: %v, image %v", shot.Bounds, shot.Image.Rect)
	if black(shot.Image) {
		t.Skip("the capture is all black: no interactive desktop")
	}
	if c := shot.Image.RGBAAt(shot.Image.Rect.Dx()/2, shot.Image.Rect.Dy()/2); c != want {
		t.Errorf("Window centre = %v, want %v", c, want)
	}
	// A window of the shell can lie over ours even though ours is topmost
	// (a CoreWindow on the windows/arm64 runner: the shell's bands are
	// above every topmost window). Area then rightly captures that one, so
	// move ours to a place where it is the window on top.
	area := shot.Bounds
	at := func() win32.HWND { return windowAt(image.Pt((area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2)) }
	onTop := at() == hwnd
	if !onTop {
		t.Logf("%s covers the test window at %v", describeWindow(at()), area)
	}
	scr := ms[0].Bounds
	for y := scr.Min.Y; !onTop && y+area.Dy() <= scr.Max.Y; y += area.Dy() {
		for x := scr.Min.X; !onTop && x+area.Dx() <= scr.Max.X; x += area.Dx() {
			win32.SetWindowPos(hwnd, win32.HWND_TOPMOST, int32(x), int32(y), 0, 0, win32.SWP_NOSIZE|win32.SWP_NOACTIVATE)
			pump(50 * time.Millisecond)
			moved, err := Window(ctx, uintptr(hwnd), nil)
			if err != nil {
				t.Fatal(err)
			}
			area = moved.Bounds
			onTop = at() == hwnd
		}
	}
	pump(300 * time.Millisecond) // drawn at its last place
	// PrintWindow can work where the screen cannot be read: then only
	// the Area colour check is skipped.
	switch shot, err := Area(ctx, area, nil); {
	case unreadable(err):
		t.Log("Area: the screen cannot be read here:", err)
	case err != nil:
		t.Errorf("Area: %v", err)
	case !onTop:
		t.Errorf("Area: %s covers the whole screen", describeWindow(at()))
	case black(shot.Image):
		t.Log("Area: the capture is all black: no interactive desktop")
	default:
		if c := shot.Image.RGBAAt(shot.Image.Rect.Dx()/2, shot.Image.Rect.Dy()/2); c != want {
			t.Errorf("Area centre = %v, want %v", c, want)
		}
	}
	if shot, err := Screen(ctx, nil); unreadable(err) {
		t.Log("Screen: the screen cannot be read here:", err)
	} else if err != nil || shot.Image.Rect.Empty() {
		t.Errorf("Screen = %v, %v", shot, err)
	}
	if _, err := Pick(ctx, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Pick: %v", err)
	}
	win32.ShowWindow(hwnd, 6) // SW_MINIMIZE
	pump(300 * time.Millisecond)
	if _, err := Window(ctx, uintptr(hwnd), nil); !errors.Is(err, ErrNoWindow) {
		t.Errorf("minimized Window: %v", err)
	}
}

var (
	testUser32          = syscall.NewLazyDLL("user32.dll")
	procWindowFromPoint = testUser32.NewProc("WindowFromPoint")
	procGetClassName    = testUser32.NewProc("GetClassNameW")
	procGetWindowText   = testUser32.NewProc("GetWindowTextW")
	procGetWindowRect   = testUser32.NewProc("GetWindowRect")
)

// windowAt returns the window at a screen point. The POINT goes by value:
// in one register on 64-bit systems, as two words on 386.
func windowAt(p image.Point) win32.HWND {
	x, y := uint32(int32(p.X)), uint32(int32(p.Y))
	var r uintptr
	if unsafe.Sizeof(r) == 8 {
		r, _, _ = procWindowFromPoint.Call(uintptr(uint64(x) | uint64(y)<<32))
	} else {
		r, _, _ = procWindowFromPoint.Call(uintptr(x), uintptr(y))
	}
	return win32.HWND(r)
}

func describeWindow(h win32.HWND) string {
	var buf [128]uint16
	procGetClassName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	class := syscall.UTF16ToString(buf[:])
	clear(buf[:])
	procGetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	var r struct{ left, top, right, bottom int32 }
	procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return fmt.Sprintf("window %#x of class %q, title %q, at %v", h, class, syscall.UTF16ToString(buf[:]), r)
}

// unreadable reports an error that means the session's screen cannot be
// read (no desktop, a locked or disconnected session): ErrUnavailable or
// a failed GDI call.
func unreadable(err error) bool {
	var errno syscall.Errno
	return errors.Is(err, ErrUnavailable) || errors.As(err, &errno)
}

func black(img *image.RGBA) bool {
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i]|img.Pix[i+1]|img.Pix[i+2] != 0 {
			return false
		}
	}
	return true
}

func TestWindowsNoWindow(t *testing.T) {
	if _, err := Window(context.Background(), 0x7ffffff0, nil); !errors.Is(err, ErrNoWindow) {
		t.Errorf("Window of nothing: %v", err)
	}
	if _, err := Area(context.Background(), image.Rect(-1<<30, -1<<30, -1<<30+5, -1<<30+5), nil); !errors.Is(err, ErrNoArea) {
		t.Errorf("Area off the desktop: %v", err)
	}
}
