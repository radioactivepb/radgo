package filesync

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Windows lists names that it does not open. They are reported as such
// names on every sync, and do not make the sync fail.
func TestDeviceNamesHere(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "ok=1")
	bad := []string{"aux", "COM1", "nul.txt", "dot.", "space "}
	t.Cleanup(func() { // the test's folder cannot be removed with them
		for _, n := range bad {
			os.Remove(`\\?\` + p.a.dir + `\` + n)
		}
	})
	for _, n := range bad {
		if err := os.WriteFile(`\\?\`+p.a.dir+`\`+n, []byte("mine"), 0o644); err != nil {
			t.Skipf("cannot make %q: %v", n, err)
		}
	}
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

// hold opens a file as a program does that wants it for itself. It asks to
// write too: os.Open and os.Root open files with backup semantics, and for
// an administrator, as on GitHub's runners, that gets past a program that
// only reads. The sync then reads the file as well, which is fine, since
// nobody can be writing to it.
func hold(t *testing.T, path string) syscall.Handle {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !errors.Is(err, errorSharingViolation) {
		syscall.CloseHandle(h)
		t.Fatalf("reading a held file: %v", err)
	}
	return h
}

// A file that another program holds for itself is reported with Windows'
// error, and synced when it is free.
func TestHeldFile(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "f=1")
	p.sync()
	p.write(p.a, "f=2 is longer")
	h := hold(t, filepath.Join(p.b.dir, "f"))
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

// Windows 11 opens "nul.txt" like any file. One that another program holds
// is not skipped for its name: then its record would go, and once it is free
// it would look like two files that differ.
func TestHeldDeviceName(t *testing.T) {
	p := newPair(t, nil)
	full := func(d realDisk) string { return `\\?\` + d.dir + `\nul.txt` }
	t.Cleanup(func() {
		os.Remove(full(p.a))
		os.Remove(full(p.b))
	})
	for _, d := range []realDisk{p.a, p.b} {
		if err := os.WriteFile(full(d), []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(p.a.dir, "nul.txt")); err != nil {
		t.Skip("this Windows takes nul.txt for a device: ", err)
	}
	if r := p.sync(); has(r.Skipped, A, "nul.txt", ErrName) {
		t.Skip("nul.txt is not opened here")
	}
	if err := os.WriteFile(full(p.a), []byte("2 is longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := hold(t, full(p.a))
	r, err := p.s.Sync(ctx)
	syscall.CloseHandle(h)
	if err == nil || has(r.Skipped, A, "nul.txt", ErrName) {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	p.sync()
	list, err := os.ReadDir(p.b.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Name() != "nul.txt" && !isReserved(e.Name()) {
			t.Errorf("B has %q", e.Name())
		}
	}
	if b, err := os.ReadFile(full(p.b)); string(b) != "2 is longer" {
		t.Errorf("nul.txt on B: %q, %v", b, err)
	}
}

// A program that holds a file for a moment, as when it replaces it, does not
// keep the sync from flushing it.
func TestFlushOfHeldFile(t *testing.T) {
	for _, hook := range []string{"open", "flush"} {
		p := newPair(t, nil)
		p.write(p.a, "f=1")
		seen, unsure := 0, false
		p.s.onUnsure = func() { unsure = true }
		p.s.wrap = func(side Side, tr tree) tree {
			return hookTree{tr, func(op string, paths ...string) error {
				if side != A || op != "open" && op != "flush" || paths[0] != "f" {
					return nil
				}
				// The file is opened to be copied, and again to be flushed.
				if seen++; op == hook && seen >= 2 {
					hook = ""
					if op == "flush" {
						return errorSharingViolation
					}
					h := hold(t, p.a.p("f"))
					time.AfterFunc(12*time.Millisecond, func() { syscall.CloseHandle(h) })
				}
				return nil
			}}
		}
		p.sync()
		if hook != "" || unsure {
			t.Errorf("hook %q left, unsure %v", hook, unsure)
		}
		p.want(p.b, "f=1")
	}
}
