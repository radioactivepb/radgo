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

// fileNumber returns the device and the inode number of a file.
func fileNumber(fi fs.FileInfo) (dev, ino uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint64(st.Dev), st.Ino
}

// stableNumbers reports whether files on the file system of f are known to
// keep their inode numbers.
func stableNumbers(f *os.File) bool {
	var st syscall.Statfs_t
	if syscall.Fstatfs(int(f.Fd()), &st) != nil {
		return false
	}
	name := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		name = append(name, byte(c))
	}
	return string(name) == "apfs" || string(name) == "hfs"
}

func setModTime(f *os.File, t time.Time) error {
	tv := syscall.NsecToTimeval(t.UnixNano())
	return syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
}

// flushAll has the system write each file to its drive with fsync, and then
// asks each drive once to write out its cache. Sync alone does both for
// every file, and the second part is the slow one.
func flushAll(list []flushFile) []error {
	errs := make([]error, len(list))
	last := make(map[uint64]int) // by drive
	devs := make([]uint64, len(list))
	for i, f := range list {
		fi, err := f.Stat()
		if err != nil {
			errs[i] = err
			continue
		}
		for {
			if err = syscall.Fsync(int(f.Fd())); err != syscall.EINTR {
				break
			}
		}
		if err != nil {
			errs[i] = f.sync() // it knows which errors are none
			continue
		}
		devs[i], _ = fileNumber(fi)
		last[devs[i]] = i
	}
	for dev, i := range last {
		if err := list[i].sync(); err != nil {
			for k := range list {
				if devs[k] == dev && errs[k] == nil {
					errs[k] = list[k].sync()
				}
			}
		}
	}
	return errs
}
