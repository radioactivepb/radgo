package renameat2

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

// number returns the renameat2 system call number for this architecture
// (from the kernel's syscall tables), or 0 when unknown. Package syscall
// has SYS_RENAMEAT2 only on some architectures.
func number() uintptr {
	switch runtime.GOARCH {
	case "amd64":
		return 316
	case "386":
		return 353
	case "arm":
		return 382
	case "arm64", "riscv64", "loong64":
		return 276
	case "ppc64", "ppc64le":
		return 357
	case "s390x":
		return 347
	case "mips", "mipsle":
		return 4351 // o32: 4000 + 351
	case "mips64", "mips64le":
		return 5311 // n64: 5000 + 311
	}
	return 0
}

const (
	atFDCWD         = -0x64
	renameNoreplace = 0x1
)

// NoReplace renames src to dst with renameat2(RENAME_NOREPLACE), which
// fails with EEXIST instead of replacing an existing dst.
//
// called reports whether the system call was made. If it was, err is nil
// or the call's bare syscall.Errno: ENOSYS from a kernel without the
// call, EINVAL from a file system without the flag (and, as for any
// rename, for a folder moved into itself). If it was not, nothing was
// done and err is errors.ErrUnsupported (no known system call number) or
// syscall.EINVAL (a NUL byte in a path).
func NoReplace(src, dst string) (called bool, err error) {
	num := number()
	if num == 0 {
		return false, errors.ErrUnsupported
	}
	s, err := syscall.BytePtrFromString(src)
	if err != nil {
		return false, err
	}
	d, err := syscall.BytePtrFromString(dst)
	if err != nil {
		return false, err
	}
	cwd := atFDCWD
	_, _, e := syscall.Syscall6(num, uintptr(cwd), uintptr(unsafe.Pointer(s)),
		uintptr(cwd), uintptr(unsafe.Pointer(d)), renameNoreplace, 0)
	if e != 0 {
		return true, e
	}
	return true, nil
}
