//go:build windows

package autostart

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func TestEscapeArgMatchesSyscall(t *testing.T) {
	for _, s := range []string{"", "a", "a b", `a"b`, `a\b`, `a\\"b`, `a b\`, `a b\\`, `"`, `\`, `\"`, "tab\there", `x\\\"y z`} {
		if got, want := escapeArg(s), syscall.EscapeArg(s); got != want {
			t.Errorf("escapeArg(%q) = %q, syscall.EscapeArg = %q", s, got, want)
		}
	}
}

// TestRunKey enables, checks, disables through Task Manager's value,
// re-enables and removes an entry under a test-only ID in the real HKCU.
func TestRunKey(t *testing.T) {
	id := fmt.Sprintf("radlib-autostart-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { Disable(context.Background(), id) })
	ctx := context.Background()
	app := App{ID: id, Exec: []string{`C:\Program Files\radlib test\x.exe`}, Args: []string{"--min", `say "hi"`}}
	if err := Enable(ctx, app); err != nil {
		t.Fatal(err)
	}
	got, err := win32.RegString(win32.HKEY_CURRENT_USER, runKey, id)
	if want := `"C:\Program Files\radlib test\x.exe" --min "say \"hi\""`; err != nil || got != want {
		t.Errorf("Run value = %q, %v; want %q", got, err, want)
	}
	if on, err := Enabled(id); err != nil || !on {
		t.Fatalf("Enabled = %v, %v after Enable", on, err)
	}
	// Turn it off as Task Manager does: 03 00 00 00 and a FILETIME.
	setBinary(t, approvedKey, id, []byte{3, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8})
	if on, err := Enabled(id); err != nil || on {
		t.Fatalf("Enabled = %v, %v with StartupApproved off", on, err)
	}
	if err := Enable(ctx, app); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(id); err != nil || !on {
		t.Fatalf("Enabled = %v, %v after Enable turned it back on", on, err)
	}
	setBinary(t, approvedKey, id, []byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if on, err := Enabled(id); err != nil || !on {
		t.Fatalf("Enabled = %v, %v with StartupApproved on", on, err)
	}
	if err := Disable(ctx, id); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(id); err != nil || on {
		t.Fatalf("Enabled = %v, %v after Disable", on, err)
	}
	if _, err := regBinary(approvedKey, id); err != errorFileNotFound {
		t.Errorf("StartupApproved value left behind: %v", err)
	}
	if err := Disable(ctx, id); err != nil {
		t.Errorf("second Disable: %v", err)
	}
}

func TestRunKeyBadInput(t *testing.T) {
	ctx := context.Background()
	if err := Enable(ctx, App{ID: `a\b`, Exec: []string{`C:\x.exe`}}); err == nil {
		t.Error("an ID with a backslash was accepted")
	}
	id := fmt.Sprintf("radlib-autostart-long-%d", os.Getpid())
	t.Cleanup(func() { Disable(context.Background(), id) })
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'a'
	}
	if err := Enable(ctx, App{ID: id, Exec: []string{`C:\x.exe`, string(long)}}); err == nil {
		t.Error("a 300-character command line was accepted")
	}
	if on, _ := Enabled(id); on {
		t.Error("a refused Enable left a Run value")
	}
}

// setBinary writes a REG_BINARY value under HKCU.
func setBinary(t *testing.T, key, value string, data []byte) {
	t.Helper()
	var (
		create   = advapi32.Proc("RegCreateKeyExW")
		set      = advapi32.Proc("RegSetValueExW")
		closeKey = advapi32.Proc("RegCloseKey")
	)
	kp, _ := syscall.UTF16PtrFromString(key)
	vp, _ := syscall.UTF16PtrFromString(value)
	var h uintptr
	if r, _, _ := create.Call(uintptr(win32.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(kp)), 0, 0, 0,
		0x0002 /* KEY_SET_VALUE */, 0, uintptr(unsafe.Pointer(&h)), 0); r != 0 {
		t.Fatalf("RegCreateKeyExW: %v", syscall.Errno(r))
	}
	defer closeKey.Call(h)
	if r, _, _ := set.Call(h, uintptr(unsafe.Pointer(vp)), 0, 3, /* REG_BINARY */
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))); r != 0 {
		t.Fatalf("RegSetValueExW: %v", syscall.Errno(r))
	}
}
