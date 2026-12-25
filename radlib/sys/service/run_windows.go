package service

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32 = win32.NewDLL("kernel32.dll")

	procCreateToolhelp32Snapshot = kernel32.Proc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = kernel32.Proc("Process32FirstW")
	procProcess32NextW           = kernel32.Proc("Process32NextW")
	procProcessIDToSessionID     = kernel32.Proc("ProcessIdToSessionId")
	procCloseHandle              = kernel32.Proc("CloseHandle")

	procStartServiceCtrlDispatcherW  = advapi32.Proc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerEx = advapi32.Proc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus             = advapi32.Proc("SetServiceStatus")
)

// isWindowsService reports whether the SCM started this process: its
// parent is services.exe in session 0. The .NET runtime and
// x/sys/windows/svc decide the same way; asking the dispatcher instead
// can block when the process is not a service.
var isWindowsService = sync.OnceValue(func() bool {
	const th32csSnapProcess = 0x2
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return false
	}
	defer procCloseHandle.Call(snap)
	self := uint32(os.Getpid())
	var parent uint32
	names := map[uint32]string{}
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&e))) {
		if e.ProcessID == self {
			parent = e.ParentProcessID
		}
		names[e.ProcessID] = syscall.UTF16ToString(e.ExeFile[:])
	}
	if parent == 0 || !strings.EqualFold(names[parent], "services.exe") {
		return false
	}
	var session uint32
	r, _, _ := procProcessIDToSessionID.Call(uintptr(parent), uintptr(unsafe.Pointer(&session)))
	return r != 0 && session == 0
})

func consoleRun(main func(context.Context, *Notifier) error, o *RunOptions) error {
	stopReq, reloadReq, done := watchTaskEvents(o.OnReload != nil)
	defer done()
	return runRequests(main, o, &Notifier{}, []os.Signal{os.Interrupt, syscall.SIGTERM}, nil, stopReq, reloadReq)
}

