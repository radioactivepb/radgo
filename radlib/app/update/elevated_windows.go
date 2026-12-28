package update

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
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

func lockTarget(name string) (unlock func(), err error) { return privilege.LockProgram(name) }

func createPrivate(name string) (*os.File, error) { return privilege.CreatePrivate(name) }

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

// removeOld removes the program that was moved aside. It still runs, this
// process included, so Windows removes it at the next restart.
func removeOld(name string) { privilege.RemoveNowOrLater(name) }
