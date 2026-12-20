package testutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
)

// errPrivilegeNotHeld is Windows' ERROR_PRIVILEGE_NOT_HELD ("A required
// privilege is not held by the client"). Windows returns it from
// CreateSymbolicLink for a normal user unless Developer Mode is on.
const errPrivilegeNotHeld = syscall.Errno(1314)

// IsSymlinkPrivilege reports whether err (from os.Symlink, or wrapping
// it) means the user may not create symbolic links: Windows without
// Developer Mode or administrator rights. It is false on other systems.
func IsSymlinkPrivilege(err error) bool {
	return isSymlinkPrivilege(err, runtime.GOOS)
}

func isSymlinkPrivilege(err error, goos string) bool {
	var en syscall.Errno
	return goos == "windows" && errors.As(err, &en) && en == errPrivilegeNotHeld
}

const symlinkSkip = "cannot create symbolic links (Windows needs Developer Mode or administrator rights): "

// SkipIfSymlinkPrivilege skips the test if err is the Windows error for a
// user who may not create symbolic links (see IsSymlinkPrivilege), and
// does nothing otherwise. Call it on an error from code that creates
// symlinks, before failing the test.
func SkipIfSymlinkPrivilege(tb testing.TB, err error) {
	tb.Helper()
	if IsSymlinkPrivilege(err) {
		tb.Skip(symlinkSkip + err.Error())
	}
}

// SymlinkOrSkip creates newname as a symbolic link to oldname. It skips
// the test if the user may not create symbolic links and fails it on any
// other error.
func SymlinkOrSkip(tb testing.TB, oldname, newname string) {
	tb.Helper()
	if err := os.Symlink(oldname, newname); err != nil {
		SkipIfSymlinkPrivilege(tb, err)
		tb.Fatal(err)
	}
}

var symlinkProbe struct {
	once sync.Once
	err  error
}

// NeedSymlinks skips the test if the user may not create symbolic links,
// found by creating one once per test binary. Use it at the top of a
// test whose code under test creates symlinks deep inside, where the
// error is not easy to tell apart.
func NeedSymlinks(tb testing.TB) {
	tb.Helper()
	symlinkProbe.once.Do(func() {
		dir, err := os.MkdirTemp("", "radlib-symlink-probe-")
		if err != nil {
			symlinkProbe.err = err
			return
		}
		defer os.RemoveAll(dir)
		symlinkProbe.err = os.Symlink("target", filepath.Join(dir, "link"))
	})
	SkipIfSymlinkPrivilege(tb, symlinkProbe.err)
}
