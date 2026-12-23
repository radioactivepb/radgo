//go:build linux || darwin

package filesync

import (
	"errors"
	"syscall"
	"unsafe"
)

// The calls here name files by an open folder and a name in it, so that
// nothing can come between looking at a folder and changing it.

// at2 makes a system call that takes two folder and name pairs and flags.
func at2(num uintptr, d *folder, a string, e *folder, b string, flags uintptr) error {
	df, err := d.root.Open(".")
	if err != nil {
		return err
	}
	defer df.Close()
	ef := df
	if e != d {
		if ef, err = e.root.Open("."); err != nil {
			return err
		}
		defer ef.Close()
	}
	if flags != 0 && !renameFlagsWork(df.Fd()) {
		return syscall.ENOTSUP
	}
	pa, err := syscall.BytePtrFromString(a)
	if err != nil {
		return err
	}
	pb, err := syscall.BytePtrFromString(b)
	if err != nil {
		return err
	}
	for {
		_, _, en := syscall.Syscall6(num, df.Fd(), uintptr(unsafe.Pointer(pa)), ef.Fd(), uintptr(unsafe.Pointer(pb)), flags, 0)
		if en == 0 {
			return nil
		}
		if en != syscall.EINTR {
			return en
		}
	}
}

func unlinkAt(d *folder, name string, flags uintptr) error {
	df, err := d.root.Open(".")
	if err != nil {
		return err
	}
	defer df.Close()
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	for {
		_, _, en := syscall.Syscall(sysUnlinkat, df.Fd(), uintptr(unsafe.Pointer(p)), flags)
		if en == 0 {
			return nil
		}
		if en != syscall.EINTR {
			return en
		}
	}
}

func link(d *folder, a string, e *folder, b string) error { return at2(sysLinkat, d, a, e, b, 0) }

func rename(d *folder, a string, e *folder, b string) error { return at2(sysRenameat, d, a, e, b, 0) }

func unlink(d *folder, name string) error { return unlinkAt(d, name, 0) }

func removeDir(d *folder, name string) error { return unlinkAt(d, name, atRemovedir) }

// unsupported reports whether the kernel or the file system does not know a
// flag of a rename.
func unsupported(err error) bool {
	return errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP)
}

func moveNoReplace(d *folder, a string, e *folder, b string) error {
	if num := renameFlagsNum(); num != 0 {
		err := at2(num, d, a, e, b, renameExcl)
		if err == nil || !unsupported(err) {
			return err
		}
	}
	return moveChecked(d, a, e, b)
}

func exchange(d *folder, a string, e *folder, b string) error {
	num := renameFlagsNum()
	if num == 0 {
		return errors.ErrUnsupported
	}
	err := at2(num, d, a, e, b, renameSwap)
	if unsupported(err) {
		return errors.ErrUnsupported
	}
	return err
}
