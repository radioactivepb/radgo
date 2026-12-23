//go:build windows

package winshell

import (
	"context"
	"errors"
	"image"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// wmRun wakes the window's thread to run queued functions.
const wmRun = win32.WM_APP + 0x3A1

const className = "radlib.winshell"

// ErrClosed is returned by Call after Close.
var ErrClosed = errors.New("winshell: window closed")

var (
	classOnce sync.Once
	classErr  error
	windowsMu sync.Mutex
	windows   = map[win32.HWND]*Window{}
	taskbar   uint32 // the TaskbarCreated message
)

// Window is a hidden top-level window whose messages a goroutine locked
// to its own OS thread handles. It is top-level, not message-only
// (HWND_MESSAGE), because message-only windows do not get the
// TaskbarCreated broadcast that Explorer sends after a restart.
type Window struct {
	hwnd    win32.HWND
	tid     uint32
	handler func(msg uint32, wp, lp uintptr) (uintptr, bool)

	mu     sync.Mutex
	queue  []func()
	closed bool
	done   chan struct{}
}

// TaskbarCreated returns the message number Explorer broadcasts when the
// taskbar is (re)created; notification icons must be added again then.
func TaskbarCreated() uint32 { return taskbar }

// Start creates the window and its message loop. handler gets every
// message first (on the window's thread); when it returns false the
// message goes to DefWindowProc. callback is the message number the
// window's notification area icons report to; it and TaskbarCreated
// are let through from lower-integrity processes, so an elevated
// program still hears from Explorer. A window with no icons (sys/idle,
// sys/power and sys/hotkey use it for session, power and hotkey
// messages) passes 0.
func Start(callback uint32, handler func(msg uint32, wp, lp uintptr) (uintptr, bool)) (*Window, error) {
	classOnce.Do(register)
	if classErr != nil {
		return nil, classErr
	}
	w := &Window{handler: handler, done: make(chan struct{})}
	started := make(chan error, 1)
	go w.loop(callback, started)
	if err := <-started; err != nil {
		return nil, err
	}
	return w, nil
}

func register() {
	if taskbar, classErr = win32.RegisterWindowMessage("TaskbarCreated"); classErr != nil {
		return
	}
	_, classErr = win32.RegisterClassEx(&win32.WndClassEx{
		WndProc:   win32.NewWndProc(wndProc),
		Instance:  win32.GetModuleHandle(),
		ClassName: win32.UTF16Ptr(className),
	})
}

func wndProc(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
	windowsMu.Lock()
	w := windows[h]
	windowsMu.Unlock()
	if w == nil {
		return win32.DefWindowProc(h, msg, wp, lp)
	}
	switch msg {
	case wmRun:
		w.drain()
		return 0
	case win32.WM_DESTROY:
		windowsMu.Lock()
		delete(windows, h)
		windowsMu.Unlock()
		win32.PostQuitMessage(0)
		return 0
	}
	if r, ok := w.handler(msg, wp, lp); ok {
		return r
	}
	return win32.DefWindowProc(h, msg, wp, lp)
}

var procSetThreadDpiAwarenessContext = win32.NewDLL("user32.dll").Proc("SetThreadDpiAwarenessContext")

// perMonitorDPI makes the calling thread, whose windows and menus are
// made after it, work in physical pixels whatever the process declared.
// Explorer gives an icon's position in physical pixels; in a program
// that declares no DPI awareness Windows would scale them once more, and
// a menu opened there lands in the corner of the screen (radgo #113).
// restore puts the old value back: the thread goes to other goroutines
// once the window is gone. Before Windows 10 1607 it does nothing.
func perMonitorDPI() (restore func()) {
	if procSetThreadDpiAwarenessContext.Find() != nil {
		return func() {}
	}
	const perMonitorV2, perMonitor = ^uintptr(3), ^uintptr(2) // -4, -3
	old, _, _ := procSetThreadDpiAwarenessContext.Call(perMonitorV2)
	if old == 0 { // before 1703
		old, _, _ = procSetThreadDpiAwarenessContext.Call(perMonitor)
	}
	return func() {
		if old != 0 {
			procSetThreadDpiAwarenessContext.Call(old)
		}
	}
}

func (w *Window) loop(callback uint32, started chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)
	defer perMonitorDPI()()
	hwnd, err := win32.CreateWindowEx(0, className, "", win32.WS_POPUP, 0, 0, 0, 0, 0, 0, win32.GetModuleHandle(), 0)
	if err != nil {
		started <- err
		return
	}
	w.hwnd, w.tid = hwnd, win32.GetCurrentThreadId()
	windowsMu.Lock()
	windows[hwnd] = w
	windowsMu.Unlock()
	// An elevated program still hears from a normal Explorer.
	_ = win32.ChangeWindowMessageFilterEx(hwnd, taskbar, win32.MSGFLT_ALLOW)
	if callback != 0 {
		_ = win32.ChangeWindowMessageFilterEx(hwnd, callback, win32.MSGFLT_ALLOW)
	}
	started <- nil
	var m win32.Msg
	for {
		ok, err := win32.GetMessage(&m, 0, 0, 0)
		if !ok || err != nil {
			break
		}
		win32.TranslateMessage(&m)
		win32.DispatchMessage(&m)
	}
	// Functions queued after the window went away never run.
	w.mu.Lock()
	w.closed, w.queue = true, nil
	w.mu.Unlock()
}

