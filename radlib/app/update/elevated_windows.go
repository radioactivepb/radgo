package update

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// openSelf opens the running program and checks that the file at its path
// is still the one Windows started: a running program can be renamed, and
// QueryFullProcessImageName then gives the new name.
func openSelf() (*os.File, string, error) {
	name, err := resolvedSelf()
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, "", err
	}
	const currentProcess = ^win32.Handle(0)
	image, err := win32.QueryFullProcessImageName(currentProcess, 0)
	if err == nil && !strings.EqualFold(image, name) {
		err = errors.New("the program was replaced since it started")
	}
	if err != nil {
		f.Close()
		return nil, "", err
	}
	return f, name, nil
}

// lockTarget keeps a second helper out until unlock, with a file beside the
// program that only administrators can open. The file stays: anybody can
// open a file here for its attributes, and one that is deleted while such a
// handle is open blocks its name for as long, so every later update.
func lockTarget(name string) (unlock func(), err error) {
	f, err := openPrivate(filepath.Join(filepath.Dir(name), "."+filepath.Base(name)+".update-lock"),
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

// createPrivate makes a new file that only administrators and the system
// can use, whatever the folder would give it.
func createPrivate(name string) (*os.File, error) {
	return openPrivate(name, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL)
}

// privateSDDL names the owner too: with an administrator's token that is
// otherwise the person, whose programs without administrator rights could
// then change the access list.
const privateSDDL = "O:BAD:P(A;;FA;;;BA)(A;;FA;;;SY)"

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

var procSetNamedSecurityInfoW = win32.NewDLL("advapi32.dll").Proc("SetNamedSecurityInfoW")

func openToOthers(*os.File, fs.FileInfo) error { return nil } // publish does it

// publish gives the file the access list that new files in its folder get,
// in place of createPrivate's.
func publish(name string) error {
	const seFileObject, daclInfo, unprotectedDACL = 1, 0x4, 0x20000000
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	// An ACL without entries: Windows adds the inherited ones.
	empty := [2]uint32{2 | 8<<16, 0} // ACL_REVISION, AclSize 8, no entries
	r, _, _ := procSetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(p)), seFileObject, daclInfo|unprotectedDACL,
		0, 0, uintptr(unsafe.Pointer(&empty)), 0)
	if r != 0 {
		return &fs.PathError{Op: "set access list", Path: name, Err: syscall.Errno(r)}
	}
	return nil
}

var procMoveFileExW = win32.NewDLL("kernel32.dll").Proc("MoveFileExW")

// removeOld removes the program that was moved aside. It still runs, this
// process included, so Windows removes it at the next restart.
func removeOld(name string) {
	const delayUntilReboot = 0x4
	if os.Remove(name) == nil {
		return
	}
	if p, err := syscall.UTF16PtrFromString(name); err == nil {
		procMoveFileExW.Call(uintptr(unsafe.Pointer(p)), 0, delayUntilReboot)
	}
}
