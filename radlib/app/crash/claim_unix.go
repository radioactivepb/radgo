//go:build unix && !aix && (!solaris || illumos)

package crash

import (
	"errors"
	"os"
	"syscall"
)

// lockAfterOpen: flock locks a file already open, so Init makes the
// file under another name and renames it once it is locked.
const lockAfterOpen = true

// errLive means the file belongs to a run that is still going.
var errLive = errors.New("crash: run is still going")

// lockOwn locks the run's own file for as long as the process (or the
// runtime's duplicate of the descriptor) has it open.
func lockOwn(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// claim opens the .crash file at path for reading if no running process
// holds it, and keeps others from claiming it while it is open.
func claim(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errLive
		}
		return nil, err
	}
	return f, nil
}

// removeFile is os.Remove: an open file can be removed here.
func removeFile(path string) error { return os.Remove(path) }
