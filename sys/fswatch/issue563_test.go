//go:build unix || windows

package fswatch

import (
	"errors"
	"io/fs"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// #563: on Windows, opening a directory right after it was renamed failed
// for a moment with ERROR_SHARING_VIOLATION (a virus scanner or the indexer
// held it), and the watcher reported that on Errors. Such errors, and
// ERROR_ACCESS_DENIED of a directory being deleted, are now tried again.

func TestIssue563WinTransient(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{winErrorSharingViolation, true},
		{&fs.PathError{Op: "open", Path: `C:\x\b`, Err: winErrorSharingViolation}, true},
		{&fs.PathError{Op: "open", Path: `C:\x\b`, Err: winErrorAccessDenied}, true},
		{&fs.PathError{Op: "open", Path: `C:\x\b`, Err: syscall.Errno(2)}, false}, // ERROR_FILE_NOT_FOUND
		{&fs.PathError{Op: "open", Path: `C:\x\b`, Err: syscall.Errno(3)}, false}, // ERROR_PATH_NOT_FOUND
		{errors.New("sharing violation"), false},
		{nil, false},
	} {
		if got := winTransient(c.err); got != c.want {
			t.Errorf("winTransient(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestIssue563RetryTransient(t *testing.T) {
	saved, savedDelays := isTransient, transientDelays
	t.Cleanup(func() { isTransient, transientDelays = saved, savedDelays })
	isTransient = winTransient // as on Windows
	transientDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

	busy := &fs.PathError{Op: "open", Path: `C:\x\b`, Err: winErrorSharingViolation}
	calls := 0
	failTimes := func(n int, err error) func() error {
		calls = 0
		return func() error {
			calls++
			if calls <= n {
				return err
			}
			return nil
		}
	}
	if err := retryTransient(failTimes(2, busy)); err != nil || calls != 3 {
		t.Errorf("busy twice: err %v after %d calls, want nil after 3", err, calls)
	}
	if err := retryTransient(failTimes(10, busy)); !errors.Is(err, winErrorSharingViolation) || calls != 4 {
		t.Errorf("busy throughout: err %v after %d calls, want the sharing violation after 4", err, calls)
	}
	gone := &fs.PathError{Op: "open", Path: `C:\x\b`, Err: fs.ErrNotExist}
	if err := retryTransient(failTimes(10, gone)); err != gone || calls != 1 {
		t.Errorf("not found: err %v after %d calls, want it at once", err, calls)
	}
	if err := retryTransient(failTimes(0, nil)); err != nil || calls != 1 {
		t.Errorf("success: err %v after %d calls", err, calls)
	}
}

// Off Windows nothing is retried.
func TestIssue563NotTransientHere(t *testing.T) {
	want := runtime.GOOS == "windows"
	if got := transient(&fs.PathError{Op: "open", Path: "b", Err: winErrorSharingViolation}); got != want {
		t.Errorf("transient(ERROR_SHARING_VIOLATION) = %v on %s, want %v", got, runtime.GOOS, want)
	}
}
