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

// fileNumber returns the device and the inode number of a file.
func fileNumber(fi fs.FileInfo) (dev, ino uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino)
}

// stableNumbers reports whether files on the file system of f keep their
// inode numbers. Some file systems have none and make them up as they go.
func stableNumbers(f *os.File) bool {
	var st syscall.Statfs_t
	if syscall.Fstatfs(int(f.Fd()), &st) != nil {
		return false
	}
	switch uint32(st.Type) {
	case 0x4d44, // FAT
		0x2011bab0, // exFAT
		0x65735546, // FUSE
		0xff534d42, // CIFS
		0xfe534d42, // SMB2
		0x517b,     // SMB
		0x01021997, // 9P
		0x786f4256: // VirtualBox shared folders
		return false
	}
	return true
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