// HWND returns the window's handle.
func (w *Window) HWND() win32.HWND { return w.hwnd }

// OnThread reports whether the caller runs on the window's thread (in
// the handler or a function it called).
func (w *Window) OnThread() bool { return win32.GetCurrentThreadId() == w.tid }

func (w *Window) drain() {
	for {
		w.mu.Lock()
		q := w.queue
		w.queue = nil
		w.mu.Unlock()
		if len(q) == 0 {
			return
		}
		for _, f := range q {
			f()
		}
	}
}

// Post queues f to run on the window's thread, in order, and returns at
// once. It reports false, and drops f, after Close.
func (w *Window) Post(f func()) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.queue = append(w.queue, f)
	// One wake-up per function: if a post fails (the thread's queue is
	// full), the next one runs everything queued.
	win32.PostMessage(w.hwnd, wmRun, 0, 0)
	return true
}

// Call runs f on the window's thread and returns its error, or ctx's
// error if ctx ends first (f may still run later), or ErrClosed. On the
// window's own thread f runs at once.
func (w *Window) Call(ctx context.Context, f func() error) error {
	if w.OnThread() {
		return f()
	}
	res := make(chan error, 1)
	if !w.Post(func() { res <- f() }) {
		return ErrClosed
	}
	select {
	case err := <-res:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.done:
		select {
		case err := <-res:
			return err
		default:
			return ErrClosed
		}
	}
}

// Close runs teardown on the window's thread, destroys the window and
// ends its loop. Off the window's thread it waits for that; on it (from
// a callback) it returns at once and the loop ends when the callback
// returns. Off the thread it also waits for a callback that is running
// to return, and if the thread's message queue is full it keeps posting
// until the loop takes the message. Later calls do nothing.
func (w *Window) Close(teardown func()) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.queue = append(w.queue, func() {
		if teardown != nil {
			teardown()
		}
		win32.DestroyWindow(w.hwnd)
	})
	w.closed = true
	w.mu.Unlock()
	if w.OnThread() {
		// The loop drains the queue when this callback returns.
		win32.PostMessage(w.hwnd, wmRun, 0, 0)
		return
	}
	// PostMessage fails when the thread's queue is full (10,000
	// messages). Every message it handles makes room, and any wmRun
	// already queued runs the teardown too, so retry until the loop
	// ends rather than waiting for a wake-up that was never queued.
	for {
		if win32.PostMessage(w.hwnd, wmRun, 0, 0) == nil {
			<-w.done
			return
		}
		select {
		case <-w.done:
			return
		case <-time.After(closeRetry):
		}
	}
}

