package filesync

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

// setAttr sets an extended attribute.
func setAttr(t *testing.T, path string) {
	t.Helper()
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	name, value := []byte("win.radon.filesync\x00"), []byte("value")
	_, _, e := syscall.Syscall6(syscall.SYS_SETXATTR, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&name[0])),
		uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
	if e != 0 {
		t.Skip("no attributes here: ", e)
	}
}

// TestSidecarsHere checks makesSidecars against what macOS does in the
// test's folder, and syncs files that have attributes. Run it with TMPDIR
// and GOTMPDIR on an exFAT or FAT drive too.
func TestSidecarsHere(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "d/y=2")
	setAttr(t, p.a.p("x"))
	setAttr(t, p.a.p("d"))
	setAttr(t, p.a.p("d/y"))
	_, err := os.Lstat(filepath.Join(p.a.dir, "._x"))
	f, oerr := os.Open(p.a.dir)
	if oerr != nil {
		t.Fatal(oerr)
	}
	defer f.Close()
	if got := makesSidecars(f); got != (err == nil) {
		t.Errorf("makesSidecars is %v, but looking at ._x gives %v", got, err)
	}
	for range 2 {
		if r := p.sync(); len(r.Skipped) != 0 {
			t.Errorf("skipped: %v", r.Skipped)
		}
	}
	if a := p.actions(); len(a) != 0 {
		t.Errorf("then: %v", a)
	}
	p.wantBoth("x=1", "d/y=2")
	p.write(p.b, "x=3")
	setAttr(t, p.b.p("x"))
	p.a.removeAll("d")
	p.sync()
	p.wantBoth("x=3")
}
