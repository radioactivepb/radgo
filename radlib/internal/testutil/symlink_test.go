package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIsSymlinkPrivilege(t *testing.T) {
	linkErr := &os.LinkError{Op: "symlink", Old: "a", New: "b", Err: syscall.Errno(1314)}
	wrapped := fmt.Errorf("extract: %w", linkErr)
	for _, c := range []struct {
		err  error
		goos string
		want bool
	}{
		{linkErr, "windows", true},
		{wrapped, "windows", true},
		{linkErr, "linux", false},
		{&os.LinkError{Op: "symlink", Old: "a", New: "b", Err: syscall.Errno(5)}, "windows", false},
		{nil, "windows", false},
		{fmt.Errorf("plain"), "windows", false},
	} {
		if got := isSymlinkPrivilege(c.err, c.goos); got != c.want {
			t.Errorf("isSymlinkPrivilege(%v, %s) = %v", c.err, c.goos, got)
		}
	}
}

func TestNeedSymlinks(t *testing.T) {
	NeedSymlinks(t)
	dir := t.TempDir()
	SymlinkOrSkip(t, "target", filepath.Join(dir, "link"))
	if l, err := os.Readlink(filepath.Join(dir, "link")); err != nil || l != "target" {
		t.Fatalf("Readlink = %q, %v", l, err)
	}
}
