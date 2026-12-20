//go:build linux

package fileop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// B2: Copy and Move into the source through a bind mount of a folder
// inside it are refused before anything is written. The test runs itself
// again in a private mount namespace (needs root and unshare(1)), so the
// mount is never seen outside it; otherwise it is skipped.
func TestIntoItselfThroughBindMount(t *testing.T) {
	if os.Getenv("FILEOP_BIND_CHILD") == "" {
		if testing.Short() || os.Geteuid() != 0 {
			t.Skip("needs root")
		}
		unshare, err := exec.LookPath("unshare")
		if err != nil {
			t.Skip("needs unshare")
		}
		// Root without CAP_SYS_ADMIN (CI containers) cannot make a
		// mount namespace: skip rather than fail.
		if out, err := exec.Command(unshare, "-m", "true").CombinedOutput(); err != nil {
			t.Skipf("cannot create a mount namespace: %v %s", err, out)
		}
		cmd := exec.Command(unshare, "-m", "--propagation", "private", os.Args[0],
			"-test.run=^TestIntoItselfThroughBindMount$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), "FILEOP_BIND_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	d := t.TempDir()
	write(t, filepath.Join(d, "x/a/sub/f"), "f")
	m := filepath.Join(d, "m")
	os.Mkdir(m, 0o755)
	if err := syscall.Mount(filepath.Join(d, "x/a/sub"), m, "", syscall.MS_BIND, ""); err != nil {
		t.Skip("bind mount:", err)
	}
	t.Cleanup(func() { syscall.Unmount(m, 0) })
	for _, f := range []func() error{
		func() error { return Copy(bg, []string{filepath.Join(d, "x/a")}, m, nil) },
		func() error { return Move(bg, []string{filepath.Join(d, "x/a")}, m, nil) },
	} {
		if err := f(); !errors.Is(err, ErrIntoItself) {
			t.Fatalf("err=%v", err)
		}
	}
	ents, _ := os.ReadDir(filepath.Join(d, "x/a/sub"))
	if len(ents) != 1 {
		t.Fatalf("source tree changed: %v", ents)
	}
}
