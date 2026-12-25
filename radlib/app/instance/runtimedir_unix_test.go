//go:build unix

package instance

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// XDG_RUNTIME_DIR is used only when it is this user's own; else the files
// go to the private directory in the temporary one. Where sys/dirs does not
// read the variable at all, as on macOS, they always go there.
func TestRuntimeDirOwner(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	fallback := filepath.Join(tmp, "runtime-"+strconv.Itoa(os.Getuid()))
	check := func(name, dir, want string) {
		t.Helper()
		t.Setenv("XDG_RUNTIME_DIR", dir)
		if got, err := userDir(); err != nil || got != want {
			t.Errorf("%s: userDir() = %q, %v; want %q", name, got, err, want)
		}
	}
	own := filepath.Join(tmp, "own")
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", own)
	if _, reads := dirs.Default().RuntimeDir(); reads {
		check("own", own, own)
	} else {
		check("own, on a system without XDG_RUNTIME_DIR", own, fallback)
	}
	check("missing", filepath.Join(tmp, "none"), fallback)
	if err := os.Chmod(own, 0o777); err != nil {
		t.Fatal(err)
	}
	check("writable by others", own, fallback)
	if os.Geteuid() != 0 {
		return // only root can give a directory away
	}
	if err := os.Chmod(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(own, 1000, 1000); err != nil {
		t.Skip(err)
	}
	check("another user's", own, fallback)
}

// Lock leaves the target of a link at the lock file's path alone.
func TestLockFileLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "a.b.lock")); err != nil {
		t.Fatal(err)
	}
	if in, err := Lock("a.b", &Options{Dir: dir}); err == nil {
		in.Close()
		t.Error("Lock followed a link")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
		t.Errorf("target = %q, %v", b, err)
	}
}
