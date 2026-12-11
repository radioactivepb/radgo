package kv

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Environment of the helper process started by TestLockingAcrossProcesses.
const (
	lockHelperPath = "RADLIB_KV_LOCK_HELPER_PATH"
	lockHelperMode = "RADLIB_KV_LOCK_HELPER_MODE" // "write" or "read"
)

// TestLockHelperProcess is not a test: run by TestLockingAcrossProcesses in
// a child process, it opens the database and prints "ok", "locked" or the
// error.
func TestLockHelperProcess(t *testing.T) {
	path := os.Getenv(lockHelperPath)
	if path == "" {
		t.Skip("helper process for TestLockingAcrossProcesses")
	}
	db, err := Open(path, &Options{ReadOnly: os.Getenv(lockHelperMode) == "read", NoSync: true})
	switch {
	case err == nil:
		db.Close()
		os.Stdout.WriteString("result:ok\n")
	case errors.Is(err, ErrLocked):
		os.Stdout.WriteString("result:locked\n")
	default:
		os.Stdout.WriteString("result:" + err.Error() + "\n")
	}
	os.Exit(0)
}

// openInChild opens path in another process and reports what Open returned.
func openInChild(t *testing.T, path, mode string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), lockHelperPath+"="+path, lockHelperMode+"="+mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper process: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if r, ok := strings.CutPrefix(strings.TrimSpace(line), "result:"); ok {
			return r
		}
	}
	t.Fatalf("helper process printed no result:\n%s", out)
	return ""
}

func TestLockingAcrossProcesses(t *testing.T) {
	if !fileLocking {
		t.Skip("no file locking on this platform")
	}
	if _, err := os.Executable(); err != nil {
		t.Skipf("cannot start a helper process: %v", err)
	}
	db, path := tmpDB(t, nil)
	if got := openInChild(t, path, "write"); got != "locked" {
		t.Errorf("writer in another process while writing: %s, want locked", got)
	}
	if got := openInChild(t, path, "read"); got != "locked" {
		t.Errorf("reader in another process while writing: %s, want locked", got)
	}
	must(t, db.Close())
	if got := openInChild(t, path, "write"); got != "ok" {
		t.Errorf("writer in another process after Close: %s, want ok", got)
	}

	r, err := Open(path, &Options{ReadOnly: true})
	must(t, err)
	if got := openInChild(t, path, "read"); got != "ok" {
		t.Errorf("reader in another process while reading: %s, want ok", got)
	}
	if got := openInChild(t, path, "write"); got != "locked" {
		t.Errorf("writer in another process while reading: %s, want locked", got)
	}
	must(t, r.Close())
}
