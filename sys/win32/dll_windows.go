//go:build windows

package win32

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

// ErrProcNotFound is returned by wrappers whose function is missing from
// the running Windows version.
var ErrProcNotFound = errors.New("win32: procedure not found")

const loadLibrarySearchSystem32 = 0x00000800

var (
	kernel32Sys           = syscall.MustLoadDLL("kernel32.dll") // always loaded in every process
	procLoadLibraryExW    = kernel32Sys.MustFindProc("LoadLibraryExW")
	procGetProcAddressSys = kernel32Sys.MustFindProc("GetProcAddress")
)

// DLL is a system DLL loaded on first use from the System32 folder.
// Safe for concurrent use.
type DLL struct {
	Name string

	once sync.Once
	h    uintptr
	err  error
}

// NewDLL returns a DLL that loads name from System32 when first needed.
func NewDLL(name string) *DLL { return &DLL{Name: name} }

// Load loads the DLL if it is not loaded yet.
func (d *DLL) Load() error {
	d.once.Do(func() {
		p, err := syscall.UTF16PtrFromString(d.Name)
		if err != nil {
			d.err = err
			return
		}
		h, _, e := procLoadLibraryExW.Call(uintptr(unsafe.Pointer(p)), 0, loadLibrarySearchSystem32)
		if h == 0 {
			d.err = &DLLError{Name: d.Name, Err: e}
			return
		}
		d.h = h
	})
	return d.err
}

// Proc returns a procedure of the DLL, looked up on first use.
func (d *DLL) Proc(name string) *Proc { return &Proc{dll: d, Name: name} }

// DLLError reports a DLL that could not be loaded.
type DLLError struct {
	Name string
	Err  error
}

// Error returns the DLL's name and the reason it did not load.
func (e *DLLError) Error() string { return "win32: load " + e.Name + ": " + e.Err.Error() }

// Unwrap returns the loader's error (a syscall.Errno).
func (e *DLLError) Unwrap() error { return e.Err }

// Proc is a function in a DLL. Safe for concurrent use.
type Proc struct {
	dll  *DLL
	Name string

	once sync.Once
	addr uintptr
	err  error
}

// Find loads the DLL and looks the function up. It returns an error
// matching ErrProcNotFound when the function does not exist.
func (p *Proc) Find() error {
	p.once.Do(func() {
		if err := p.dll.Load(); err != nil {
			p.err = err
			return
		}
		name, err := syscall.BytePtrFromString(p.Name)
		if err != nil {
			p.err = err
			return
		}
		a, _, _ := procGetProcAddressSys.Call(p.dll.h, uintptr(unsafe.Pointer(name)))
		if a == 0 {
			p.err = &procError{dll: p.dll.Name, name: p.Name}
			return
		}
		p.addr = a
	})
	return p.err
}

type procError struct{ dll, name string }

func (e *procError) Error() string   { return "win32: " + e.dll + "!" + e.name + " not found" }
func (e *procError) Is(t error) bool { return t == ErrProcNotFound }

// Addr returns the function's address, or 0 if Find fails.
func (p *Proc) Addr() uintptr {
	if p.Find() != nil {
		return 0
	}
	return p.addr
}

// Call calls the function. err is the thread's last error after the call
// (GetLastError), which is only meaningful when the function's result
// says it failed; it is a Find error if the function is missing, and
// then r1 and r2 are zero.
//
// As with syscall.Proc.Call, a pointer may be passed converted to uintptr
// in the argument list itself (uintptr(unsafe.Pointer(&x))): Call is
// marked //go:uintptrescapes, so x is put on the heap and kept alive until
// Call returns. Converting earlier and passing the uintptr variable is not
// safe.
//
//go:uintptrescapes
func (p *Proc) Call(args ...uintptr) (r1, r2 uintptr, err error) {
	if err := p.Find(); err != nil {
		return 0, 0, err
	}
	r1, r2, e := syscall.SyscallN(p.addr, args...)
	return r1, r2, e
}

// lastErr turns the Errno a failed call left into an error, so a failure
// that did not set one still reads as a failure.
func lastErr(err error) error {
	if e, ok := err.(syscall.Errno); ok && e == 0 {
		return syscall.EINVAL
	}
	return err
}

var (
	user32   = NewDLL("user32.dll")
	gdi32    = NewDLL("gdi32.dll")
	kernel32 = NewDLL("kernel32.dll")
	imm32    = NewDLL("imm32.dll")
	dwmapi   = NewDLL("dwmapi.dll")
	comdlg32 = NewDLL("comdlg32.dll")
	shell32  = NewDLL("shell32.dll")
	ole32    = NewDLL("ole32.dll")
	advapi32 = NewDLL("advapi32.dll")
)
