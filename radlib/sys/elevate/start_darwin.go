package elevate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// startHooks are what start reads from the system, so tests can stand in
// a helper that needs no rights.
var startHooks = struct {
	check func(p string) error
	// launch asks the user and runs path, and returns our end of the
	// socket that is its stdin and stdout. It gives up without running
	// anything if ctx has ended by the time the user has answered.
	launch func(ctx context.Context, path string, args []string, prompt string) (*os.File, error)
	euid   int // what hello must report
}{
	check:  func(p string) error { return checkUnix(osUnixFS{}, p, false) },
	launch: launch,
}

func checkPath(p string) error { return checkUnix(osUnixFS{}, p, false) }

func checkFolder(p string) error { return checkUnixFolder(osUnixFS{}, p) }

func start(ctx context.Context, o *Options) (*Helper, error) {
	path := o.Path
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		path = exe
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if err := visiblePath(path); err != nil {
		return nil, err
	}
	if err := startHooks.check(path); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err // no prompt for a request already given up
	}
	type launched struct {
		f   *os.File
		err error
	}
	got := make(chan launched, 1)
	run := startHooks.launch
	go func() {
		f, err := run(ctx, path, append([]string{HelperArg}, o.Args...), o.Prompt)
		got <- launched{f, err}
	}()
	// macOS offers no way to take the password dialog down. When ctx
	// ends Start returns, and an answer that comes later starts nothing.
	var l launched
	select {
	case l = <-got:
	case <-ctx.Done():
		go func() {
			if l := <-got; l.f != nil { // it was starting just then
				dismiss(l.f, o.MaxMessage)
			}
		}()
		return nil, ctx.Err()
	}
	if l.err != nil {
		return nil, l.err
	}
	return meet(ctx, l.f, o.MaxMessage)
}

// meet waits for the hello of the helper at the other end of f.
func meet(ctx context.Context, f *os.File, max int) (*Helper, error) {
	type hello struct {
		h   *Helper
		err error
	}
	c := make(chan hello, 1)
	go func() {
		h, err := hail(f, max)
		c <- hello{h, err}
	}()
	select {
	case r := <-c:
		return r.h, r.err
	case <-ctx.Done():
		// The helper sees the end of the channel and exits; the first
		// frame, if it still comes, says which process to reap.
		go func() {
			if r := <-c; r.h != nil {
				r.h.Close()
			}
		}()
		shutWrite(f)
		return nil, ctx.Err()
	}
}

// dismiss ends a helper nobody waits for.
func dismiss(f *os.File, max int) {
	shutWrite(f)
	if h, err := hail(f, max); err == nil {
		h.Close()
	}
}

// hail reads the helper's hello and checks who it is. On an error the
// channel is closed, and with it the helper ends.
func hail(f *os.File, max int) (*Helper, error) {
	// The prompt is over, so the helper has to answer soon (SR0 I6).
	f.SetReadDeadline(time.Now().Add(helloTimeout))
	var pid int
	wait := func(timeout time.Duration) error {
		defer f.Close()
		return reap(pid, timeout)
	}
	h, err := handshake(f, sockWriter{f}, max, wait)
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		err = errors.New("elevate: the helper did not answer in time")
	case isClosed(err) || errors.Is(err, syscall.ECONNRESET):
		// Its process ID is unknown, so what is left of it in the
		// process table stays until this program exits.
		err = errors.New("elevate: the helper exited before answering")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	// The reader is waiting for the next frame by now, without a limit.
	f.SetReadDeadline(time.Time{})
	// The tool that starts the helper becomes it, so it is a child of
	// this process, and it says so itself. A process ID that is no child
	// of ours must never be waited for.
	if h.euid != startHooks.euid || !isChild(h.pid) {
		pidErr := fmt.Errorf("%w: hello from pid %d euid %d, which is not the helper started", errProtocol, h.pid, h.euid)
		h.breakSession(pidErr)
		close(h.quit)
		f.Close()
		return nil, pidErr
	}
	pid = h.pid
	return h, nil
}

// sockWriter is the sending half of the socket: closing it ends the
// helper's input and leaves what it still sends readable.
type sockWriter struct{ f *os.File }

func (s sockWriter) Write(p []byte) (int, error) { return s.f.Write(p) }
func (s sockWriter) Close() error                { return shutWrite(s.f) }

func (s sockWriter) SetWriteDeadline(t time.Time) error { return s.f.SetWriteDeadline(t) }

func shutWrite(f *os.File) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	if cerr := c.Control(func(fd uintptr) { err = syscall.Shutdown(int(fd), syscall.SHUT_WR) }); cerr != nil {
		return cerr
	}
	return err
}

