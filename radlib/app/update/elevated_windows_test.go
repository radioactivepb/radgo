package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A running program can be renamed on Windows, and another file put at its
// path: openSelf must not take that one for itself.
func TestOpenSelfReplaced(t *testing.T) {
	if os.Getenv("RADGO_TEST_SELF") != "" {
		f, name, err := openSelf()
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if err := os.Rename(name, name+".was"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("another"), 0o755); err != nil {
			t.Fatal(err)
		}
		if f, _, err := openSelf(); err == nil {
			f.Close()
			t.Fatal("took another file for the running program")
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// The long form: a runner's TEMP may be a short name.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "self.exe")
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(p, "-test.run=^TestOpenSelfReplaced$", "-test.v")
	cmd.Env = append(os.Environ(), "RADGO_TEST_SELF=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestLockTargetWindows(t *testing.T) {
	target := filepath.Join(t.TempDir(), "pad.exe")
	unlock, err := lockTarget(target)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := lockTarget(target); err == nil {
		u()
		t.Error("two locks")
	}
	unlock()
	if ents, _ := os.ReadDir(filepath.Dir(target)); len(ents) != 0 {
		t.Errorf("left behind: %v", ents)
	}
	if unlock, err = lockTarget(target); err != nil {
		t.Fatal(err)
	}
	unlock()
}

// dacl lists who the file at p lets in.
func dacl(t *testing.T, p string) string {
	t.Helper()
	out, err := exec.Command("icacls", p).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls: %v\n%s", err, out)
	}
	return string(out)
}

// The new program is for administrators only until it is checked, and then
// has what its folder gives.
func TestPrivateThenPublic(t *testing.T) {
	dir := t.TempDir()
	plain, private := filepath.Join(dir, "plain"), filepath.Join(dir, "private")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := createPrivate(private)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Open(private); err == nil {
		t.Error("opened while the helper writes")
	}
	f.Close()
	if s := dacl(t, private); strings.Contains(s, "(I)") || strings.Count(s, "(F)") != 2 {
		t.Errorf("private: %s", s)
	}
	if err := makePublic(private, 0); err != nil {
		t.Fatal(err)
	}
	// The same list, each entry inherited.
	got := strings.ReplaceAll(dacl(t, private), private, "")
	want := strings.ReplaceAll(dacl(t, plain), plain, "")
	if strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(want), " ") {
		t.Errorf("public:\n%s\nwant\n%s", got, want)
	}
}
