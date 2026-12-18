package volume

import (
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

var getfsstatSym = sync.OnceValues(func() (uintptr, error) {
	return ffi.Library(ffi.RTLD_DEFAULT).Sym("getfsstat$INODE64")
})

// getfsstat calls getfsstat(2) with MNT_NOWAIT. On amd64 the plain
// getfsstat symbol, which the syscall package calls, fills the old
// 32-bit struct statfs; syscall.Statfs_t is the 64-bit one, which
// getfsstat$INODE64 fills.
func getfsstat(buf []syscall.Statfs_t) (int, error) {
	fn, err := getfsstatSym()
	if err != nil {
		return 0, err
	}
	var p uintptr
	if len(buf) > 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	size := unsafe.Sizeof(syscall.Statfs_t{}) * uintptr(len(buf))
	r := ffi.Call(fn, p, size, mntNoWait)
	runtime.KeepAlive(buf)
	if int32(r) < 0 {
		return 0, errors.New("volume: getfsstat failed")
	}
	return int(int32(r)), nil
}
