package proc_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

const environHelper = "PROC_CLEAN_ENVIRON_HELPER"

// TestCleanEnvironHelper is the program TestCleanEnvironAppImage starts.
func TestCleanEnvironHelper(t *testing.T) {
	out := os.Getenv(environHelper)
	if out == "" {
		t.Skip("started by TestCleanEnvironAppImage")
	}
	b, err := json.Marshal(proc.CleanEnviron(nil))
	if err == nil {
		err = os.WriteFile(out, b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestCleanEnvironAppImage runs this test binary as an AppImage run with
// --appimage-extract-and-run does: from the folder the runtime unpacks
// into, with the variables it sets. (A mounted image needs FUSE.)
func TestCleanEnvironAppImage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AppImages are a Linux format")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tmp, "appimage_extracted_0123abcd")
	exe := filepath.Join(dir, "AppRun")
	img := filepath.Join(tmp, "Pad.AppImage")
	out := filepath.Join(tmp, "env.json")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCleanEnvironHelper$")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "APPIMAGE="+img, "APPDIR="+dir,
		"ARGV0=./Pad.AppImage", "XDG_CONFIG_HOME="+img+".config", "PAD_KEPT=1", environHelper+"="+out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		k, _, _ := strings.Cut(e, "=")
		if slices.Contains([]string{"APPIMAGE", "APPDIR", "ARGV0", "XDG_CONFIG_HOME"}, k) {
			t.Errorf("%s was handed on", e)
		}
	}
	if !slices.Contains(got, "PAD_KEPT=1") {
		t.Errorf("PAD_KEPT is gone: %q", got)
	}
}

// TestCleanEnvironNotAppImage: a test binary is no AppImage, so another's
// variables stay.
func TestCleanEnvironNotAppImage(t *testing.T) {
	t.Setenv("APPIMAGE", "/a/Terminal.AppImage")
	t.Setenv("APPDIR", "/tmp/.mount_TermAb")
	env := []string{"APPIMAGE=/a/Terminal.AppImage", "APPDIR=/tmp/.mount_TermAb"}
	if got := proc.CleanEnviron(env); !slices.Equal(got, env) {
		t.Errorf("CleanEnviron = %q, want %q", got, env)
	}
	if got := proc.CleanEnviron(nil); !slices.Equal(got, os.Environ()) {
		t.Errorf("CleanEnviron(nil) = %q", got)
	}
	if got := proc.CleanEnviron([]string{}); got == nil || len(got) != 0 {
		t.Errorf("CleanEnviron of no variables = %#v", got)
	}
}
