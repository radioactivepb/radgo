package flock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// supported reports whether this system has file locks; tests skip
// otherwise.
func supported(t *testing.T) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "probe")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := TryLock(f, Exclusive); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no file locks on", runtime.GOOS)
	}
}

func open(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// TestMain runs the helper process when the test binary is started by
// startHelper: it locks the file, says "locked", and holds the lock until
// its stdin closes.
func TestMain(m *testing.M) {
	if name := os.Getenv("FLOCK_TEST_HELPER"); name != "" {
		os.Exit(helper(name, os.Getenv("FLOCK_TEST_MODE")))
	}
	os.Exit(m.Run())
}

func helper(name, mode string) int {
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	m := Exclusive
	if mode == "shared" {
		m = Shared
	}
	if err := Lock(f, m); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("locked")
	io.Copy(io.Discard, os.Stdin)
	return 0
}

// startHelper starts a copy of the test binary that holds a mode lock on
// name. Closing the returned writer makes it release the lock and exit.
func startHelper(t *testing.T, name string, mode Mode) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skip("no test executable:", err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), "FLOCK_TEST_HELPER="+name, "FLOCK_TEST_MODE="+mode.String())
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start helper process:", err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if line != "locked\n" {
		t.Fatalf("helper: %q %v", line, err)
	}
	return cmd, in
}

func TestInProcess(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	a, b := open(t, name), open(t, name)

	if err := TryLock(a, Exclusive); err != nil {
		t.Fatal(err)
	}
	for _, m := range []Mode{Exclusive, Shared} {
		if err := TryLock(b, m); !errors.Is(err, ErrLocked) {
			t.Fatalf("%v over exclusive: %v, want ErrLocked", m, err)
		}
	}
	if err := Unlock(a); err != nil {
		t.Fatal(err)
	}
	if err := TryLock(a, Shared); err != nil {
		t.Fatal(err)
	}
	if err := TryLock(b, Shared); err != nil {
		t.Fatalf("shared with shared: %v", err)
	}
	c := open(t, name)
	if err := TryLock(c, Exclusive); !errors.Is(err, ErrLocked) {
		t.Fatalf("exclusive over shared: %v, want ErrLocked", err)
	}
	Unlock(a)
	b.Close() // closing releases
	if err := TryLock(c, Exclusive); err != nil {
		t.Fatalf("after Unlock and Close: %v", err)
	}
}

func TestLockContextTimeout(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	a, b := open(t, name), open(t, name)
	if err := Lock(a, Exclusive); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := LockContext(ctx, b, Exclusive)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	// b holds nothing: after a releases, a third file can take it.
	Unlock(a)
	if err := TryLock(open(t, name), Exclusive); err != nil {
		t.Fatalf("lock left behind by a cancelled wait: %v", err)
	}
}

func TestLockContextCancelledFirst(t *testing.T) {
	supported(t)
	f := open(t, filepath.Join(t.TempDir(), "lock"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := LockContext(ctx, f, Shared); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want Canceled", err)
	}
}

func TestLockWaits(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	a, b, c := open(t, name), open(t, name), open(t, name)
	if err := Lock(a, Exclusive); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- Lock(b, Shared) }()             // waits in the system
	go func() { done <- LockContext(ctx, c, Shared) }() // polls
	select {
	case err := <-done:
		t.Fatalf("got the lock while held: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	Unlock(a)
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("waiters did not get the lock")
		}
	}
}

func TestInvalidMode(t *testing.T) {
	f := open(t, filepath.Join(t.TempDir(), "lock"))
	if err := TryLock(f, Mode(7)); err == nil {
		t.Fatal("no error for invalid mode")
	}
	if Mode(7).String() != "flock.Mode(7)" || Shared.String() != "shared" {
		t.Fatal("Mode.String")
	}
}

func TestClosedFile(t *testing.T) {
	supported(t)
	f := open(t, filepath.Join(t.TempDir(), "lock"))
	f.Close()
	if err := TryLock(f, Exclusive); err == nil || errors.Is(err, ErrLocked) {
		t.Fatalf("closed file: %v", err)
	}
}

func TestCrossProcess(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	_, release := startHelper(t, name, Exclusive)

	f := open(t, name)
	for _, m := range []Mode{Exclusive, Shared} {
		if err := TryLock(f, m); !errors.Is(err, ErrLocked) {
			t.Fatalf("%v while another process holds exclusive: %v, want ErrLocked", m, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got := make(chan error, 1)
	go func() { got <- LockContext(ctx, f, Exclusive) }()
	select {
	case err := <-got:
		t.Fatalf("got the lock while the helper holds it: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release.Close()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

func TestCrossProcessShared(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	startHelper(t, name, Shared)
	f := open(t, name)
	if err := TryLock(f, Shared); err != nil {
		t.Fatalf("shared with another process's shared: %v", err)
	}
	g := open(t, name)
	if err := TryLock(g, Exclusive); !errors.Is(err, ErrLocked) {
		t.Fatalf("exclusive over shared: %v, want ErrLocked", err)
	}
}

// TestCrashReleases kills the process holding the lock: the system drops
// it, so no stale lock is left.
func TestCrashReleases(t *testing.T) {
	supported(t)
	name := filepath.Join(t.TempDir(), "lock")
	cmd, _ := startHelper(t, name, Exclusive)
	f := open(t, name)
	if err := TryLock(f, Exclusive); !errors.Is(err, ErrLocked) {
		t.Fatalf("got %v, want ErrLocked", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := LockContext(ctx, f, Exclusive); err != nil {
		t.Fatalf("after the holder was killed: %v", err)
	}
}

func TestUnlockUnlocked(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Unlock(f); err != nil {
		t.Fatalf("Unlock of an unlocked file: %v", err)
	}
}
