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
	// PrintWindow can work where the screen cannot be read: then only
	// the Area colour check is skipped.
	switch shot, err := Area(ctx, shot.Bounds, nil); {
	case unreadable(err):
		t.Log("Area: the screen cannot be read here:", err)
	case err != nil:
		t.Errorf("Area: %v", err)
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
