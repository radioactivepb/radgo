//go:build unix

package lsp

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/shellenv"
)

// A server's interpreter is not taken from the project's folder when the
// user's PATH has a relative folder.
func TestStartRelativePATH(t *testing.T) {
	dir := t.TempDir()
	bin, root, ran := filepath.Join(dir, "bin"), filepath.Join(dir, "project"), filepath.Join(dir, "ran")
	for _, d := range []string{bin, root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		filepath.Join(bin, "radgo-server"):  "#!/usr/bin/env radgo-interp\n",
		filepath.Join(bin, "radgo-interp"):  "#!/bin/sh\necho installed > '" + ran + "'\n",
		filepath.Join(root, "radgo-interp"): "#!/bin/sh\necho project > '" + ran + "'\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", filepath.Join(dir, "none"))
	t.Setenv("PATH", ".:"+bin+":/usr/bin:/bin")
	shellenv.Reset()
	defer shellenv.Reset()
	if c, err := (&ServerConfig{Command: "radgo-server"}).Start(testCtx(t), root, nil); err == nil {
		c.Shutdown(context.Background())
		t.Fatal("the fake server started")
	}
	if b, _ := os.ReadFile(ran); string(b) != "installed\n" {
		t.Errorf("the interpreter that ran: %q, want the installed one", b)
	}
}

func TestPlantedBy(t *testing.T) {
	const me, other, third = 1000, 1001, 1002
	for _, c := range []struct {
		mode          fs.FileMode
		owner, marker uint32
		want          bool
	}{
		{fs.ModeSticky | 0o777, 0, other, true}, // /tmp
		{fs.ModeSticky | 0o777, 0, me, false},
		{fs.ModeSticky | 0o777, 0, 0, false},
		{0o777, me, other, true},
		{0o777, other, other, false}, // a project of theirs, opened to all
		{0o777, other, third, true},
		{0o755, 0, other, false}, // only root could put it there
		{0o775, other, third, false},
	} {
		if got := plantedBy(fs.ModeDir|c.mode, c.owner, c.marker, me); got != c.want {
			t.Errorf("plantedBy(%v, owner %d, marker of %d) = %v", c.mode, c.owner, c.marker, got)
		}
	}
}

// A marker that another user put in a shared folder does not make that
// folder the project root; the next one counts.
func TestFindRootSharedFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to make another user's file")
	}
	shared := t.TempDir()
	proj := filepath.Join(shared, "work", "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(shared, "x-first"), filepath.Join(proj, "x-second")
	for _, f := range []string{first, second} {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if root, ok := FindRoot(proj, "x-first", "x-second"); root != shared || !ok {
		t.Errorf("own marker: root %q, %v; want %q", root, ok, shared)
	}
	if err := os.Chown(first, 12345, 12345); err != nil {
		t.Skip(err)
	}
	if root, ok := FindRoot(proj, "x-first", "x-second"); root != proj || !ok {
		t.Errorf("another user's marker: root %q, %v; want %q", root, ok, proj)
	}
	if root, ok := FindRoot(proj, "x-first"); ok {
		t.Errorf("only another user's marker: root %q", root)
	}
	// A link of theirs to a file of root's is theirs.
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", first); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(first, 12345, 12345); err != nil {
		t.Fatal(err)
	}
	if root, ok := FindRoot(proj, "x-first"); ok {
		t.Errorf("another user's link: root %q", root)
	}
}
