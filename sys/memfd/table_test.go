//go:build linux

package memfd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Expected values come from memfd_create(2) and ftruncate(2): an unknown
// flag or a name with a NUL is EINVAL, a name of 250 bytes is the longest
// the kernel takes (NAME_MAX-5), and /proc/self/fd/N reads
// "/memfd:<name> (deleted)" for a memfd.

func fdSize(t *testing.T, fd int) int64 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		t.Fatal(err)
	}
	return st.Size
}

func TestOpenTable(t *testing.T) {
	tests := []struct {
		name  string
		fname string
		flags int
		want  error // nil: success
	}{
		{"plain", "a", 0, nil},
		{"cloexec", "a", Cloexec, nil},
		{"allow sealing", "a", AllowSealing, nil},
		{"empty name", "", 0, nil},
		{"longest name", strings.Repeat("x", 249), 0, nil},
		{"too long name", strings.Repeat("x", 250), 0, syscall.EINVAL},
		{"NUL in name", "a\x00b", 0, syscall.EINVAL},
		{"unknown flag", "a", 0x4000, syscall.EINVAL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fd, err := Open(tt.fname, tt.flags)
			if tt.want != nil {
				if !errors.Is(err, tt.want) || fd != -1 {
					t.Fatalf("Open = %d, %v, want %v", fd, err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(fd)
			if n := fdSize(t, fd); n != 0 {
				t.Errorf("new file size = %d, want 0", n)
			}
			link, err := os.Readlink("/proc/self/fd/" + itoa(fd))
			if err != nil {
				t.Skip("no /proc:", err)
			}
			if want := "/memfd:" + tt.fname + " (deleted)"; link != want {
				t.Errorf("link = %q, want %q", link, want)
			}
			flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
			if errno != 0 {
				t.Fatal(errno)
			}
			if got, want := flags&syscall.FD_CLOEXEC != 0, tt.flags&Cloexec != 0; got != want {
				t.Errorf("FD_CLOEXEC = %v, want %v", got, want)
			}
			const fGetSeals = 1034
			// Without MFD_ALLOW_SEALING the file starts with F_SEAL_SEAL.
			const fSealSeal = 0x1
			seals, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), fGetSeals, 0)
			if errno != 0 {
				t.Fatal(errno)
			}
			if got, want := seals&fSealSeal != 0, tt.flags&AllowSealing == 0; got != want {
				t.Errorf("F_SEAL_SEAL set = %v, want %v", got, want)
			}
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestResizeSequence(t *testing.T) {
	f, err := Create("seq", 0)
	if err != nil {
		t.Fatal(err)
	}
	if f.Data != nil || fdSize(t, f.FD) != 0 {
		t.Fatalf("size 0: Data %v, size %d", f.Data, fdSize(t, f.FD))
	}
	steps := []int{4096, 8192, 100, 0, 1, 4096}
	for _, n := range steps {
		if err := f.Resize(n); err != nil {
			t.Fatalf("Resize(%d): %v", n, err)
		}
		if len(f.Data) != n || fdSize(t, f.FD) != int64(n) {
			t.Fatalf("Resize(%d): len %d, file size %d", n, len(f.Data), fdSize(t, f.FD))
		}
		if n == 0 && f.Data != nil {
			t.Fatal("size 0 must leave the file unmapped")
		}
	}
	// New space reads as zero, as ftruncate(2) says.
	for i, b := range f.Data {
		if b != 0 {
			t.Fatalf("byte %d = %d after regrow", i, b)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if f.Data != nil {
		t.Error("Close left Data set")
	}
	if err := f.Close(); !errors.Is(err, syscall.EBADF) {
		t.Errorf("second Close = %v, want EBADF", err)
	}
}

func TestResizeKeepsPrefixOnShrink(t *testing.T) {
	f, err := Create("shrink", 16)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	copy(f.Data, "0123456789abcdef")
	if err := f.Resize(4); err != nil {
		t.Fatal(err)
	}
	if string(f.Data) != "0123" {
		t.Errorf("after shrink = %q", f.Data)
	}
	if err := f.Resize(8); err != nil {
		t.Fatal(err)
	}
	if string(f.Data) != "0123\x00\x00\x00\x00" {
		t.Errorf("after regrow = %q", f.Data)
	}
}

func TestResizeErrors(t *testing.T) {
	f, err := Create("err", 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Resize(-1); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Resize(-1) = %v, want EINVAL", err)
	}
	g := &File{FD: -1}
	if err := g.Resize(10); !errors.Is(err, syscall.EBADF) {
		t.Errorf("Resize on bad fd = %v, want EBADF", err)
	}
}

func TestUnlinkedFileDirs(t *testing.T) {
	good := t.TempDir()
	tests := []struct {
		name string
		xdg  string
		in   string // directory the file must have been made in, "" for any
	}{
		{"xdg dir is used first", good, good},
		{"relative xdg dir is ignored", "relative/dir", ""},
		{"missing xdg dir falls through", filepath.Join(good, "missing"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", tt.xdg)
			fd, err := unlinkedFile()
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(fd)
			if fdSize(t, fd) != 0 {
				t.Error("file not empty")
			}
			var st syscall.Stat_t
			if err := syscall.Fstat(fd, &st); err != nil {
				t.Fatal(err)
			}
			if st.Nlink != 0 {
				t.Errorf("nlink = %d, want 0 (name removed)", st.Nlink)
			}
			if st.Mode&0o777 != 0o600 && st.Mode&0o077 != 0 {
				t.Errorf("mode = %o, want private", st.Mode&0o777)
			}
			if tt.in != "" {
				if ents, _ := os.ReadDir(tt.in); len(ents) != 0 {
					t.Errorf("left %d names in %s", len(ents), tt.in)
				}
			}
		})
	}
}
