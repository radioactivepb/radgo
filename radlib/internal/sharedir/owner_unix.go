//go:build unix

package sharedir

import (
	"io/fs"
	"syscall"
)

// OwnerAndLinks returns the owner and the number of hard links of fi.
func OwnerAndLinks(fi fs.FileInfo) (uid int, links uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), uint64(st.Nlink), true
}
