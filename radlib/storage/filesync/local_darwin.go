package filesync

import (
	"io/fs"
	"os"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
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

func exchangeWorks(*folder) bool { return true }

// composed returns another spelling of name for a file that is there but
// could not be renamed. On FAT, macOS lists "é" as "e" and an accent. It finds
// a file by such a name, except to rename it; that takes the "é" of the disk.
func composed(d *folder, name string) (string, bool) {
	c := norm.NFC.String(name)
	if c == name {
		return "", false
	}
	was, err := d.root.Lstat(name)
	if err != nil {
		return "", false
	}
	is, err := d.root.Lstat(c)
	return c, err == nil && os.SameFile(was, is)
}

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
	name := fsType(&st)
	return name == "apfs" || name == "hfs"
}

func fsType(st *syscall.Statfs_t) string {
	name := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		name = append(name, byte(c))
	}
	return string(name)
}

// makesSidecars reports whether macOS keeps extended attributes in "._"
// files on the file system of f: where it cannot store them itself.
func makesSidecars(f *os.File) bool {
	var st syscall.Statfs_t
	if syscall.Fstatfs(int(f.Fd()), &st) != nil {
		return false
	}
	switch fsType(&st) {
	case "apfs", "hfs":
		return false
	case "exfat", "msdos":
		return true
	}
	// Others, such as file servers, differ from one to the next. From
	// xnu's bsd/sys/attr.h.
	const (
		attrBitMapCount     = 5
		attrVolInfo         = 0x80000000
		attrVolCapabilities = 0x00020000
		volCapIntExtended   = 0x00004000 // VOL_CAP_INT_EXTENDED_ATTR
		interfaces          = 1          // index of these flags
	)
	list := struct {
		count, _                       uint16
		common, volume, dir, file, ext uint32
	}{count: attrBitMapCount, volume: attrVolInfo | attrVolCapabilities}
	var out struct {
		size         uint32
		flags, valid [4]uint32
	}
	_, _, e := syscall.Syscall6(syscall.SYS_GETATTRLIST, uintptr(unsafe.Pointer(&st.Mntonname[0])),
		uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&out)), unsafe.Sizeof(out), 0, 0)
	return e != 0 || out.flags[interfaces]&out.valid[interfaces]&volCapIntExtended == 0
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
