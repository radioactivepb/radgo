package privilege

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// What programs with administrator rights share when they replace files in
// Program Files.
//
// A folder there lets every user list it, and with that open each file in
// it for its attributes, whatever the file's own access list says. Such a
// handle is enough for an oplock, which makes a rename or a delete of the
// file wait for as long as its owner likes (tried on Windows Server 2025).
// So a file that must go into place without waiting is made in a private
// folder, which users cannot list, and gets its access list there.

// The owner is named too: with an administrator's token that can be the
// person, whose programs without administrator rights could then change
// the access list.
const (
	privateFile   = "O:BAD:P(A;;FA;;;BA)(A;;FA;;;SY)"
	privateFolder = "O:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
)

// withPrivate calls f with security attributes for a new file or folder.
func withPrivate(sddl, name string, f func(name *uint16, sa *syscall.SecurityAttributes) error) error {
	sd, err := win32.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	sa := &syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	err = f(p, sa)
	runtime.KeepAlive(sd)
	return err
}

// MkdirPrivate makes a new folder that only administrators and the system
// can use, with all that is made in it.
func MkdirPrivate(name string) error {
	return withPrivate(privateFolder, name, func(p *uint16, sa *syscall.SecurityAttributes) error {
		if err := syscall.CreateDirectory(p, sa); err != nil {
			return &fs.PathError{Op: "mkdir", Path: name, Err: err}
		}
		return nil
	})
}

// CreatePrivate makes a new file that only administrators and the system
// can use and opens it for writing, for nobody else meanwhile.
func CreatePrivate(name string) (*os.File, error) {
	h, err := openPrivate(name, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

func openPrivate(name string, disposition, flags uint32) (h syscall.Handle, err error) {
	err = withPrivate(privateFile, name, func(p *uint16, sa *syscall.SecurityAttributes) error {
		if h, err = syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, sa, disposition, flags, 0); err != nil {
			return &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return nil
	})
	return h, err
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
	h, err := openPrivate(LockName(program), syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	return func() { syscall.CloseHandle(h) }, nil
}

var (
	advapi32             = win32.NewDLL("advapi32.dll")
	procGetFileSecurityW = advapi32.Proc("GetFileSecurityW")
	procSetFileSecurityW = advapi32.Proc("SetFileSecurityW")
	procMoveFileExW      = win32.NewDLL("kernel32.dll").Proc("MoveFileExW")
)

const daclInformation = 0x4 // DACL_SECURITY_INFORMATION

// AccessList reads the access list of the file at name, for
// SetAccessList.
func AccessList(name string) ([]byte, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	var n uint32
	procGetFileSecurityW.Call(uintptr(unsafe.Pointer(p)), daclInformation, 0, 0, uintptr(unsafe.Pointer(&n)))
	b := make([]byte, max(n, 64))
	r, _, err := procGetFileSecurityW.Call(uintptr(unsafe.Pointer(p)), daclInformation, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, &fs.PathError{Op: "read access list", Path: name, Err: err}
	}
	return b, nil
}

// SetAccessList gives the file at name a list that AccessList read. It
// copies the entries as they are, inherited ones too, and takes nothing
// from the folder that the file is in now.
func SetAccessList(name string, list []byte) error {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r, _, err := procSetFileSecurityW.Call(uintptr(unsafe.Pointer(p)), daclInformation, uintptr(unsafe.Pointer(&list[0])))
	if r == 0 {
		return &fs.PathError{Op: "set access list", Path: name, Err: err}
	}
	return nil
}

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
	const delayUntilReboot = 0x4
	if r, _, _ := procMoveFileExW.Call(uintptr(unsafe.Pointer(p)), 0, delayUntilReboot); r == 0 {
		return err
	}
	return nil
}
