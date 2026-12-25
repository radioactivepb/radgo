package service

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The Task Scheduler 2.0 COM interfaces (taskschd.h), as far as this
// package needs them. schtasks.exe prints a task's state in the system's
// language; these give numbers.

var (
	ole32    = win32.NewDLL("ole32.dll")
	oleaut32 = win32.NewDLL("oleaut32.dll")

	procCoCreateInstance = ole32.Proc("CoCreateInstance")
	procSysAllocString   = oleaut32.Proc("SysAllocString")
	procSysFreeString    = oleaut32.Proc("SysFreeString")
	procSysStringLen     = oleaut32.Proc("SysStringLen")

	clsidTaskScheduler = syscall.GUID{Data1: 0x0f87369f, Data2: 0xa4e5, Data3: 0x4cfc, Data4: [8]byte{0xbd, 0x3e, 0x73, 0xe6, 0x15, 0x45, 0x72, 0xdd}}
	iidITaskService    = syscall.GUID{Data1: 0x2faba4c7, Data2: 0x4da9, Data3: 0x4013, Data4: [8]byte{0x96, 0x97, 0x20, 0xcc, 0x3f, 0xd4, 0x0f, 0x85}}
)

// Method numbers in the vtables, after IUnknown and IDispatch.
const (
	comRelease = 2

	serviceGetFolder = 7
	serviceConnect   = 10

	folderGetTask      = 13
	folderDeleteTask   = 15
	folderRegisterTask = 16

	taskGetState      = 9
	taskRun           = 12
	taskGetLastResult = 16
	taskGetXML        = 20
	taskStop          = 23
)

const (
	taskStateDisabled = 1
	taskStateQueued   = 2
	taskStateReady    = 3
	taskStateRunning  = 4

	taskCreateOrUpdate        = 6
	taskLogonInteractiveToken = 3

	rpcEChangedMode = -2147417850 // 0x80010106
)

// variant is a VARIANT: 16 bytes on 32-bit Windows, 24 on 64-bit.
type variant struct {
	vt      uint16
	_, _, _ uint16
	_       [2]uintptr
}

// emptyVariant is VT_EMPTY, "not given". A global does not move, so its
// address may be passed as a uintptr.
var emptyVariant variant

// emptyArg is the words that pass an empty VARIANT by value: all of it on
// the stack on 386, a pointer to it on 64-bit Windows.
func emptyArg() []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return []uintptr{0, 0, 0, 0}
	}
	return []uintptr{uintptr(unsafe.Pointer(&emptyVariant))}
}

// comCall calls method n of the COM object obj.
//
//go:uintptrescapes
func comCall(obj unsafe.Pointer, n int, args ...uintptr) win32.HRESULT {
	vtbl := *(**[32]uintptr)(obj)
	all := append([]uintptr{uintptr(obj)}, args...)
	r, _, _ := syscall.SyscallN(vtbl[n], all...)
	return win32.HRESULT(int32(r))
}

func release(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, comRelease)
	}
}

type bstr struct{ p *uint16 }

func newBSTR(s string) (bstr, error) {
	u, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return bstr{}, err
	}
	var b bstr
	r, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(u)))
	*(*uintptr)(unsafe.Pointer(&b.p)) = r // C memory, not Go's
	if b.p == nil {
		return b, errors.New("service: SysAllocString: out of memory")
	}
	return b, nil
}

func (b bstr) arg() uintptr { return uintptr(unsafe.Pointer(b.p)) }
func (b bstr) free()        { procSysFreeString.Call(b.arg()) }

func (b bstr) String() string {
	n, _, _ := procSysStringLen.Call(b.arg())
	if b.p == nil || n == 0 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(b.p, int(n)))
}

// comErr maps a failed HRESULT.
func comErr(op string, h win32.HRESULT) error {
	if !h.Failed() {
		return nil
	}
	switch uint32(h) {
	case 0x80070002, 0x80070003: // file or path not found
		return ErrNotInstalled
	case 0x80070005: // access denied
		return fmt.Errorf("%w (%s: %v)", ErrNeedsElevation, op, h)
	}
	return fmt.Errorf("service: %s: %w", op, h)
}

