//go:build linux

package memfd

import (
	"os"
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

func TestCreateNoexecSeal(t *testing.T) {
	// Where the kernel knows MFD_NOEXEC_SEAL, Create's file carries
	// F_SEAL_EXEC: a shared pixel buffer has no reason to be executable,
	// and with vm.memfd_noexec=2 (Linux 6.3-6.5) a memfd without the flag
	// is refused.
	const fGetSeals, fSealExec, mfdNoexecSeal = 1034, 0x20, 0x8
	probe, err := Open("probe", Cloexec|mfdNoexecSeal)
	if err != nil {
		t.Skipf("kernel without MFD_NOEXEC_SEAL: %v", err)
	}
	syscall.Close(probe)
	f, err := Create("test", 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seals, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(f.FD), fGetSeals, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	if seals&fSealExec == 0 {
		t.Fatalf("seals = %#x, want F_SEAL_EXEC", seals)
	}
	// Sealing stays open to the caller (a compositor may want
	// F_SEAL_SHRINK), and the file still grows.
	if err := f.Resize(8192); err != nil {
		t.Fatal(err)
	}
}

func TestCreateWithoutMemfd(t *testing.T) {
	// Linux before 3.17 (or a seccomp filter) has no memfd_create; Create
	// must still give a shareable, nameless, close-on-exec file.
	saved := sysMemfdCreate
	sysMemfdCreate = 0
	defer func() { sysMemfdCreate = saved }()
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)

	f, err := Create("test", 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	copy(f.Data, "hello")
	m, err := syscall.Mmap(f.FD, 0, 4096, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(m)
	if string(m[:5]) != "hello" {
		t.Fatalf("second mapping = %q", m[:5])
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(f.FD, &st); err != nil {
		t.Fatal(err)
	}
	if st.Nlink != 0 || st.Mode&0o077 != 0 {
		t.Errorf("nlink %d, mode %o: want an unlinked private file", st.Nlink, st.Mode&0o777)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("left %d names in the runtime directory", len(ents))
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(f.FD), syscall.F_GETFD, 0)
	if errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
		t.Errorf("F_GETFD = %#x, %v: want close-on-exec", flags, errno)
	}
}
