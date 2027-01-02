//go:build windows

package install

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWindowsAllUsersReadWhileWritten: a program that reads the record, or
// a file of the program, for a moment does not make an install or an
// uninstall fail. Go opens a file without letting others replace or remove
// it, as FindAllUsers does.
func TestWindowsAllUsersReadWhileWritten(t *testing.T) {
	m := newMachineFake(t)
	ctx := context.Background()
	files := map[string]string{"data/a.txt": "a"}
	if _, err := InstallAllUsers(ctx, machineOptions("1.0", files)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.pf, "Pad")
	// hold has the file at p open for a while, and done waits for its end.
	hold := func(p string) (done func()) {
		t.Helper()
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		closed := make(chan struct{})
		time.AfterFunc(500*time.Millisecond, func() { f.Close(); close(closed) })
		return func() { <-closed }
	}
	for _, p := range []string{filepath.Join(dir, allUsersRecord), filepath.Join(dir, "data", "a.txt"),
		filepath.Join(dir, "uninstall.exe"), filepath.Join(m.menu, "Pad.lnk")} {
		done := hold(p)
		if inst, err := InstallAllUsers(ctx, machineOptions("1.1", files)); err != nil || inst.Partial {
			t.Errorf("install with %s read: %+v, %v", filepath.Base(p), inst, err)
		}
		done()
		done = hold(p)
		if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err != nil {
			t.Errorf("uninstall with %s read: %v", filepath.Base(p), err)
		}
		done()
		m.want(t, map[string]string{})
		if _, err := InstallAllUsers(ctx, machineOptions("1.0", files)); err != nil {
			t.Fatal(err)
		}
	}
}