// closeRetry is how often Close retries a failed PostMessage.
const closeRetry = 10 * time.Millisecond

// SmallIconSize is the notification area icon size in pixels at the
// system DPI (16 at 100%).
func SmallIconSize() int {
	return int(win32.GetSystemMetricsForDpi(win32.SM_CXSMICON, win32.GetDpiForSystem()))
}

// LargeIconSize is the large icon size at the system DPI (32 at 100%),
// used for balloon pictures.
func LargeIconSize() int {
	return int(win32.GetSystemMetricsForDpi(win32.SM_CXICON, win32.GetDpiForSystem()))
}

// CreateIcon makes an icon of size×size pixels from img. Free it with
// win32.DestroyIcon.
func CreateIcon(img image.Image, size int) (win32.HICON, error) {
	if size < 1 || size > 256 {
		size = 16
	}
	px := IconPixels(img, size)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(size), Height: -int32(size),
		Planes: 1, BitCount: 32, Compression: win32.BI_RGB,
	}}
	color, bits, err := win32.CreateDIBSection(0, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return 0, err
	}
	defer win32.DeleteObject(win32.HGDIOBJ(color))
	copy(bits, px)
	win32.GdiFlush()
	// All-zero mask: the colour bitmap's alpha decides what shows.
	mask, err := win32.CreateBitmap(int32(size), int32(size), 1, 1, nil)
	if err != nil {
		return 0, err
	}
	defer win32.DeleteObject(win32.HGDIOBJ(mask))
	return win32.CreateIconIndirect(&win32.IconInfo{Icon: 1, Mask: mask, Color: color})
}

// ResourceIcon loads an icon of size×size pixels from the program's
// resources: name is a resource name, or "#123" for a numeric ID. An
// empty or unknown name gives the program's main icon (ID 1 or the name
// APP, which resource tools usually give it), else the system's
// application icon, which is shared: when shared is true the icon must
// not be destroyed.
func ResourceIcon(name string, size int) (h win32.HICON, shared bool) {
	inst := win32.GetModuleHandle()
	load := func(id uint16, name string) win32.HICON {
		res, p := win32.MakeIntResource(id), (*uint16)(nil)
		if name != "" {
			p = win32.UTF16Ptr(name)
			res = uintptr(unsafe.Pointer(p))
		}
		h, err := win32.LoadImage(inst, res, win32.IMAGE_ICON, int32(size), int32(size), 0)
		runtime.KeepAlive(p)
		if err != nil {
			return 0
		}
		return win32.HICON(h)
	}
	if n, ok := strings.CutPrefix(name, "#"); ok {
		if id, err := strconv.ParseUint(n, 10, 16); err == nil && id > 0 {
			if h := load(uint16(id), ""); h != 0 {
				return h, false
			}
		}
	} else if name != "" && !strings.ContainsRune(name, 0) {
		if h := load(0, name); h != 0 {
			return h, false
		}
	}
	if h := load(1, ""); h != 0 {
		return h, false
	}
	if h := load(0, "APP"); h != 0 {
		return h, false
	}
	h, err := win32.LoadIcon(0, win32.MakeIntResource(win32.IDI_APPLICATION))
	if err != nil {
		return 0, false
	}
	return h, true
}

// FileIcon loads an .ico file at size×size pixels. Free it with
// win32.DestroyIcon.
func FileIcon(path string, size int) (win32.HICON, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, err := win32.LoadImage(0, uintptr(unsafe.Pointer(p)), win32.IMAGE_ICON, int32(size), int32(size), win32.LR_LOADFROMFILE)
	runtime.KeepAlive(p)
	return win32.HICON(h), err
}
