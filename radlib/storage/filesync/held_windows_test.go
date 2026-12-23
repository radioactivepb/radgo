package filesync

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// Windows lists names that it does not open. They are reported as such
// names on every sync, and do not make the sync fail.
func TestDeviceNamesHere(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "ok=1")
	bad := []string{"aux", "COM1", "nul.txt", "dot.", "space "}
	for _, n := range bad {
		if err := os.WriteFile(`\\?\`+p.a.dir+`\`+n, []byte("mine"), 0o644); err != nil {
			t.Skipf("cannot make %q: %v", n, err)
		}
	}
	t.Cleanup(func() {
		for _, n := range bad {
			os.Remove(`\\?\` + p.a.dir + `\` + n)
		}
	})
	for range 2 {
		r := p.sync()
		for _, n := range bad {
			if !has(r.Skipped, A, n, ErrName) {
				t.Errorf("%q is not skipped: %v", n, r.Skipped)
			}
		}
		p.want(p.b, "ok=1")
	}
	for _, n := range bad {
		if b, err := os.ReadFile(`\\?\` + p.a.dir + `\` + n); string(b) != "mine" {
			t.Errorf("%q: %q, %v", n, b, err)
		}
	}
}

// A file that another program holds for itself is reported with Windows'
// error, and synced when it is free.
func TestHeldFile(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "f=1")
	p.sync()
	p.write(p.a, "f=2 is longer")
	name, err := syscall.UTF16PtrFromString(filepath.Join(p.b.dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.s.Sync(ctx)
	syscall.CloseHandle(h)
	if err == nil || !slices.ContainsFunc(r.Failed, func(f Problem) bool {
		return f.Path == "f" && strings.Contains(f.Err.Error(), errorSharingViolation.Error())
	}) {
		t.Errorf("Sync: %v", err)
	}
	p.sync()
	p.want(p.b, "f=2 is longer")
}
