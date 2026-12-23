//go:build darwin || (linux && (amd64 || arm64 || 386))

package ffi

import (
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

func TestNewCallbackErrors(t *testing.T) {
	if _, err := NewCallback(nil); err == nil {
		t.Fatal("NewCallback(nil) succeeded")
	}
	cb, err := NewCallback(func(*CallbackArgs) {})
	if !callbacksSupported {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if cb.Addr() == 0 || cb.Addr() != cbSlotAddr(cb.slot) || cb.Err() != nil {
		t.Fatalf("Addr %#x slot %d Err %v", cb.Addr(), cb.slot, cb.Err())
	}
	cb.Free()
	cb.Free()
	if cb.Addr() != 0 {
		t.Fatal("Addr after Free")
	}
}

func TestCallbackArgsHelpers(t *testing.T) {
	stack := []uintptr{100, 101, 102}
	a := &CallbackArgs{stack: uintptr(unsafe.Pointer(&stack[0]))}
	for i := range a.Ints {
		a.Ints[i] = uintptr(i)
	}
	n := int(intRegs) // 0 on 386
	if n > 0 && a.Int(n-1) != uintptr(n-1) {
		t.Fatalf("Int(%d) = %d", n-1, a.Int(n-1))
	}
	if a.Int(n+2) != 102 || a.Stack(1) != 101 {
		t.Fatalf("Int(%d) = %d, Stack(1) = %d", n+2, a.Int(n+2), a.Stack(1))
	}
	a.Floats[1] = 0
	a.SetFloat32Result(2.5)
	a.Floats[1] = a.F[0]
	if a.Float32(1) != 2.5 {
		t.Fatalf("Float32 = %v", a.Float32(1))
	}
	runtime.KeepAlive(stack)
	p := &CallbackPanic{Value: "x"}
	if p.Error() != "ffi: callback panicked: x" {
		t.Fatal(p.Error())
	}
}

// TestCallbackSlotTable assembles the callback entry points and checks
// that the table has MaxCallbacks entries of exactly cbSlotSize bytes:
// cbcommon finds the slot from the return address, so a padded or
// differently encoded entry would call the wrong handler.
func TestCallbackSlotTable(t *testing.T) {
	if testing.Short() {
		t.Skip("assembles with the go command")
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command:", err)
	}
	root, err := exec.Command(gocmd, "env", "GOROOT").Output()
	if err != nil {
		t.Skip("go env GOROOT:", err)
	}
	inc := filepath.Join(strings.TrimSpace(string(root)), "pkg", "include")
	addrRE := regexp.MustCompile(`\t0x([0-9a-f]+)\t`)
	for _, c := range []struct {
		src, goos, arch string
		size            uint64
	}{
		{"callback_linux_amd64.s", "linux", "amd64", 5},
		{"callback_darwin_amd64.s", "darwin", "amd64", 5},
		{"callback_linux_arm64.s", "linux", "arm64", 8},
		{"callback_darwin_arm64.s", "darwin", "arm64", 8},
	} {
		for _, mode := range []string{"", "-dynlink"} {
			obj := filepath.Join(t.TempDir(), "out.o")
			args := []string{"tool", "asm", "-p", "ffi", "-I", inc, "-o", obj}
			if mode != "" {
				args = append(args, mode)
			}
			asm := exec.Command(gocmd, append(args, c.src)...)
			asm.Env = append(asm.Environ(), "GOOS="+c.goos, "GOARCH="+c.arch)
			if out, err := asm.CombinedOutput(); err != nil {
				t.Fatalf("assemble %s %s: %v\n%s", c.src, mode, err, out)
			}
			out, err := exec.Command(gocmd, "tool", "objdump", "-s", `ffi\.cbslots$`, obj).CombinedOutput()
			if err != nil {
				t.Fatalf("objdump %s: %v\n%s", c.src, err, out)
			}
			var calls []uint64
			for _, line := range strings.Split(string(out), "\n") {
				m := addrRE.FindStringSubmatch(line)
				if m == nil {
					continue
				}
				if !strings.Contains(line, "CALL") {
					continue
				}
				a, _ := strconv.ParseUint(m[1], 16, 64)
				calls = append(calls, a)
			}
			if len(calls) != MaxCallbacks {
				t.Fatalf("%s %s: %d entries, want %d", c.src, mode, len(calls), MaxCallbacks)
			}
			for i := 1; i < len(calls); i++ {
				if calls[i]-calls[i-1] != c.size {
					t.Fatalf("%s %s: entry %d is %d bytes after the previous one, want %d", c.src, mode, i, calls[i]-calls[i-1], c.size)
				}
			}
		}
	}
}
