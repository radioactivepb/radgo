package update

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

// needOwner skips where this user may not make administrators the owner of
// a file: a helper always may.
func needOwner(t *testing.T) {
	t.Helper()
	f, err := createPrivate(filepath.Join(t.TempDir(), "try"))
	const errorInvalidOwner = syscall.Errno(1307)
	if errors.Is(err, errorInvalidOwner) {
		t.Skip("needs administrator rights")
	}
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestLockTargetWindows(t *testing.T) {
	needOwner(t)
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
	lock := filepath.Join(filepath.Dir(target), ".pad.exe.update-lock")
	if s := dacl(t, lock); strings.Contains(s, "(I)") || strings.Count(s, "(F)") != 2 {
		t.Errorf("the lock file: %s", s)
	}
	// A handle for attributes only, which any user can have, keeps nobody
	// out: not before the lock and not after it.
	p, err := syscall.UTF16PtrFromString(lock)
	if err != nil {
		t.Fatal(err)
	}
	const readAttributes = 0x80
	h, err := syscall.CreateFile(p, readAttributes, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	for range 2 {
		if unlock, err = lockTarget(target); err != nil {
			t.Fatal(err)
		}
		unlock()
	}
}

// The whole swap with the real calls, over a program that runs.
func TestHelperSwapWindows(t *testing.T) {
	needOwner(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	v1, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	_, v2 := binaries()
	x := newHostile(t, v1)
	elevateSys.publish = publish
	out, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Not os/exec, which wants a name with an extension.
	run, err := os.StartProcess(x.target, []string{"app", "-test.run=^TestWaitForStdin$"}, &os.ProcAttr{
		Env: append(os.Environ(), "RADGO_TEST_WAIT=1"), Files: []*os.File{out, nil, nil}})
	out.Close()
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(filepath.Dir(x.target), "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err = errors.Join(x.begin(t, x.manifest("1.1.0", v2), x.key), x.h.data(v2), x.h.finish(context.Background()))
	x.h.close()
	if err != nil {
		t.Error(err)
	}
	if b, err := os.ReadFile(x.target); err != nil || !bytes.Equal(b, v2) {
		t.Errorf("not installed (%v)", err)
	}
	if got, want := entries(t, x.target), entries(t, plain); got != want {
		t.Errorf("access list:\n%s\nwant\n%s", got, want)
	}
	in.Close()
	run.Wait()
	// The next helper removes what still ran.
	os.Remove(plain)
	olds := func() int {
		m, _ := filepath.Glob(filepath.Join(filepath.Dir(x.target), ".app."+helperOldTag+"-*"))
		return len(m)
	}
	if olds() != 1 {
		t.Errorf("%d files moved aside", olds())
	}
	h, err := newUpdateHelper(x.u)
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	body, sig, _ := SignManifest(x.manifest("1.1.0", v2), x.key)
	if err := h.begin(body, sig); err != nil {
		t.Error(err)
	}
	if olds() != 0 {
		t.Error("the old program stayed")
	}
}

func TestWaitForStdin(t *testing.T) {
	if os.Getenv("RADGO_TEST_WAIT") == "" {
		t.Skip("TestHelperSwapWindows runs it")
	}
	io.Copy(io.Discard, os.Stdin)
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

// entries is dacl without the file's name, the layout and whether an entry
// is marked as inherited: in a folder whose own list is from a token, as
// on GitHub's runners, a new file's entries are not.
func entries(t *testing.T, p string) string {
	t.Helper()
	return strings.Join(strings.Fields(strings.NewReplacer(p, "", "(I)", "").Replace(dacl(t, p))), " ")
}

// The new program is for administrators only until it is checked, and then
// has what its folder gives.
func TestPrivateThenPublic(t *testing.T) {
	needOwner(t)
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
	if err := publish(private); err != nil {
		t.Fatal(err)
	}
	// The same list.
	if got, want := entries(t, private), entries(t, plain); got != want {
		t.Errorf("public:\n%s\nwant\n%s", got, want)
	}
}
