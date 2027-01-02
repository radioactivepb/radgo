package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func program() (string, bool, error) { return ownProgram() }

type handle = win32.Handle

// link gives handles of the app to the helper.
type link struct {
	mu     sync.Mutex
	helper syscall.Handle // 0 in the helper
	closed bool           // the helper has ended
}

func prepare(c *exec.Cmd) (*link, error) {
	// If the app is a program for the console, so is the helper, but it shall
	// neither show a console nor use the app's. CREATE_NO_WINDOW would give it
	// a hidden one, which is a process more.
	const detached = 0x8
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detached}
	return &link{}, nil
}

func (l *link) start(c *exec.Cmd) error { return c.Start() }

func (l *link) connect(pid int, _ time.Duration) (err error) {
	const duplicate = 0x40
	h, err := syscall.OpenProcess(duplicate, false, uint32(pid))
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed { // the number may be another process's by now
		_ = syscall.CloseHandle(h)
		return errors.New("the helper has ended")
	}
	l.helper = h
	return nil
}

func accept() (*link, error) { return &link{}, nil }

// pass returns the number of a new handle that the helper has for h.
func (l *link) pass(h handle) (uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, ErrEnded
	}
	me, _ := syscall.GetCurrentProcess()
	var there syscall.Handle
	err := syscall.DuplicateHandle(me, syscall.Handle(h), l.helper, &there, 0, false, syscall.DUPLICATE_SAME_ACCESS)
	return uint64(there), err
}

func (l *link) take(token uint64) (handle, error) { return handle(token), nil }

func (l *link) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.helper != 0 {
		_ = syscall.CloseHandle(l.helper)
		l.helper = 0
	}
}

// exit ends the process without asking its libraries: a driver that hangs
// would keep it.
func exit(code int) {
	me, _ := syscall.GetCurrentProcess()
	_ = syscall.TerminateProcess(me, uint32(code))
	os.Exit(code)
}

// newPipe makes a pipe with more room than usual, so that a frame's
// operations go through at once.
func newPipe() (r, w *os.File, err error) {
	var from, to syscall.Handle
	if err := syscall.CreatePipe(&from, &to, nil, 64<<10); err != nil {
		return nil, nil, os.NewSyscallError("CreatePipe", err)
	}
	return os.NewFile(uintptr(from), "|0"), os.NewFile(uintptr(to), "|1"), nil
}

// tryWrite writes nothing: this kind of pipe would have the app wait if the
// helper hangs.
func tryWrite(*os.File, []byte) int { return 0 }

// inherit gives the process its ends of the pipes.
func inherit(c *exec.Cmd, in, out *os.File) string {
	hs := []syscall.Handle{syscall.Handle(in.Fd()), syscall.Handle(out.Fd())}
	for _, h := range hs {
		_ = syscall.SetHandleInformation(h, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT)
	}
	c.SysProcAttr.AdditionalInheritedHandles = hs
	return fmt.Sprintf("%d,%d", hs[0], hs[1])
}

func inherited(s string) (in, out *os.File, err error) {
	var a, b uintptr
	if _, err := fmt.Sscanf(s, "%d,%d", &a, &b); err != nil {
		return nil, nil, err
	}
	for _, h := range [...]uintptr{a, b} {
		_ = syscall.SetHandleInformation(syscall.Handle(h), syscall.HANDLE_FLAG_INHERIT, 0)
	}
	return os.NewFile(a, "orders"), os.NewFile(b, "answers"), nil
}

var (
	kernel32              = win32.NewDLL("kernel32.dll")
	createFileMapping     = kernel32.Proc("CreateFileMappingW")
	mapViewOfFile         = kernel32.Proc("MapViewOfFile")
	unmapViewOfFile       = kernel32.Proc("UnmapViewOfFile")
	setProcessInformation = kernel32.Proc("SetProcessInformation")

	user32            = win32.NewDLL("user32.dll")
	postThreadMessage = user32.Proc("PostThreadMessageW")
)

// showArrow tells Windows that the helper has started. For a program of the
// desktop it shows the busy pointer, all over the screen, until the program
// asks for a message or some seconds have passed, and the helper has no
// windows to ask for. So it sends itself one message and gets it.
func showArrow() {
	runtime.LockOSThread() // each thread has messages of its own
	defer runtime.UnlockOSThread()
	var m win32.Msg
	win32.PeekMessage(&m, 0, 0, 0, 0) // makes the queue
	if ok, _, _ := postThreadMessage.Call(uintptr(win32.GetCurrentThreadId()), 0, 0, 0); ok != 0 {
		_, _ = win32.GetMessage(&m, 0, 0, 0)
	}
}

// leaveAlone takes the busy pointer away, and keeps Windows 11 from slowing
// the helper down, as it does with processes that have no window on the
// screen.
func leaveAlone() {
	showArrow()
	if setProcessInformation.Find() != nil {
		return
	}
	const powerThrottling, speed = 4, 1
	state := struct{ Version, Control, State uint32 }{1, speed, 0}
	_, _, _ = setProcessInformation.Call(^uintptr(0), powerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
}

// memory is shared by the app and the helper.
type memory struct {
	h handle
	b []byte
}

func newMemory(n int) (*memory, error) {
	const readWrite = 4
	r, _, err := createFileMapping.Call(^uintptr(0), 0, readWrite, uintptr(uint64(n)>>32), uintptr(uint32(n)), 0)
	if r == 0 {
		return nil, os.NewSyscallError("CreateFileMapping", err)
	}
	return openMemory(handle(r), n)
}

// openMemory maps the memory. It has the handle from then on, also after an
// error.
func openMemory(h handle, n int) (*memory, error) {
	const readWrite = 6
	r, _, err := mapViewOfFile.Call(uintptr(h), readWrite, 0, 0, uintptr(n))
	if r == 0 {
		_ = win32.CloseHandle(h)
		return nil, os.NewSyscallError("MapViewOfFile", err)
	}
	return &memory{h, unsafe.Slice(win32.FromLParam[byte](r), n)}, nil
}

func (m *memory) bytes() []byte  { return m.b }
func (m *memory) handle() handle { return m.h }

func (m *memory) close() {
	_, _, _ = unmapViewOfFile.Call(uintptr(unsafe.Pointer(&m.b[0])))
	_ = win32.CloseHandle(m.h)
	m.b = nil
}
