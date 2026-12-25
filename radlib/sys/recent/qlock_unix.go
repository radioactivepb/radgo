//go:build unix

package recent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/flock"
)

const (
	// kdeLockWait is how long an update waits for another holder of the
	// lock file before writing without it.
	kdeLockWait = time.Second
	// kdeLockStale is the age past which a lock file that no process
	// holds a lock on counts as left behind; writers hold it for
	// milliseconds.
	kdeLockStale = 10 * time.Second
)

// lockKDE takes the lock that KDE's KRecentDocument holds while it
// rewrites file: a Qt QLockFile, "<file>.lock". KDE drops its own entry
// after 100 ms rather than write a locked file, but does not wait for
// anything else, so without this lock it and this package lose each
// other's entries.
//
// The returned function releases the lock. When the lock cannot be had
// (another holder for longer than kdeLockWait, a folder that cannot be
// written) the function does nothing and the update goes ahead. The
// only error is that ctx ended.
func lockKDE(ctx context.Context, file string) (release func(), err error) {
	p := file + ".lock"
	none := func() {}
	deadline := time.Now().Add(kdeLockWait)
	for pause := time.Millisecond; ; pause = min(2*pause, 20*time.Millisecond) {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			// Qt and removeStale leave a lock file alone while its
			// holder has this lock on it.
			flock.TryLock(f, flock.Exclusive)
			// QLockFile's content: process, program and host.
			host, _ := os.Hostname()
			fmt.Fprintf(f, "%d\n%s\n%s\n", os.Getpid(), processName(), host)
			return func() {
				os.Remove(p)
				f.Close()
			}, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return none, nil
		}
		removeStale(p)
		if time.Now().After(deadline) {
			return none, nil
		}
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(pause):
		}
	}
}

// processName is the name QLockFile expects for this process: that of
// the executable file.
func processName() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Base(exe)
	}
	return defaultAppName()
}

// removeStale removes the lock file at p if its writer is gone: no
// process holds a lock on it, and the process it names is dead or it is
// old.
func removeStale(p string) {
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	if flock.TryLock(f, flock.Exclusive) != nil {
		return
	}
	// Still the same file, not a new holder's: nobody else removes it
	// while we have the lock on it.
	fi, err := f.Stat()
	now, err2 := os.Stat(p)
	if err != nil || err2 != nil || !os.SameFile(fi, now) {
		return
	}
	if time.Since(fi.ModTime()) < kdeLockStale && !deadHolder(f) {
		return
	}
	os.Remove(p)
}

// deadHolder reports whether the lock file names a process of this
// machine that no longer exists.
func deadHolder(r io.Reader) bool {
	b, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return false
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) < 3 {
		return false
	}
	pid, err := strconv.Atoi(lines[0])
	host, herr := os.Hostname()
	if err != nil || pid <= 0 || herr != nil || lines[2] != host {
		return false
	}
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
