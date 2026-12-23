//go:build linux || darwin

package elevate

import (
	"io/fs"
	"os"
	"syscall"
)

// osUnixFS reads the real system.
type osUnixFS struct{}

func (osUnixFS) lstat(p string) (unixStat, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return unixStat{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return unixStat{}, &fs.PathError{Op: "lstat", Path: p, Err: syscall.EINVAL}
	}
	return unixStat{Mode: fi.Mode(), UID: st.Uid}, nil
}
