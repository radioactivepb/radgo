package privilege

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// What programs with administrator rights share when they change files in
// Program Files: app/update's helper and app/install's setup for all users.

// privateSDDL names the owner too: with an administrator's token that can
// be the person, whose programs without administrator rights could then
// change the access list.
const privateSDDL = "O:BAD:P(A;;FA;;;BA)(A;;FA;;;SY)"

// CreatePrivate makes a new file that only administrators and the system
// can use, whatever the folder would give it, and opens it for writing.
func CreatePrivate(name string) (*os.File, error) {
	return openPrivate(name, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL)
}

// openPrivate opens name for writing and for nobody else meanwhile. A new
// file gets privateSDDL.
func openPrivate(name string, disposition, flags uint32) (*os.File, error) {
	sd, err := win32.SecurityDescriptorFromString(privateSDDL)
	if err != nil {
		return nil, err
	}
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	sa := &syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	h, err := syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, sa, disposition, flags, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

// LockName is the file LockProgram uses for the program at path.
func LockName(program string) string {
	return filepath.Join(filepath.Dir(program), "."+filepath.Base(program)+".update-lock")
}

// LockProgram keeps out, until unlock, others who want to replace the
// program at path, with a file beside it that only administrators can
// open. The file stays: anybody can open a file there for its attributes,
// and one that is deleted while such a handle is open blocks its name for
// as long, so every later update.
func LockProgram(program string) (unlock func(), err error) {
	f, err := openPrivate(LockName(program), syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

var (
	procMoveFileExW          = win32.NewDLL("kernel32.dll").Proc("MoveFileExW")
	procSetTokenInformation  = win32.NewDLL("advapi32.dll").Proc("SetTokenInformation")
	administratorsSID        = "S-1-5-32-544"
	tokenOwner               = uintptr(4)
	tokenAdjustDefault       = uint32(0x0080)
	moveFileDelayUntilReboot = uintptr(0x4)
)

// RemoveNowOrLater removes a file, or has Windows remove it at the next
// restart when it is in use: a program that still runs.
func RemoveNowOrLater(name string) error {
	err := os.Remove(name)
	if err == nil {
		return nil
	}
	p, perr := syscall.UTF16PtrFromString(name)
	if perr != nil {
		return perr
	}
	if r, _, _ := procMoveFileExW.Call(uintptr(unsafe.Pointer(p)), 0, moveFileDelayUntilReboot); r == 0 {
		return err
	}
	return nil
}

// OwnAsAdministrators makes administrators the owner of all that this
// process creates from now on. It is the default with administrator rights,
// but a policy can make it the person, who could then change the files
// without them.
func OwnAsAdministrators() error {
	sid, err := syscall.StringToSid(administratorsSID)
	if err != nil {
		return err
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	var t syscall.Token
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_QUERY|tokenAdjustDefault, &t); err != nil {
		return err
	}
	defer t.Close()
	r, _, err := procSetTokenInformation.Call(uintptr(t), tokenOwner, uintptr(unsafe.Pointer(&sid)), unsafe.Sizeof(sid))
	runtime.KeepAlive(sid)
	if r == 0 {
		return fmt.Errorf("SetTokenInformation: %w", err)
	}
	return nil
}
