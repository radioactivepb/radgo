//go:build unix

package recent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/flock"
)

// KDE's KRecentDocument rewrites the list while it holds a QLockFile,
// "recently-used.xbel.lock". An update waits for it.
func TestRecentWaitsForKDELock(t *testing.T) {
	dir := t.TempDir()
	x := &XBEL{Path: filepath.Join(dir, "list.xbel")}
	f := recentFile(t, dir, "f")
	lock := x.Path + ".lock"
	// As QLockFile makes it: created, locked, then its holder's details.
	held, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := flock.TryLock(held, flock.Exclusive); err != nil {
		t.Skipf("no file locks here: %v", err)
	}
	host, _ := os.Hostname()
	fmt.Fprintf(held, "%d\nkate\n%s\n", os.Getpid(), host)

	done := make(chan error, 1)
	go func() { done <- x.Add(context.Background(), f, nil) }()
	select {
	case err := <-done:
		t.Fatalf("Add did not wait for the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := os.Stat(x.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("list written while locked: %v", err)
	}
	os.Remove(lock)
	held.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock file left behind: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	os.WriteFile(lock, fmt.Appendf(nil, "%d\nkate\n%s\n", os.Getpid(), host), 0o600)
	time.AfterFunc(50*time.Millisecond, cancel)
	if err := x.Add(ctx, f, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Add while locked, ctx canceled: %v", err)
	}
}

func TestRecentStaleKDELock(t *testing.T) {
	dir := t.TempDir()
	x := &XBEL{Path: filepath.Join(dir, "list.xbel")}
	f := recentFile(t, dir, "f")
	lock := x.Path + ".lock"
	host, _ := os.Hostname()
	old := time.Now().Add(-time.Minute)
	for name, make := range map[string]func(){
		"dead holder": func() { os.WriteFile(lock, fmt.Appendf(nil, "%d\nkate\n%s\n", 0x7ffffff0, host), 0o600) },
		"old and empty": func() {
			os.WriteFile(lock, nil, 0o600)
			os.Chtimes(lock, old, old)
		},
	} {
		make()
		start := time.Now()
		if err := x.Add(context.Background(), f, nil); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d >= kdeLockWait {
			t.Errorf("%s: Add took %v", name, d)
		}
		if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: lock file left behind: %v", name, err)
		}
	}
}
