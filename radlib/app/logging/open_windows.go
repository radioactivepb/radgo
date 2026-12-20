//go:build windows

package logging

import (
	"io/fs"
	"os"
	"syscall"
)

// openAppend opens path for appending, creating it if create is set
// (failing with fs.ErrExist if it exists). Unlike os.OpenFile it shares
// delete access, so that another File (or process) on the same path can
// rename the log to name.1 while this one still has it open: os.OpenFile
// would make that rename fail with a sharing violation. This handle then
// follows the file to name.1 until Write notices the new file at path.
func openAppend(path string, create bool, perm fs.FileMode) (*os.File, error) {
	u, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	// What os.OpenFile asks for with O_WRONLY|O_APPEND: every write
	// right but FILE_WRITE_DATA, so that each write goes to the end.
	const (
		fileWriteEA         = 0x10
		standardRightsWrite = 0x20000 // READ_CONTROL
		access              = syscall.FILE_APPEND_DATA | syscall.FILE_WRITE_ATTRIBUTES | fileWriteEA |
			standardRightsWrite | syscall.SYNCHRONIZE
		share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	)
	mode := uint32(syscall.OPEN_EXISTING)
	attrs := uint32(syscall.FILE_ATTRIBUTE_NORMAL)
	if create {
		mode = syscall.CREATE_NEW
		if perm&0o200 == 0 {
			attrs = syscall.FILE_ATTRIBUTE_READONLY
		}
	}
	h, err := syscall.CreateFile(u, access, share, nil, mode, attrs, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
