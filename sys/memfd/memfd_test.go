//go:build linux

package memfd

import (
	"syscall"
	"testing"
)

func TestCreateShareResize(t *testing.T) {
	f, err := Create("test", 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	copy(f.Data, "hello")

	// A second mapping of the same descriptor sees the same bytes.
	m, err := syscall.Mmap(f.FD, 0, 4096, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(m)
	if string(m[:5]) != "hello" {
		t.Fatalf("second mapping = %q", m[:5])
	}

	if err := f.Resize(8192); err != nil {
		t.Fatal(err)
	}
	if len(f.Data) != 8192 || string(f.Data[:5]) != "hello" {
		t.Fatalf("after resize: len %d, %q", len(f.Data), f.Data[:5])
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(f.FD, &st); err != nil {
		t.Fatal(err)
	}
	if st.Size != 8192 {
		t.Fatalf("size = %d", st.Size)
	}
}