// isChild reports whether pid is a child of this process that has not
// been waited for. It does not reap it.
func isChild(pid int) bool {
	const (
		pPID    = 1 // P_PID
		wNoHang = 0x1
		wExited = 0x4
		wNoWait = 0x20
	)
	if pid <= 1 {
		return false
	}
	lib, err := libSystem()
	if err != nil {
		return false
	}
	waitid, err := lib.Sym("waitid")
	if err != nil {
		return false
	}
	info := new([128]byte) // siginfo_t is 104 bytes
	f := new(ffi.Frame).Int(pPID).Int(uintptr(pid)).Ptr(unsafe.Pointer(info)).Int(wNoHang | wExited | wNoWait)
	return f.Call(waitid) == nil && int32(f.R0) == 0
}

// reap waits for the helper to exit, at most timeout, and returns its
// exit status. A helper that takes longer is reaped in the background.
func reap(pid int, timeout time.Duration) error {
	type exit struct {
		ws  syscall.WaitStatus
		err error
	}
	c := make(chan exit, 1)
	go func() {
		for {
			var ws syscall.WaitStatus
			_, err := syscall.Wait4(pid, &ws, 0, nil)
			if err != syscall.EINTR {
				c <- exit{ws, err}
				return
			}
		}
	}()
	select {
	case e := <-c:
		switch {
		case e.err != nil:
			return fmt.Errorf("elevate: waiting for the helper: %w", e.err)
		case e.ws.Signaled():
			return fmt.Errorf("elevate: the helper was ended by signal %d", e.ws.Signal())
		case e.ws.ExitStatus() != 0:
			return fmt.Errorf("elevate: the helper exited with status %d", e.ws.ExitStatus())
		}
		return nil
	case <-time.After(timeout):
		return errors.New("elevate: the helper did not exit in time")
	}
}

// --- Authorization Services ---

// authAPI are the functions of Security.framework that launch uses, and
// the C library's for the FILE it gets.
type authAPI struct {
	create, copyRights, execute, free uintptr
	fileno, fclose, environ           uintptr
}

