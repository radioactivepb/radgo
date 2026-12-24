//go:build windows

package window

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// lateSourceEnv tells this test binary to be the other program of
// TestWinLateDropE2E: "x y width height" of its window, in device pixels.
// lateSourceFile is the file it gives.
const (
	lateSourceEnv  = "RADUI_TEST_LATE_SOURCE"
	lateSourceFile = "RADUI_TEST_LATE_FILE"
)

// WindowNameAt is windowNameAt for TestWinLateDropE2E.
var WindowNameAt = windowNameAt

// Foreground is the process and the class of the window that has the
// keyboard; 0 when no window does.
func Foreground() (pid int, class string) {
	var id uint32
	if h := win32.GetForegroundWindow(); h != 0 {
		procForegroundPID.Call(uintptr(h), uintptr(unsafe.Pointer(&id)))
	}
	return int(id), ForegroundClass()
}

var procForegroundPID = win32.NewDLL("user32.dll").Proc("GetWindowThreadProcessId")

// ForegroundClass is the class of the window that has the keyboard, whose
// title is nobody's business.
func ForegroundClass() string {
	var buf [256]uint16
	n, _, _ := procClassName.Call(uintptr(win32.GetForegroundWindow()), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:min(int(n), len(buf))])
}

// lateSourceVtbl is the IDropSource of TestLateDropSourceProcess: a
// variable of the package, since OLE holds its address and a goroutine's
// stack moves.
var lateSourceVtbl [5]uintptr

// TestLateDropSourceProcess is no test of its own. In a process started by
// TestWinLateDropE2E it shows an orange window that a file can be dragged
// out of, one the program has yet to download, as a mail from the new
// Outlook (#241): the data object offers CF_HDROP and gives it only
// between StartOperation and EndOperation, and not before a line comes on
// standard input. It says what happens on standard output.
func TestLateDropSourceProcess(t *testing.T) {
	var x, y, w, h int32
	if n, _ := fmt.Sscan(os.Getenv(lateSourceEnv), &x, &y, &w, &h); n != 4 {
		t.Skip("only for TestWinLateDropE2E")
	}
	// TestMain gave this process a runtime directory of its own, which it
	// has no use for and cannot remove later: the test kills it, or it
	// ends with os.Exit (#366).
	if dir := os.Getenv("XDG_RUNTIME_DIR"); strings.HasPrefix(filepath.Base(dir), "radui-rt") {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, "late drop source:", err) // t.Error would not be seen
		}
	}
	runtime.LockOSThread() // until the process ends
	_ = win32.SetProcessDpiAwarenessContext(win32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	if !oleInit() {
		t.Fatal("OleInitialize failed")
	}
	defer oleUninit()
	say := func(format string, args ...any) { fmt.Printf("\nsource: "+format+"\n", args...) }

	src := &asyncSource{files: buildDropFiles([]string{os.Getenv(lateSourceFile)}), loaded: make(chan struct{})}
	data := src.object(t)
	// DoDragDrop lists the formats itself.
	list := win32.NewDLL("shell32.dll").Proc("SHCreateStdEnumFmtEtc")
	asyncDataVtbl[dataObjEnumFormatEtc] = syscall.NewCallback(func(_, dir, ppenum uintptr) uintptr {
		const dataDirGet = 1
		if dir != dataDirGet {
			return hrENotImpl
		}
		fe := new(formatEtc)
		*fe = hglobalFormat(cfHDrop)
		hr, _, _ := list.Call(1, uintptr(unsafe.Pointer(fe)), ppenum)
		return hr
	})
	one := syscall.NewCallback(func(uintptr) uintptr { return 1 })
	lateSourceVtbl = [5]uintptr{
		syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
			out := win32.FromLParam[uintptr](ppv)
			switch *win32.FromLParam[comGUID](riid) {
			case iidIUnknown, iidIDropSource:
				*out = this
				return hrOK
			}
			*out = 0
			return hrNoInterface
		}),
		one, one,
		syscall.NewCallback(func(_, escape, keys uintptr) uintptr {
			return uintptr(queryContinue(uint32(escape) != 0, uint32(keys), mkLButton))
		}),
		syscall.NewCallback(func(_, _ uintptr) uintptr { return hrDragDropSDefaultCursors }),
	}
	obj, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
	if obj == 0 {
		t.Fatal("CoTaskMemAlloc failed")
	}
	*win32.FromLParam[uintptr](obj) = uintptr(unsafe.Pointer(&lateSourceVtbl[0]))

	dragged := false
	proc := win32.NewWndProc(func(hwnd win32.HWND, msg uint32, wp, lp uintptr) uintptr {
		switch {
		case msg == win32.WM_LBUTTONDOWN:
			win32.SetCapture(hwnd)
			return 0
		case msg == win32.WM_LBUTTONUP:
			_ = win32.ReleaseCapture()
			return 0
		case msg == win32.WM_MOUSEMOVE && wp&mkLButton != 0 && !dragged:
			dragged = true
			done := new(uint32)
			hr, _, _ := procDoDragDrop.Call(data, obj, dropEffectCopy, uintptr(unsafe.Pointer(done)))
			say("dropped %#x effect %d", uint32(hr), *done)
			return 0
		}
		return win32.DefWindowProc(hwnd, msg, wp, lp)
	})
	brush, _, _ := win32.NewDLL("gdi32.dll").Proc("CreateSolidBrush").Call(0x3090FF) // orange, as BGR
	const class = "radui late drop source"
	if _, err := win32.RegisterClassEx(&win32.WndClassEx{WndProc: proc, Instance: win32.GetModuleHandle(),
		Background: win32.HBRUSH(brush), ClassName: win32.UTF16Ptr(class)}); err != nil {
		t.Fatal(err)
	}
	if _, err := win32.CreateWindowEx(win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW, class, class,
		win32.WS_POPUP|win32.WS_VISIBLE, x, y, w, h, 0, 0, win32.GetModuleHandle(), 0); err != nil {
		t.Fatal(err)
	}
	go func() {
		in := bufio.NewScanner(os.Stdin)
		if in.Scan() {
			close(src.loaded) // the download is done
		}
		in.Scan() // until the test closes it
		os.Exit(0)
	}()
	go func() { // the other program waits for the file
		for asked := 0; asked == 0; time.Sleep(10 * time.Millisecond) {
			_, asked, _ = src.state()
		}
		say("asked")
	}()
	say("ready")
	m := new(win32.Msg)
	for {
		if ok, err := win32.GetMessage(m, 0, 0, 0); !ok || err != nil {
			return
		}
		win32.DispatchMessage(m)
	}
}