func run(main func(context.Context, *Notifier) error, o *RunOptions) error {
	if !isWindowsService() {
		return consoleRun(main, o)
	}
	if dir := os.Getenv(winWorkDirEnv); dir != "" {
		os.Unsetenv(winWorkDirEnv)
		os.Chdir(dir)
	}
	s := &winService{main: main, o: o, reloadc: make(chan struct{}, 1)}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	if !current.swap(nil, s) {
		return errors.New("service: Run is already running")
	}
	defer current.swap(s, nil)
	callbacks()

	errc := make(chan error, 1)
	go func() {
		// The dispatcher keeps this thread until the service stops.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		empty := new([1]uint16)
		table := new([2]serviceTableEntry)
		table[0] = serviceTableEntry{ServiceName: &empty[0], ServiceProc: serviceMainCB}
		r, _, err := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
		runtime.KeepAlive(empty)
		runtime.KeepAlive(table)
		if r == 0 {
			errc <- err
			return
		}
		errc <- nil
	}()
	if err := <-errc; err != nil {
		if errors.Is(err, syscall.Errno(errFailedServiceControllerConnect)) {
			return consoleRun(main, o)
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// current is the service Run is running; the SCM callbacks find it here.
var current currentService

type currentService struct {
	mu sync.Mutex
	s  *winService
}

func (c *currentService) swap(old, s *winService) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s != old {
		return false
	}
	c.s = s
	return true
}

func (c *currentService) load() *winService {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s
}

var (
	callbackOnce  sync.Once
	serviceMainCB uintptr
	handlerCB     uintptr
)

// callbacks makes the two SCM callbacks, once per process: Windows Go
// programs can make only a limited number of them.
func callbacks() {
	callbackOnce.Do(func() {
		serviceMainCB = syscall.NewCallback(serviceMain)
		handlerCB = syscall.NewCallback(ctlHandler)
	})
}

// winService is the state shared by Run and the SCM callbacks, which run
// on threads the SCM creates.
type winService struct {
	main    func(context.Context, *Notifier) error
	o       *RunOptions
	ctx     context.Context
	cancel  context.CancelFunc
	reloadc chan struct{}

	mu     sync.Mutex
	err    error   // main's result
	handle uintptr // SERVICE_STATUS_HANDLE
	status serviceStatus
}

// set reports a state to the SCM; wait is the wait hint of a pending
// state.
func (s *winService) set(state uint32, wait time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setLocked(state, wait)
}

func (s *winService) setLocked(state uint32, wait time.Duration) error {
	st := &s.status
	if st.CurrentState == serviceStopped && st.ServiceType != 0 {
		return nil // nothing after SERVICE_STOPPED
	}
	st.ServiceType = serviceWin32OwnProcess
	if state == serviceStartPending || state == serviceStopPending {
		if st.CurrentState == state {
			st.CheckPoint++
		} else {
			st.CheckPoint = 1
		}
		st.WaitHint = uint32(wait / time.Millisecond)
	} else {
		st.CheckPoint, st.WaitHint = 0, 0
	}
	st.CurrentState = state
	st.ControlsAccepted = 0
	if state == serviceRunning {
		st.ControlsAccepted = serviceAcceptStop | serviceAcceptShutdown
		if s.o.OnReload != nil {
			st.ControlsAccepted |= serviceAcceptParamChange
		}
	}
	r, _, err := procSetServiceStatus.Call(s.handle, uintptr(unsafe.Pointer(st)))
	if r == 0 {
		return err
	}
	return nil
}

// serviceMain is ServiceMain, called on a thread the dispatcher makes.
// It runs main and returns once it has reported SERVICE_STOPPED.
func serviceMain(argc uint32, argv uintptr) uintptr {
	s := current.load()
	if s == nil {
		return 0
	}
	empty := new([1]uint16)
	h, _, _ := procRegisterServiceCtrlHandlerEx.Call(uintptr(unsafe.Pointer(&empty[0])), handlerCB, 0)
	runtime.KeepAlive(empty)
	if h == 0 {
		s.mu.Lock()
		s.err = errors.New("service: RegisterServiceCtrlHandlerEx failed")
		s.mu.Unlock()
		return 0
	}
	s.mu.Lock()
	s.handle = h
	s.setLocked(serviceStartPending, 30*time.Second)
	s.mu.Unlock()

	n := &Notifier{b: winBackend{s}, managed: true}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-s.reloadc:
				if s.ctx.Err() == nil && s.o.OnReload != nil {
					n.reload(s.o.OnReload)
				}
			case <-s.ctx.Done():
				n.beginStop(s.o.StopTimeout)
				return
			case <-done:
				return
			}
		}
	}()
	if !s.o.ManualReady {
		n.Ready()
	}
	err := stopResult(s.ctx, s.main(s.ctx, n))
	close(done)
	wg.Wait()

	s.mu.Lock()
	s.err = err
	if err != nil {
		// A service-specific exit code: the SCM counts it as a failure
		// and runs the recovery actions.
		s.status.Win32ExitCode = errServiceSpecificError
		s.status.ServiceSpecificExitCode = 1
	}
	s.setLocked(serviceStopped, 0)
	s.mu.Unlock()
	s.cancel()
	return 0
}

// ctlHandler is HandlerEx, called on the dispatcher's thread. It must
// return quickly.
func ctlHandler(ctl, eventType uint32, eventData, context uintptr) uintptr {
	s := current.load()
	if s == nil {
		return errCallNotImplemented
	}
	switch ctl {
	case serviceControlStop, serviceControlShutdown:
		s.cancel() // serviceMain's goroutine reports STOP_PENDING
		return 0
	case serviceControlParamChange:
		if s.o.OnReload == nil {
			return errCallNotImplemented
		}
		select {
		case s.reloadc <- struct{}{}:
		default:
		}
		return 0
	case serviceControlInterrogate:
		return 0
	}
	return errCallNotImplemented
}

// winBackend reports a Notifier's calls to the SCM.
type winBackend struct{ s *winService }

func (b winBackend) ready() error        { return b.s.set(serviceRunning, 0) }
func (b winBackend) status(string) error { return nil }
func (b winBackend) watchdog() error     { return nil }
func (b winBackend) reloading() error    { return nil }
func (b winBackend) stopping() error {
	return b.s.set(serviceStopPending, b.s.o.StopTimeout)
}

func (b winBackend) extendTimeout(d time.Duration) error {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if st := b.s.status.CurrentState; st == serviceStartPending || st == serviceStopPending {
		return b.s.setLocked(st, d)
	}
	return nil
}
