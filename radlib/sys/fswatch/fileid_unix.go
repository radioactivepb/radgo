//go:build unix

package fswatch

import (
	"io/fs"
	"syscall"
)

// fileID identifies a file independently of its name.
type fileID struct{ dev, ino uint64 }

func (f fileID) valid() bool { return f.ino != 0 }

// idCostly: the identity comes with the FileInfo, so scans read it afresh.
const idCostly = false

func idOf(_ string, info fs.FileInfo) fileID {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return fileID{uint64(st.Dev), uint64(st.Ino)}
	}
	return fileID{}
}

// readID is idOf. The identity is in info, so the path is not read again.
func readID(path string, info fs.FileInfo) (id fileID, gone bool) { return idOf(path, info), false }

func isNotDir(err error) bool { return pathErrno(err) == syscall.ENOTDIR }

func pathErrno(err error) syscall.Errno {
	for err != nil {
		if e, ok := err.(syscall.Errno); ok {
			return e
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return 0
		}
		err = u.Unwrap()
	}
	return 0
}

// transient: no error opening a file is retried here (#563 is Windows).
func transient(error) bool { return false }
