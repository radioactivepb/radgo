package atomicfile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Where the kernel or the file system has no RENAME_NOREPLACE nothing is
// moved: there is no look-then-rename to fall back to.
func TestRenameNoReplaceUnsupported(t *testing.T) {
	real := renameat2NoReplace
	defer func() { renameat2NoReplace = real }()
	for _, c := range []struct {
		name   string
		called bool
		err    error
		want   bool // matches errors.ErrUnsupported
	}{
		{"file system without the flag", true, syscall.EINVAL, true},
		{"kernel without the call", true, syscall.ENOSYS, true},
		{"unknown architecture", false, errors.ErrUnsupported, true},
		{"NUL in a path", false, syscall.EINVAL, false},
		{"another file system", true, syscall.EXDEV, false},
	} {
		renameat2NoReplace = func(string, string) (bool, error) { return c.called, c.err }
		dir := t.TempDir()
		src := filepath.Join(dir, "src")
		put(t, src, "data")
		err := RenameNoReplace(context.Background(), src, filepath.Join(dir, "dst"))
		if errors.Is(err, errors.ErrUnsupported) != c.want || !errors.Is(err, c.err) || errors.Is(err, fs.ErrExist) {
			t.Errorf("%s: %v", c.name, err)
		}
		wantContent(t, src, "data")
		wantOnly(t, dir, "src")
	}
}

func TestRenameNoReplaceCrossDevice(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "atomicfile-test")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(other)
	dir := t.TempDir()
	var a, b syscall.Stat_t
	if syscall.Stat(dir, &a) != nil || syscall.Stat(other, &b) != nil || a.Dev == b.Dev {
		t.Skip("/dev/shm is on the same file system")
	}
	src := filepath.Join(dir, "src")
	put(t, src, "data")
	err = noReplace(t, src, filepath.Join(other, "dst"))
	if !errors.Is(err, syscall.EXDEV) {
		t.Fatalf("got %v, want EXDEV", err)
	}
	wantContent(t, src, "data")
	wantOnly(t, other)
}
