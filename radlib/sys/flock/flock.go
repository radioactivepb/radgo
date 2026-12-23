// Package flock takes advisory locks on files, shared between processes:
// a shared lock for readers, an exclusive lock for one writer.
//
//	f, err := os.OpenFile(filepath.Join(dataDir, "library.lock"), os.O_RDWR|os.O_CREATE, 0o644)
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	if err := flock.LockContext(ctx, f, flock.Exclusive); err != nil {
//		return err // ctx ended before the other process let go
//	}
//	defer flock.Unlock(f)
//	// ... this process alone writes the data folder ...
//
// Use it where two processes may touch the same files: an app and its
// tray helper writing one settings file, CLI tools sharing a cache, a
// library or notes app whose data folder a second copy may open. The
// lock is advisory: it keeps out only processes that also take it, and
// reading or writing the file is not blocked.
//
// A lock belongs to the open file (the *os.File), not to the process:
// two *os.File values for the same file, even in one process, exclude
// each other as two processes would. Closing the file releases its lock,
// and so does the process exiting or crashing, so a lock is never left
// stale. Do not lock the same *os.File twice; to change from Shared to
// Exclusive or back, Unlock first (another process may take the lock in
// between).
//
// # Platforms
//
// Linux, macOS and the BSDs use flock(2). fcntl(2) record locks were not
// chosen because they belong to the process: a second open of the file
// in the same process would not see the lock, and closing any descriptor
// of the file, as a library might do unseen, drops every lock the
// process holds on it. flock locks belong to the open file description
// and have neither problem. On Linux, flock on NFS is carried out as an
// fcntl lock on the server (since Linux 2.6.12), so it also works between
// machines there; on other network file systems, and NFS on other
// systems, whether locks reach other machines depends on the server.
//
// Windows uses LockFileEx on one byte far past the end of the file
// (offset 2^62). Windows locks are mandatory for the bytes they cover, so
// locking the file's real contents would make other processes' reads
// fail; past the end, the lock only excludes other lockers, as on Unix.
// The file must be opened with read or write access (os.Open is enough).
//
// On other systems (js/wasm, wasip1, plan9, AIX and Solaris but not
// illumos) every call returns an error matching errors.ErrUnsupported.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tested on Linux, including between
// processes, and by CI on GitHub's Windows and macOS runners.
package flock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// Mode is the kind of lock.
type Mode int

const (
	// Exclusive is a lock that no other lock may share: one writer. It is
	// the zero Mode.
	Exclusive Mode = iota
	// Shared is a lock that other Shared locks may hold at the same time,
	// but no Exclusive lock: many readers.
	Shared
)

// String returns "shared" or "exclusive", or "flock.Mode(N)" for a value
// that is neither.
func (m Mode) String() string {
	switch m {
	case Exclusive:
		return "exclusive"
	case Shared:
		return "shared"
	}
	return fmt.Sprintf("flock.Mode(%d)", int(m))
}

// ErrLocked is returned by TryLock when another open file holds a lock
// that conflicts with the one asked for.
var ErrLocked = errors.New("flock: file is locked")

// errUnsupported is returned on systems without file locks.
var errUnsupported = fmt.Errorf("flock: file locks are not supported on this system: %w", errors.ErrUnsupported)

// Polling intervals for LockContext: the first retry comes after
// minPoll and the wait doubles up to maxPoll.
const (
	minPoll = time.Millisecond
	maxPoll = 50 * time.Millisecond
)

// Lock takes a lock on f, waiting as long as it takes for a conflicting
// lock to be released. The wait happens in the operating system and
// nothing interrupts it: closing f from another goroutine does not end
// it (the Close itself waits until Lock returns). Use LockContext to be
// able to stop waiting.
func Lock(f *os.File, mode Mode) error {
	if err := checkMode(mode); err != nil {
		return err
	}
	if err := lock(f, mode, true); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	return nil
}

// TryLock takes a lock on f if it can do so at once, and returns
// ErrLocked if another open file holds a conflicting lock.
func TryLock(f *os.File, mode Mode) error {
	if err := checkMode(mode); err != nil {
		return err
	}
	err := lock(f, mode, false)
	if err == nil || errors.Is(err, ErrLocked) {
		return err
	}
	return fmt.Errorf("flock: %w", err)
}

// LockContext takes a lock on f, waiting until a conflicting lock is
// released or ctx ends. When ctx ends first it returns an error wrapping
// ctx.Err(), and f is not locked. While it waits it tries again at
// intervals growing from 1 ms to 50 ms, so it may take up to 50 ms to
// notice the release; a context that can never end (no Done channel)
// waits in the operating system instead, as Lock does.
func LockContext(ctx context.Context, f *os.File, mode Mode) error {
	if err := checkMode(mode); err != nil {
		return err
	}
	if ctx.Done() == nil {
		return Lock(f, mode)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	delay := minPoll
	var t *time.Timer
	for {
		err := TryLock(f, mode)
		if !errors.Is(err, ErrLocked) {
			return err
		}
		if t == nil {
			t = time.NewTimer(delay)
			defer t.Stop()
		} else {
			t.Reset(delay)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("flock: %w", ctx.Err())
		case <-t.C:
		}
		if delay < maxPoll {
			delay = min(2*delay, maxPoll)
		}
	}
}

// Unlock releases the lock f holds. Closing f releases it too, so Unlock
// is needed only to keep f open without the lock. Unlocking a file that
// holds no lock returns nil on every platform.
func Unlock(f *os.File) error {
	if err := unlock(f); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	return nil
}

func checkMode(m Mode) error {
	if m != Exclusive && m != Shared {
		return fmt.Errorf("flock: invalid mode %v", m)
	}
	return nil
}
