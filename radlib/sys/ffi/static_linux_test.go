//go:build linux && (amd64 || arm64 || 386) && !cgo

package ffi

import (
	"debug/elf"
	"errors"
	"testing"
)

// Without sys/ffi/dynlink a program that imports sys/ffi stays a static,
// cgo-free binary, and calls fail cleanly instead of crashing.
func TestStaticWithoutDynlink(t *testing.T) {
	f, err := elf.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			t.Fatal("test binary has PT_INTERP: something linked a dynamic loader")
		}
	}
	if libs, _ := f.ImportedLibraries(); len(libs) != 0 {
		t.Fatalf("DT_NEEDED %v", libs)
	}
	if _, err := Open("libc.so.6", RTLD_NOW); !errors.Is(err, ErrNoLoader) {
		t.Fatalf("Open = %v, want ErrNoLoader", err)
	}
	var fr Frame
	if err := fr.Call(1); !errors.Is(err, ErrNoLoader) {
		t.Fatalf("Call = %v, want ErrNoLoader", err)
	}
}
