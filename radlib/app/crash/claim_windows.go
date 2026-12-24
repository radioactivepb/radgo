//go:build windows

package crash

import (
	"errors"
	"os"
	"syscall"
	"time"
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

// removeWait is how long removeFile waits for another to let go of a
// file, and deniedWait how long when Windows only says access is denied,
// which a file that another is deleting at the same moment does too.
const (
	removeWait = 2 * time.Second
	deniedWait = 200 * time.Millisecond
)

// removeFile is os.Remove, but tries again while the file is open
// elsewhere. A second copy of the program that starts while this one
// closes holds the run's file for a moment, to see whether it crashed
// (claim), and then removes it too; Windows deletes no file that is open.
func removeFile(path string) error {
	start := time.Now()
	for d := time.Millisecond; ; d = min(2*d, 50*time.Millisecond) {
		err := os.Remove(path)
		var wait time.Duration
		switch {
		case errors.Is(err, errorSharingViolation):
			wait = removeWait
		case errors.Is(err, syscall.ERROR_ACCESS_DENIED):
			wait = deniedWait
		}
		if time.Since(start) >= wait {
			return err
		}
		time.Sleep(d)
	}
}
