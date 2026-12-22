package filesync

import (
	"io/fs"
	"math"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	sysUnlinkat = syscall.SYS_UNLINKAT
	sysLinkat   = syscall.SYS_LINKAT

	atRemovedir = 0x200
	renameExcl  = 1 // RENAME_NOREPLACE
	renameSwap  = 2 // RENAME_EXCHANGE
)

// renameFlagsNum returns the number of the system call renameat2 (from the
// kernel's tables; package syscall does not have it everywhere), or 0 when
// it is not known.
func renameFlagsNum() uintptr {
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
		return 4351
	case "mips64", "mips64le":
		return 5311
	}
	return 0
}

func changeTime(fi fs.FileInfo) int64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	return int64(st.Ctim.Sec)*1e9 + int64(st.Ctim.Nsec)
}

func setModTime(f *os.File, t time.Time) error {
	if unsafe.Sizeof(uintptr(0)) == 4 && (t.Unix() > math.MaxInt32 || t.Unix() < math.MinInt32) {
		return syscall.EINVAL
	}
	ts := syscall.NsecToTimespec(t.UnixNano())
	both := [2]syscall.Timespec{ts, ts}
	_, _, e := syscall.Syscall6(syscall.SYS_UTIMENSAT, f.Fd(), 0, uintptr(unsafe.Pointer(&both)), 0, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
