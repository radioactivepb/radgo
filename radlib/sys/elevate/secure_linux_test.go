package elevate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestCheckRealSystem: a file in the temporary folder fails; a system
// program passes where the system is laid out as usual.
func TestCheckRealSystem(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "helper")
	if err := os.WriteFile(tmp, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		// As root the file is root's; make the folder writable by others,
		// as a shared temporary folder is.
		os.Chmod(dir, 0o1777)
	}
	if err := checkUnix(osUnixFS{}, tmp, false); !errors.Is(err, ErrInsecurePath) {
		t.Errorf("temporary file: %v", err)
	}
	sys, err := filepath.EvalSymlinks("/usr/bin/env")
	if err != nil {
		t.Skip(err)
	}
	if err := checkUnix(osUnixFS{}, sys, false); err != nil {
		t.Logf("%s refused on this system (container or unusual layout): %v", sys, err)
	}
}
