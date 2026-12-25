//go:build unix

package lsp

import (
	"context"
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
