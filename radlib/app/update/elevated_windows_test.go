package update

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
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
	unlock, err := lockTarget(filepath.Join(t.TempDir(), "try"))
	const errorInvalidOwner = syscall.Errno(1307)
	if errors.Is(err, errorInvalidOwner) {
		t.Skip("needs administrator rights")
	}
	if err != nil {
		t.Fatal(err)
	}
	unlock()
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

var (
	advapi32                    = win32.NewDLL("advapi32.dll")
	procCreateRestrictedToken   = advapi32.Proc("CreateRestrictedToken")
	procImpersonateLoggedOnUser = advapi32.Proc("ImpersonateLoggedOnUser")
	procRevertToSelf            = advapi32.Proc("RevertToSelf")
	kernel32                    = win32.NewDLL("kernel32.dll")
	procDeviceIoControl         = kernel32.Proc("DeviceIoControl")
)

// asUser runs f with this user's rights but not an administrator's.
func asUser(t *testing.T, f func()) {
	t.Helper()
	var self, user syscall.Token
	p, _ := syscall.GetCurrentProcess()
	if err := syscall.OpenProcessToken(p, syscall.TOKEN_ALL_ACCESS, &self); err != nil {
		t.Fatal(err)
	}
	defer self.Close()
	admins, err := syscall.StringToSid("S-1-5-32-544")
	if err != nil {
		t.Fatal(err)
	}
	const disableMaxPrivilege = 1
	off := syscall.SIDAndAttributes{Sid: admins}
	if r, _, err := procCreateRestrictedToken.Call(uintptr(self), disableMaxPrivilege, 1, uintptr(unsafe.Pointer(&off)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&user))); r == 0 {
		t.Fatal(err)
	}
	defer user.Close()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, err := procImpersonateLoggedOnUser.Call(uintptr(user)); r == 0 {
		t.Fatal(err)
	}
	defer procRevertToSelf.Call()
	f()
}

// openAttributes opens p as any user can who may list its folder.
func openAttributes(t *testing.T, p string) (h syscall.Handle, err error) {
	t.Helper()
	n, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	const readAttributes, shareAll = 0x80, 7
	asUser(t, func() {
		h, err = syscall.CreateFile(n, readAttributes, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	})
	return h, err
}

// oplock is one that a user has on a file or folder.
type oplock struct {
	in struct {
		version, size uint16
		level, flags  uint32
	}
	out [32]byte
	ov  syscall.Overlapped
}

// take asks for the oplock that caches reads and the handle, which keeps
// others waiting until the handle is closed.
func (o *oplock) take(t *testing.T, h syscall.Handle, level uint32) {
	t.Helper()
	const requestOplock, request, ioPending = 0x90240, 1, syscall.Errno(997)
	o.in.version, o.in.size, o.in.level, o.in.flags = 1, 12, level, request
	r, _, err := procDeviceIoControl.Call(uintptr(h), requestOplock, uintptr(unsafe.Pointer(&o.in)), 12,
		uintptr(unsafe.Pointer(&o.out)), uintptr(len(o.out)), 0, uintptr(unsafe.Pointer(&o.ov)))
	if r != 0 || err != ioPending {
		t.Fatalf("oplock: %v", err)
	}
}

// No user can open the new program before it is in its place, not for its
// attributes either: an oplock on such a handle makes a rename wait.
func TestStageOutOfReach(t *testing.T) {
	needOwner(t)
	v1, v2 := binaries()
	x := newHostile(t, v1)
	if err := errors.Join(x.begin(t, x.manifest("1.1.0", v2), x.key), x.h.data(v2)); err != nil {
		t.Fatal(err)
	}
	h, err := openAttributes(t, x.target)
	if err != nil {
		t.Fatalf("the test's user cannot open the program itself: %v", err)
	}
	syscall.CloseHandle(h)
	reach := func(when string) {
		if h, err := openAttributes(t, x.h.path); err == nil {
			syscall.CloseHandle(h)
			t.Errorf("a user opened the new program %s", when)
		} else if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s: %v", when, err)
		}
	}
	reach("while it is written")
	want := entries(t, x.target)
	elevateSys.publish = func(staged string, list []byte) error {
		reach("before the swap")
		return publish(staged, list)
	}
	if err := x.h.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, x.target); got != want {
		t.Errorf("access list:\n%s\nwant\n%s", got, want)
	}
	x.h.close()
	x.onlyApp(t)
}

// A user can make the swap wait with an oplock on the old program, but
// then the program is still there; and not with one on its folder.
func TestSwapWaitsWithTheProgramThere(t *testing.T) {
	needOwner(t)
	v1, v2 := binaries()
	const r, rh, rwh = 1, 3, 7
	for _, c := range []struct {
		folder bool
		level  uint32
	}{{true, r}, {true, rh}, {false, rh}, {false, rwh}} {
		x := newHostile(t, v1)
		if err := errors.Join(x.begin(t, x.manifest("1.1.0", v2), x.key), x.h.data(v2)); err != nil {
			t.Fatal(err)
		}
		x.h.self.Close() // no exclusive oplock while it is open
		p := x.target
		if c.folder {
			p = filepath.Dir(p)
		}
		h, err := openAttributes(t, p)
		if err != nil {
			t.Fatal(err)
		}
		lock := new(oplock)
		var pin runtime.Pinner
		pin.Pin(lock)
		lock.take(t, h, c.level)
		x.h.f.Close()
		done := make(chan error, 1)
		go func() { done <- x.h.swap() }()
		waited := false
		select {
		case err = <-done:
		case <-time.After(3 * time.Second):
			waited = true
			if _, err := os.Lstat(x.target); err != nil {
				t.Errorf("%+v: while it waits: %v", c, err)
			}
		}
		syscall.CloseHandle(h)
		if waited {
			err = <-done
		}
		t.Logf("%+v: waited %v", c, waited)
		if c.folder && waited {
			t.Errorf("%+v: an oplock on the folder keeps the swap waiting", c)
		}
		if b, rerr := os.ReadFile(x.target); err != nil || rerr != nil || !bytes.Equal(b, v2) {
			t.Errorf("%+v: %v, %v", c, err, rerr)
		}
		x.h.close()
		pin.Unpin()
	}
}
