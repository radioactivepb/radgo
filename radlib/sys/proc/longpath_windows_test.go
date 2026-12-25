package proc

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const longPathEnv = "RADLIB_PROC_LONG_PATH"

// A program whose path doesn't fit the first buffer has its path in full.
func TestLongPath(t *testing.T) {
	if os.Getenv(longPathEnv) != "" {
		os.Stdout.WriteString("up\n")
		io.Copy(io.Discard, os.Stdin) // until the test is done
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for len(dir) < 600 {
		dir = filepath.Join(dir, strings.Repeat("d", 100))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Skip(err)
	}
	exe := filepath.Join(dir, "long.exe")
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, b, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(`\\?\`+exe, "-test.run=^TestLongPath$")
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), longPathEnv+"=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("Windows starts no program with so long a path: %v", err)
	}
	defer cmd.Wait()
	defer in.Close()
	if _, err := out.Read(make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	p, err := Find(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(p.Exe, `\\?\`); !strings.EqualFold(got, exe) {
		t.Errorf("path of %d characters: %q, want %q", len(p.Exe), p.Exe, exe)
	}
}
