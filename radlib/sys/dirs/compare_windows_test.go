package dirs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// A junction needs no special right, unlike a symbolic link.
func TestCompareJunction(t *testing.T) {
	d := t.TempDir()
	real := mkdir(t, filepath.Join(d, "real"))
	mkdir(t, filepath.Join(real, "sub"))
	other := mkdir(t, filepath.Join(d, "other"))
	in := filepath.Join(other, "in")
	later := filepath.Join(other, "later")
	for link, target := range map[string]string{in: filepath.Join(real, "sub"), later: filepath.Join(d, "gone")} {
		mkdir(t, target)
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
	}
	if err := os.Remove(filepath.Join(d, "gone")); err != nil {
		t.Fatal(err)
	}
	check(t, in, filepath.Join(real, "sub"), Same)
	check(t, in, real, Inside)
	check(t, filepath.Join(in, "new"), real, Inside)
	check(t, in, other, Apart)
	check(t, filepath.Join(later, "x"), filepath.Join(d, "gone"), Inside)
}

func TestCompareShortName(t *testing.T) {
	d := t.TempDir()
	long := mkdir(t, filepath.Join(d, "a folder with a long name"))
	in, err := syscall.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	var buf [1024]uint16
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetShortPathNameW")
	n, _, err := proc.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		t.Skip("no short name:", err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if !strings.Contains(filepath.Base(short), "~") {
		t.Skip("this drive makes no short names")
	}
	check(t, short, long, Same)
	check(t, filepath.Join(short, "new"), long, Inside)
	check(t, filepath.Join(short, "new"), filepath.Join(long, "new"), Same)
}

// A junction may name its target by the volume's own name instead of a
// drive letter.
func TestCompareJunctionVolumeName(t *testing.T) {
	d := t.TempDir()
	sub := mkdir(t, filepath.Join(d, "real", "sub"))
	vol := filepath.VolumeName(sub)
	root, err := syscall.UTF16PtrFromString(vol + `\`)
	if err != nil {
		t.Fatal(err)
	}
	var buf [64]uint16
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetVolumeNameForVolumeMountPointW")
	if r, _, err := proc.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r == 0 {
		t.Skip("no volume name:", err)
	}
	target := syscall.UTF16ToString(buf[:]) + strings.TrimPrefix(sub, vol+`\`)
	link := filepath.Join(d, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("mklink: %v: %s", err, out)
	}
	check(t, link, sub, Same)
	check(t, link, filepath.Join(d, "real"), Inside)
	check(t, filepath.Join(link, "new"), filepath.Join(d, "real"), Inside)
}
