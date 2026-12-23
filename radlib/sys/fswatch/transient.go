package fswatch

import (
	"os"
	"time"
)

// Opening a directory can fail for a moment on Windows: right after a
// rename, a virus scanner or the indexer may hold the directory open
// without sharing (ERROR_SHARING_VIOLATION), and a directory being
// deleted cannot be opened until the last handle on it closes
// (ERROR_ACCESS_DENIED). Such an error is tried again a few times before
// it is reported (#563). Elsewhere no error is transient.

// transientDelays are the pauses between tries of an operation that
// failed with a transient error: about 150 ms in all.
var transientDelays = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond}

// isTransient is transient, a variable so that tests on other systems can
// treat errors as Windows does.
var isTransient = transient

// retryTransient runs op, and again after each of transientDelays while
// it fails with a transient error. It returns op's last error.
func retryTransient(op func() error) error {
	err := op()
	for _, d := range transientDelays {
		if err == nil || !isTransient(err) {
			break
		}
		time.Sleep(d)
		err = op()
	}
	return err
}

// readDir is listDir (os.ReadDir outside Windows), tried again on a
// transient error.
func readDir(path string) ([]os.DirEntry, error) {
	var des []os.DirEntry
	err := retryTransient(func() (err error) {
		des, err = listDir(path)
		return err
	})
	return des, err
}
