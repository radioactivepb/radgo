//go:build unix

package update

import (
	"io/fs"
	"syscall"
)

func groupOf(fi fs.FileInfo) (gid int, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Gid), true
}