// loadAuth looks the functions up at run time.
// AuthorizationExecuteWithPrivileges has been deprecated since macOS
// 10.7 and has no replacement that does without an installed, signed
// helper tool. Should a macOS release drop it, Start returns
// ErrUnsupported there and the program still runs.
var loadAuth = sync.OnceValues(func() (*authAPI, error) {
	sec, err := ffi.Open("/System/Library/Frameworks/Security.framework/Security", ffi.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	libc, err := libSystem()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	a := &authAPI{}
	for _, s := range []struct {
		lib  ffi.Library
		name string
		to   *uintptr
	}{
		{sec, "AuthorizationCreate", &a.create},
		{sec, "AuthorizationCopyRights", &a.copyRights},
		{sec, "AuthorizationExecuteWithPrivileges", &a.execute},
		{sec, "AuthorizationFree", &a.free},
		{libc, "fileno", &a.fileno},
		{libc, "fclose", &a.fclose},
		{libc, "_NSGetEnviron", &a.environ},
	} {
		if *s.to, err = s.lib.Sym(s.name); err != nil {
			return nil, fmt.Errorf("%w (no %s)", ErrUnsupported, s.name)
		}
	}
	return a, nil
})

// <Security/Authorization.h>
const (
	authInteractionAllowed = 1 << 0
	authExtendRights       = 1 << 1
	authDestroyRights      = 1 << 3
	authPreAuthorize       = 1 << 4

	authSuccess               = 0
	authDenied                = -60005
	authCanceled              = -60006
	authInteractionNotAllowed = -60007
	authToolExecuteFailure    = -60031
)

// authItem is AuthorizationItem, authItems AuthorizationItemSet.
type authItem struct {
	name   *byte
	length uintptr
	value  *byte
	flags  uint32
}

type authItems struct {
	count uint32
	items *authItem
}

func authError(what string, status int32) error {
	switch status {
	case authCanceled:
		return ErrCancelled
	case authDenied:
		return ErrDenied
	case authInteractionNotAllowed:
		return fmt.Errorf("%w: no dialog can be shown in this session", ErrDenied)
	}
	return fmt.Errorf("elevate: %s: status %d", what, status)
}

// launch shows the password dialog and runs path as root.
func launch(ctx context.Context, path string, args []string, prompt string) (*os.File, error) {
	api, err := loadAuth()
	if err != nil {
		return nil, err
	}
	cpath, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	argv := make([]*byte, len(args)+1) // without argv[0], ends with NULL
	for i, a := range args {
		if argv[i], err = syscall.BytePtrFromString(a); err != nil {
			return nil, err
		}
	}
	right, _ := syscall.BytePtrFromString("system.privilege.admin")
	promptKey, _ := syscall.BytePtrFromString("prompt")
	rights := &authItems{1, &authItem{name: right}}
	env := &authItems{}
	if prompt != "" {
		b := []byte(prompt)
		env = &authItems{1, &authItem{name: promptKey, length: uintptr(len(b)), value: &b[0]}}
	}
	// C follows pointers inside these: they stay where they are.
	var pin runtime.Pinner
	defer pin.Unpin()
	for _, p := range []any{cpath, right, promptKey, rights, rights.items, env} {
		pin.Pin(p)
	}
	if env.items != nil {
		pin.Pin(env.items)
		pin.Pin(env.items.value)
	}
	pin.Pin(&argv[0])
	for _, a := range argv[:len(args)] {
		pin.Pin(a)
	}

	auth := new(uintptr) // AuthorizationRef
	f := new(ffi.Frame).Int(0).Int(0).Int(0).Ptr(unsafe.Pointer(auth))
	if err := f.Call(api.create); err != nil {
		return nil, err
	}
	if s := int32(f.R0); s != authSuccess {
		return nil, authError("AuthorizationCreate", s)
	}
	// The rights end here, whatever happens: the next Start asks again.
	defer ffi.Call(api.free, *auth, authDestroyRights)

	// The dialog. It is asked for apart from running the helper, so a
	// request given up meanwhile runs nothing.
	f = new(ffi.Frame).Int(*auth).Ptr(unsafe.Pointer(rights)).Ptr(unsafe.Pointer(env)).
		Int(authInteractionAllowed | authExtendRights | authPreAuthorize).Int(0)
	if err := f.Call(api.copyRights); err != nil {
		return nil, err
	}
	if s := int32(f.R0); s != authSuccess {
		return nil, authError("AuthorizationCopyRights", s)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The dialog may have been open for hours.
	if err := checkUnix(osUnixFS{}, path, false); err != nil {
		return nil, err
	}

	pipe := new(uintptr) // FILE *
	f = new(ffi.Frame).Int(*auth).Ptr(unsafe.Pointer(cpath)).Int(0).
		Ptr(unsafe.Pointer(&argv[0])).Ptr(unsafe.Pointer(pipe))
	// It makes a socket pair that other programs we start would inherit.
	// The read half of the lock keeps their forks out and lets the app
	// go on opening files and sockets; one that slips into the helper is
	// closed by its restart.
	syscall.ForkLock.RLock()
	err = api.cleanEnviron(func() error { return f.Call(api.execute) })
	fd := -1
	var dupErr error
	if s := int32(f.R0); err == nil && s == authSuccess && *pipe != 0 {
		if fd, dupErr = syscall.Dup(int(int32(ffi.Call(api.fileno, *pipe)))); dupErr == nil {
			syscall.CloseOnExec(fd)
		}
		ffi.Call(api.fclose, *pipe)
	}
	syscall.ForkLock.RUnlock()
	switch s := int32(f.R0); {
	case err != nil:
		return nil, err
	case s == authToolExecuteFailure:
		return nil, errors.New("elevate: macOS could not run the helper")
	case s != authSuccess:
		return nil, authError("AuthorizationExecuteWithPrivileges", s)
	case dupErr != nil:
		return nil, dupErr
	case fd < 0:
		return nil, errors.New("elevate: macOS gave no channel to the helper")
	}
	return socketFile(fd)
}

// cleanEnviron calls run with C's environ holding only baseEnv. The
// helper inherits environ, and is root before any code of ours can run:
// the C library would act on what a hostile program set for this one
// (MallocStackLogging loads a framework and writes files), and the Go
// runtime on GODEBUG. macOS itself only removes DYLD_*. os.Unsetenv does
// not change environ in a program without cgo. Other C code in the
// process sees the short environment for as long; Go code does not.
func (a *authAPI) cleanEnviron(run func() error) error {
	env := baseEnv()
	list := make([]*byte, len(env)+1) // ends with NULL
	var pin runtime.Pinner
	defer pin.Unpin()
	for i, e := range env {
		p, err := syscall.BytePtrFromString(e)
		if err != nil {
			return err
		}
		pin.Pin(p)
		list[i] = p
	}
	pin.Pin(&list[0])
	at := ffi.Call(a.environ) // char ***
	if at == 0 {
		return errors.New("elevate: no environ")
	}
	// C's memory, so not a pointer Go knows of.
	environ := *(**uintptr)(unsafe.Pointer(&at))
	environMu.Lock()
	defer environMu.Unlock()
	old := *environ
	*environ = uintptr(unsafe.Pointer(&list[0]))
	defer func() { *environ = old }()
	return run()
}

// environMu keeps two Starts from restoring each other's environ.
var environMu sync.Mutex

// socketFile makes fd, a socket, a file whose reads can have a deadline
// and end when it is closed.
func socketFile(fd int) (*os.File, error) {
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "elevate-channel"), nil
}

var _ io.WriteCloser = sockWriter{}
