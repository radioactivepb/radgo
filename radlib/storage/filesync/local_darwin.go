package filesync

import (
	"io/fs"
	"os"
	"syscall"
	"time"
)

// System call numbers from xnu's bsd/kern/syscalls.master.
const (
	sysRenameat = 465
	sysLinkat   = 471
	sysUnlinkat = 472

	atRemovedir = 0x80
	renameSwap  = 2 // RENAME_SWAP
	renameExcl  = 4 // RENAME_EXCL
)

func renameFlagsNum() uintptr { return 488 } // renameatx_np

func changeTime(fi fs.FileInfo) int64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	return st.Ctimespec.Sec*1e9 + st.Ctimespec.Nsec
}

func setModTime(f *os.File, t time.Time) error {
	tv := syscall.NsecToTimeval(t.UnixNano())
	return syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
}
