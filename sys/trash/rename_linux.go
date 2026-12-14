//go:build linux

package trash

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// renameat2Num returns the renameat2 system call number for this
// architecture (from the kernel's syscall tables), or 0 when unknown.
// Package syscall has SYS_RENAMEAT2 only on some architectures.
func renameat2Num() uintptr {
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

// renameNoReplace renames src to dst with renameat2(RENAME_NOREPLACE),
// which fails with EEXIST instead of replacing an existing dst.
// supported is false, and nothing was done, when the kernel or the file
// system does not offer it (ENOSYS, EINVAL); the caller then falls back.
func renameNoReplace(src, dst string) (supported bool, err error) {
	num := renameat2Num()
	if num == 0 {
		return false, nil
	}
	s, err := syscall.BytePtrFromString(src)
	if err != nil {
		return true, &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	d, err := syscall.BytePtrFromString(dst)
	if err != nil {
		return true, &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	cwd := atFDCWD
	_, _, e := syscall.Syscall6(num, uintptr(cwd), uintptr(unsafe.Pointer(s)),
		uintptr(cwd), uintptr(unsafe.Pointer(d)), renameNoreplace, 0)
	switch e {
	case 0:
		return true, nil
	case syscall.ENOSYS, syscall.EINVAL:
		return false, nil
	}
	return true, &os.LinkError{Op: "rename", Old: src, New: dst, Err: e}
}
