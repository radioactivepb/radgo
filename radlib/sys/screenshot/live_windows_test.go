//go:build windows

package screenshot

// Live tests: the package against Windows Forms' list of screens, read
// with PowerShell, and against a window of the test's own with known
// colours. With RADLIB_SCREENSHOT_LIVE=1 only. Nothing captured is
// written anywhere.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_SCREENSHOT_LIVE") != "1" {
		t.Skip("set RADLIB_SCREENSHOT_LIVE=1 on a machine with a desktop")
	}
}

type liveScreen struct {
	Name       string
	X, Y, W, H int
	Primary    bool
}

// liveScreens asks Windows Forms for the screens, its thread made per
// monitor DPI aware so that the bounds are in physical pixels. The
// script holds no double quotes.
func liveScreens(t *testing.T) ([]liveScreen, bool) {
	t.Helper()
	const script = `$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue';
try { [Console]::OutputEncoding=[Text.Encoding]::UTF8 } catch {};
$q = [char]34;
Add-Type -Namespace RadlibLive -Name Dpi -MemberDefinition ('[System.Runtime.InteropServices.DllImport(' + $q + 'user32.dll' + $q + ')] public static extern System.IntPtr SetThreadDpiAwarenessContext(System.IntPtr value);');
$null = [RadlibLive.Dpi]::SetThreadDpiAwarenessContext([System.IntPtr](-4));
Add-Type -AssemblyName System.Windows.Forms;
ConvertTo-Json -Compress -InputObject @([System.Windows.Forms.Screen]::AllScreens | ForEach-Object { @{Name=$_.DeviceName; X=$_.Bounds.X; Y=$_.Bounds.Y; W=$_.Bounds.Width; H=$_.Bounds.Height; Primary=$_.Primary} })`
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: PowerShell: %v: %s", err, stderr.String())
		return nil, false
	}
	var s []liveScreen
	if err := json.Unmarshal(bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff")), &s); err != nil {
		t.Errorf("PowerShell's JSON: %v: %s", err, out)
		return nil, false
	}
	return s, len(s) > 0
}

func TestLiveScreenshotScreen(t *testing.T) {
	liveGate(t)
	ctx := context.Background()
	want, ok := liveScreens(t)
	ms, err := Monitors(ctx)
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors = %v, %v", ms, err)
	}
	t.Logf("Monitors: %+v", ms)
	if !ok {
		t.Skip("the system's screens are not known")
	}
	t.Logf("System.Windows.Forms.Screen: %+v", want)

	var all image.Rectangle
	byName := map[string]Monitor{}
	for _, m := range ms {
		byName[m.Name] = m
	}
	for _, s := range want {
		r := image.Rect(s.X, s.Y, s.X+s.W, s.Y+s.H)
		all = all.Union(r)
		name := strings.TrimRight(s.Name, "\x00")
		m, has := byName[name]
		if !has {
			t.Errorf("Windows has screen %s, Monitors does not", name)
			continue
		}
		if m.Bounds != r || m.Primary != s.Primary {
			t.Errorf("%s: %v primary %v, Windows says %v %v", name, m.Bounds, m.Primary, r, s.Primary)
		}
	}
	if len(ms) != len(want) {
		t.Errorf("%d monitors, Windows has %d screens", len(ms), len(want))
	}

	shot, err := Screen(ctx, nil)
	if unreadable(err) {
		t.Skip("the screen cannot be read here:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Screen: %v at scale %v, image %v", shot.Bounds, shot.Scale, shot.Image.Rect)
	if shot.Bounds != all || shot.Image.Rect.Size() != all.Size() || shot.Scale != 1 {
		t.Errorf("Screen covers %v, image %v; the screens %v", shot.Bounds, shot.Image.Rect, all)
	}
}

var liveFillRect = syscall.NewLazyDLL("user32.dll").NewProc("FillRect")

