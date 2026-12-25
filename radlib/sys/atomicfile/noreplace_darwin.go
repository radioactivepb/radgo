package atomicfile

import (
	"context"
	"os"
	"syscall"
	"unsafe"
)

// From xnu's bsd/kern/syscalls.master and bsd/sys/fcntl.h and stdio.h.
const (
	sysRenameatxNp = 488
	atFDCWD        = -2
	renameExcl     = 0x4 // RENAME_EXCL
)

// renameNoReplace does what renamex_np(src, dst, RENAME_EXCL) does. A
// file system without the flag answers ENOTSUP, which matches
// errors.ErrUnsupported.
func renameNoReplace(_ context.Context, src, dst string) error {
	s, err := syscall.BytePtrFromString(src)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	d, err := syscall.BytePtrFromString(dst)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	cwd := atFDCWD
	_, _, e := syscall.Syscall6(sysRenameatxNp, uintptr(cwd), uintptr(unsafe.Pointer(s)),
		uintptr(cwd), uintptr(unsafe.Pointer(d)), renameExcl, 0)
	if e != 0 {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: e}
	}
	return nil
}
