//go:build windows

package crash

import (
	"errors"
	"os"
	"syscall"
)

// lockAfterOpen is false: the file is locked from the moment it is
// made, since claim cannot open it while Init's handle is open.
const lockAfterOpen = false

// errLive means the file belongs to a run that is still going.
var errLive = errors.New("crash: run is still going")

const errorSharingViolation syscall.Errno = 32

// lockOwn does nothing on Windows: holding the file open is the lock,
// because claim opens it with no sharing.
func lockOwn(*os.File) error { return nil }

// claim opens the .crash file at path for reading with no sharing, which
// fails while any process (a running copy, or the runtime's duplicate
// handle in it) has the file open, and keeps others out while it is open.
func claim(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, errorSharingViolation) {
			return nil, errLive
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