// A window of four colours, one a quarter, so that a picture mirrored,
// upside down or with red and blue swapped is told apart.
func TestLiveScreenshotWindow(t *testing.T) {
	liveGate(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx := context.Background()
	// The window takes the thread's DPI awareness: its size is then in
	// physical pixels whatever the display's scale.
	if procSetThreadDpiAwarenessContext.Find() == nil {
		old, _, _ := procSetThreadDpiAwarenessContext.Call(dpiPerMonitorV2)
		if old != 0 {
			defer procSetThreadDpiAwarenessContext.Call(old)
		}
	}
	ms, err := Monitors(ctx)
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors = %v, %v", ms, err)
	}
	origin := ms[0].Bounds.Min
	for _, m := range ms {
		if m.Primary {
			origin = m.Bounds.Min
		}
	}

	const w, h = 240, 160
	colors := [4]color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {0x99, 0x66, 0x33, 255}}
	var brushes [4]win32.HBRUSH
	for i, c := range colors {
		b, err := win32.CreateSolidBrush(uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16)
		if err != nil {
			t.Fatal(err)
		}
		defer win32.DeleteObject(win32.HGDIOBJ(b))
		brushes[i] = b
	}
	paint := func(dc win32.HDC) {
		for i, b := range brushes {
			x, y := int32(i%2*w/2), int32(i/2*h/2)
			r := win32.Rect{Left: x, Top: y, Right: x + w/2, Bottom: y + h/2}
			liveFillRect.Call(uintptr(dc), uintptr(unsafe.Pointer(&r)), uintptr(b))
		}
	}
	const wmPrintClient = 0x0318
	inst := win32.GetModuleHandle()
	class := fmt.Sprintf("radlibScreenshotLive%d", time.Now().UnixNano())
	wc := win32.WndClassEx{
		WndProc: win32.NewWndProc(func(hwnd win32.HWND, msg uint32, wp, lp uintptr) uintptr {
			switch msg {
			case win32.WM_PAINT:
				var ps win32.PaintStruct
				paint(win32.BeginPaint(hwnd, &ps))
				win32.EndPaint(hwnd, &ps)
				return 0
			case wmPrintClient:
				paint(win32.HDC(wp))
				return 0
			case win32.WM_ERASEBKGND:
				return 1
			}
			return win32.DefWindowProc(hwnd, msg, wp, lp)
		}),
		Instance:  inst,
		ClassName: win32.UTF16Ptr(class),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		t.Fatal(err)
	}
	defer win32.UnregisterClass(class, inst)
	at := origin.Add(image.Pt(120, 120))
	hwnd, err := win32.CreateWindowEx(win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE, class, "screenshot test",
		win32.WS_POPUP|win32.WS_VISIBLE, int32(at.X), int32(at.Y), w, h, 0, 0, inst, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer win32.DestroyWindow(hwnd)
	win32.UpdateWindow(hwnd)
	var msg win32.Msg
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		for win32.PeekMessage(&msg, 0, 0, 0, win32.PM_REMOVE) {
			win32.TranslateMessage(&msg)
			win32.DispatchMessage(&msg)
		}
		time.Sleep(10 * time.Millisecond)
	}

	bounds := image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
	// check looks at the middle and at a point near the outer corner of
	// each quarter of the window, whose top left is at off in img.
	check := func(what string, img *image.RGBA, off image.Point) {
		t.Helper()
		for i, want := range colors {
			q := image.Pt(i%2*w/2, i/2*h/2)
			corner := image.Pt(10+i%2*(w-21), 10+i/2*(h-21))
			for _, p := range []image.Point{q.Add(image.Pt(w/4, h/4)), corner} {
				p = p.Add(off)
				got := img.RGBAAt(p.X, p.Y)
				near := func(a, b uint8) bool { return int(a)-int(b) <= 2 && int(b)-int(a) <= 2 }
				if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || got.A != 255 {
					t.Errorf("%s at %v: %v, want %v", what, p, got, want)
				}
			}
		}
	}

	shot, err := Window(ctx, uintptr(hwnd), nil)
	if unreadable(err) {
		t.Skip("no interactive desktop:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Window: %v at scale %v, image %v", shot.Bounds, shot.Scale, shot.Image.Rect)
	if black(shot.Image) {
		t.Skip("the capture is all black: no interactive desktop")
	}
	if shot.Bounds != bounds || shot.Image.Rect != image.Rect(0, 0, w, h) {
		t.Fatalf("Window = %v, image %v, want %v", shot.Bounds, shot.Image.Rect, bounds)
	}
	check("Window", shot.Image, image.Point{})

	mid := image.Pt((bounds.Min.X+bounds.Max.X)/2, (bounds.Min.Y+bounds.Max.Y)/2)
	if top := windowAt(mid); top != hwnd {
		t.Logf("not compared with the screen: %s covers the test window", describeWindow(top))
		return
	}
	switch shot, err := Area(ctx, bounds, nil); {
	case unreadable(err):
		t.Log("Area: the screen cannot be read here:", err)
	case err != nil:
		t.Errorf("Area: %v", err)
	case black(shot.Image):
		t.Log("Area: the capture is all black: no interactive desktop")
	default:
		if shot.Bounds != bounds || shot.Image.Rect != image.Rect(0, 0, w, h) {
			t.Fatalf("Area = %v, image %v", shot.Bounds, shot.Image.Rect)
		}
		check("Area", shot.Image, image.Point{})
	}
	switch shot, err := Screen(ctx, nil); {
	case unreadable(err):
		t.Log("Screen: the screen cannot be read here:", err)
	case err != nil:
		t.Errorf("Screen: %v", err)
	case black(shot.Image):
		t.Log("Screen: the capture is all black: no interactive desktop")
	case !bounds.In(shot.Bounds):
		t.Errorf("Screen covers %v, not the window at %v", shot.Bounds, bounds)
	default:
		check("Screen", shot.Image, bounds.Min.Sub(shot.Bounds.Min))
	}
}
