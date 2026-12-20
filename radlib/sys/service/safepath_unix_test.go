//go:build unix

package service

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestModeSafe(t *testing.T) {
	tests := []struct {
		uid, gid uint32
		mode     fs.FileMode
		admin    bool
		ok       bool
	}{
		{0, 0, 0o755, false, true},
		{0, 0, 0o775, false, false},
		{0, 0, 0o757, false, false},
		{0, 0, 0o1777, false, false},
		{1000, 0, 0o755, false, false},
		{0, 80, 0o775, true, true},
		{0, 80, 0o775, false, false},
		{0, 80, 0o777, true, false},
		{0, 20, 0o775, true, false},
		{0, 0, 0o4755, false, true},
	}
	for _, tt := range tests {
		err := modeSafe("/x", tt.uid, tt.gid, tt.mode, tt.admin)
		if (err == nil) != tt.ok {
			t.Errorf("modeSafe(uid %d, gid %d, %v, admin %v) = %v", tt.uid, tt.gid, tt.mode, tt.admin, err)
		}
		if err != nil && !errors.Is(err, ErrUnsafeExec) {
			t.Errorf("error %v does not wrap ErrUnsafeExec", err)
		}
	}
}

// systemProgram returns a program in a root-owned system folder, or
// skips.
func systemProgram(t *testing.T) string {
	for _, p := range []string{"/usr/bin/env", "/bin/sh"} {
		if checkPathSafe(p, false) == nil {
			return p
		}
	}
	t.Skip("no root-owned system program here")
	return ""
}

func TestCheckPathSafe(t *testing.T) {
	sys := systemProgram(t)
	dir := filepath.Dir(sys)
	for _, p := range []string{sys, dir + "/../" + filepath.Base(dir) + "/" + filepath.Base(sys), dir + "/./" + filepath.Base(sys)} {
		if err := checkPathSafe(p, false); err != nil {
			t.Errorf("checkPathSafe(%s) = %v", p, err)
		}
	}
	if sh, err := exec.LookPath("sh"); err == nil && strings.HasPrefix(sh, "/") {
		// Often a chain of links (/bin -> usr/bin, sh -> dash).
		if err := checkPathSafe(sh, false); err != nil && !errors.Is(err, ErrUnsafeExec) {
			t.Errorf("checkPathSafe(%s) = %v", sh, err)
		}
	}
	tmp := t.TempDir()
	// Writable by all, so the walk fails here even when root runs the
	// test with TMPDIR in a root-only folder.
	if err := os.Chmod(tmp, 0o777); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(tmp, "prog")
	os.WriteFile(prog, []byte("x"), 0o755)
	link := filepath.Join(tmp, "link")
	os.Symlink(sys, link)
	loop := filepath.Join(tmp, "loop")
	os.Symlink(loop, loop)
	for _, p := range []string{prog, link, loop, "relative/prog", dir, "/", sys + "/x", filepath.Join(tmp, "missing")} {
		if err := checkPathSafe(p, false); err == nil {
			t.Errorf("checkPathSafe(%s) = nil", p)
		}
	}
	// A link in an unsafe folder is unsafe, even to a safe program.
	if err := checkPathSafe(link, false); !errors.Is(err, ErrUnsafeExec) {
		t.Errorf("link in a temp folder: %v", err)
	}
}

func TestCheckDirSafe(t *testing.T) {
	sys := systemProgram(t)
	if err := checkWalk(filepath.Dir(sys), false, true); err != nil {
		t.Errorf("checkWalk(%s, dir) = %v", filepath.Dir(sys), err)
	}
	if err := checkWalk(sys, false, true); err == nil {
		t.Errorf("checkWalk(%s, dir) = nil for a file", sys)
	}
	tmp := t.TempDir()
	if err := os.Chmod(tmp, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := checkWalk(tmp, false, true); !errors.Is(err, ErrUnsafeExec) {
		t.Errorf("checkWalk(%s, dir) = %v", tmp, err)
	}
}
