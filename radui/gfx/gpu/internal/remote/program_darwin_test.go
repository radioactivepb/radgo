//go:build arm64

package remote

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This program is in no sandbox, so it is its own helper.
func TestOwnProgram(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if p, separate, err := program(); p != exe || separate || err != nil {
		t.Errorf("%q, %v, %v", p, separate, err)
	}
}

// In the App Sandbox it is the program beside the app's, also when the app is
// started through a link.
func TestProgramBesides(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app, link, want := filepath.Join(dir, "app"), filepath.Join(t.TempDir(), "link"), filepath.Join(dir, "gpuhelper")
	if err := os.WriteFile(app, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(app, link); err != nil {
		t.Fatal(err)
	}
	if p, _, err := besides(app); err == nil || !strings.Contains(err.Error(), "needs the program gpuhelper") {
		t.Errorf("%q, %v", p, err)
	}
	if err := os.WriteFile(want, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, exe := range []string{app, link} {
		if p, separate, err := besides(exe); p != want || !separate || err != nil {
			t.Errorf("%s: %q, %v, %v", exe, p, separate, err)
		}
	}
}

// The program gpuhelper serves an app that is another program.
func TestSeparateProgram(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	path := filepath.Join(t.TempDir(), separateName)
	// Like this test program, without the version of the checkout.
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", path, "git.radon.win/radon/radgo/radui/gfx/gpu/gpuhelper").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	programToStart = func() (string, bool, error) { return path, true, nil }
	defer func() { programToStart = program }()
	d, err := Open(Options{})
	if errors.Is(err, ErrStart) {
		t.Fatal(err)
	} else if err != nil {
		t.Skip(err) // it was started
	}
	defer d.Close()
	if d.Info().Name == "" {
		t.Error("the card has no name")
	}
	if got := d.proc.cmd.Path; got != path {
		t.Errorf("the helper is %s", got)
	}
}