// withTaskFolder runs f with the Task Scheduler's root folder, on a
// thread that has COM.
func withTaskFolder(f func(folder unsafe.Pointer) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := win32.CoInitializeEx(win32.COINIT_MULTITHREADED); {
	case err == nil:
		defer win32.CoUninitialize()
	case !errors.Is(err, win32.HRESULT(rpcEChangedMode)):
		return fmt.Errorf("service: CoInitializeEx: %w", err)
	}
	var svc unsafe.Pointer
	const clsctxInprocServer = 1
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidTaskScheduler)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidITaskService)), uintptr(unsafe.Pointer(&svc)))
	if err := comErr("creating the Task Scheduler", win32.HRESULT(int32(r))); err != nil {
		return err
	}
	defer release(svc)
	var args []uintptr
	for range 4 { // server, user, domain, password: this machine, as this user
		args = append(args, emptyArg()...)
	}
	if err := comErr("connecting to the Task Scheduler", comCall(svc, serviceConnect, args...)); err != nil {
		return err
	}
	root, err := newBSTR(`\`)
	if err != nil {
		return err
	}
	defer root.free()
	var folder unsafe.Pointer
	if err := comErr("opening the task folder", comCall(svc, serviceGetFolder, root.arg(), uintptr(unsafe.Pointer(&folder)))); err != nil {
		return err
	}
	defer release(folder)
	return f(folder)
}

// getTask returns the task name, or ErrNotInstalled. The caller releases it.
func getTask(folder unsafe.Pointer, name string) (unsafe.Pointer, error) {
	n, err := newBSTR(name)
	if err != nil {
		return nil, err
	}
	defer n.free()
	var task unsafe.Pointer
	if err := comErr("reading the task", comCall(folder, folderGetTask, n.arg(), uintptr(unsafe.Pointer(&task)))); err != nil {
		return nil, err
	}
	return task, nil
}

func registerTask(folder unsafe.Pointer, name, text string) error {
	n, err := newBSTR(name)
	if err != nil {
		return err
	}
	defer n.free()
	x, err := newBSTR(text)
	if err != nil {
		return err
	}
	defer x.free()
	var task unsafe.Pointer
	// &task goes into a slice, so it is pinned: a goroutine's stack, unlike
	// the heap, moves as it grows.
	var pin runtime.Pinner
	pin.Pin(&task)
	defer pin.Unpin()
	args := []uintptr{n.arg(), x.arg(), taskCreateOrUpdate}
	args = append(args, emptyArg()...) // user: the XML names it
	args = append(args, emptyArg()...) // password
	args = append(args, taskLogonInteractiveToken)
	args = append(args, emptyArg()...) // security descriptor
	args = append(args, uintptr(unsafe.Pointer(&task)))
	err = comErr("registering the task", comCall(folder, folderRegisterTask, args...))
	release(task)
	return err
}

func deleteTask(folder unsafe.Pointer, name string) error {
	n, err := newBSTR(name)
	if err != nil {
		return err
	}
	defer n.free()
	return comErr("deleting the task", comCall(folder, folderDeleteTask, n.arg(), 0))
}

func taskXMLText(task unsafe.Pointer) (string, error) {
	var b bstr
	if err := comErr("reading the task", comCall(task, taskGetXML, uintptr(unsafe.Pointer(&b.p)))); err != nil {
		return "", err
	}
	defer b.free()
	return b.String(), nil
}

// taskLong reads a LONG property (state, last result).
func taskLong(task unsafe.Pointer, n int) (int32, error) {
	var v int32
	err := comErr("reading the task", comCall(task, n, uintptr(unsafe.Pointer(&v))))
	return v, err
}

func runTask(task unsafe.Pointer) error {
	var running unsafe.Pointer
	var pin runtime.Pinner
	pin.Pin(&running) // as in registerTask
	defer pin.Unpin()
	args := append(emptyArg(), uintptr(unsafe.Pointer(&running)))
	err := comErr("starting the task", comCall(task, taskRun, args...))
	release(running)
	return err
}

// endTask ends the task's process.
func endTask(task unsafe.Pointer) error {
	return comErr("ending the task", comCall(task, taskStop, 0))
}
