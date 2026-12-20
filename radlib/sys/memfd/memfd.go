//go:build linux

// Package memfd creates anonymous, memory-backed files with memfd_create and
// maps them into the process. The file descriptor can be passed to another
// process (for example a Wayland compositor) that maps the same pages. It
// builds on Linux only: on other systems it has no Go files to compile.
//
// # Quick start
//
//	f, err := memfd.Create("buffer", 4096)
//	if err != nil { ... }
//	defer f.Close()
//	copy(f.Data, pixels)
//	// send f.FD to another process, for example over a Unix socket
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package memfd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Flags for memfd_create.
const (
	Cloexec      = 0x1
	AllowSealing = 0x2
)

// noexecSeal is MFD_NOEXEC_SEAL (Linux 6.3): the file can never be made
// executable. It implies AllowSealing.
const noexecSeal = 0x8

// File is an anonymous memory file mapped read-write into this process.
type File struct {
	FD   int
	Data []byte
}

// Create makes an anonymous file named name (for debugging only; it does not
// appear in the file system), sizes it and maps it shared and read-write.
// The descriptor is close-on-exec and allows sealing. Where the kernel
// supports it the file is also sealed against being made executable
// (MFD_NOEXEC_SEAL), which kernels with vm.memfd_noexec=2 require.
//
// Without memfd_create (Linux before 3.17, or a seccomp filter that
// refuses it with ENOSYS or EPERM) Create falls back to a file it creates
// and at once removes in XDG_RUNTIME_DIR, /dev/shm or the temporary
// directory: shared the same way, but not sealable.
func Create(name string, size int) (*File, error) {
	fd, err := Open(name, Cloexec|AllowSealing|noexecSeal)
	if errors.Is(err, syscall.EINVAL) {
		// Before Linux 6.3 the flag is unknown.
		fd, err = Open(name, Cloexec|AllowSealing)
	}
	if errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EPERM) {
		if tfd, terr := unlinkedFile(); terr == nil {
			fd, err = tfd, nil
		}
	}
	if err != nil {
		return nil, err
	}
	f := &File{FD: fd}
	if err := f.Resize(size); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return f, nil
}

// Open calls memfd_create and returns the raw descriptor, unsized and
// unmapped.
func Open(name string, flags int) (int, error) {
	if sysMemfdCreate == 0 {
		return -1, fmt.Errorf("memfd: memfd_create: %w", syscall.ENOSYS)
	}
	if strings.IndexByte(name, 0) >= 0 {
		return -1, fmt.Errorf("memfd: memfd_create: %w", syscall.EINVAL)
	}
	b := append([]byte(name), 0)
	fd, _, errno := syscall.Syscall(sysMemfdCreate, uintptr(unsafe.Pointer(&b[0])), uintptr(flags), 0)
	if errno != 0 {
		return -1, fmt.Errorf("memfd: memfd_create: %w", errno)
	}
	return int(fd), nil
}

// Resize changes the file size and remaps it. Slices of the previous Data
// become invalid. A size of zero leaves the file unmapped.
func (f *File) Resize(size int) error {
	if f.Data != nil {
		if err := syscall.Munmap(f.Data); err != nil {
			return fmt.Errorf("memfd: munmap: %w", err)
		}
		f.Data = nil
	}
	if err := syscall.Ftruncate(f.FD, int64(size)); err != nil {
		return fmt.Errorf("memfd: ftruncate: %w", err)
	}
	if size == 0 {
		return nil
	}
	b, err := syscall.Mmap(f.FD, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("memfd: mmap: %w", err)
	}
	f.Data = b
	return nil
}

// Close unmaps and closes the file and sets FD to -1. Closing it again
// returns syscall.EBADF without closing anything.
func (f *File) Close() error {
	if f.Data != nil {
		syscall.Munmap(f.Data)
		f.Data = nil
	}
	if f.FD < 0 {
		return syscall.EBADF
	}
	fd := f.FD
	f.FD = -1
	return syscall.Close(fd)
}

var unlinkedSeq atomic.Uint64

// unlinkedFile opens a new file, private to this user, in the first
// usable of XDG_RUNTIME_DIR, /dev/shm and the temporary directory, and
// removes its name. O_EXCL makes a name another user created first (or a
// link planted there) an error rather than something to open.
func unlinkedFile() (int, error) {
	var dirs []string
	if d := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) {
		dirs = append(dirs, d)
	}
	dirs = append(dirs, "/dev/shm", os.TempDir())
	err := error(syscall.ENOENT)
	for _, dir := range dirs {
		for range 16 {
			path := filepath.Join(dir, fmt.Sprintf(".memfd-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), unlinkedSeq.Add(1)))
			var fd int
			fd, err = syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
			if err == syscall.EEXIST {
				continue
			}
			if err != nil {
				break
			}
			if err = syscall.Unlink(path); err != nil {
				syscall.Close(fd)
				break
			}
			return fd, nil
		}
	}
	return -1, fmt.Errorf("memfd: no memfd_create, and no temporary file: %w", err)
}
