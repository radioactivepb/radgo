//go:build windows

package fswatch

import (
	"errors"
	"io/fs"
	"syscall"
)

// fileID identifies a file independently of its name: the volume serial
// number and the file index, as GetFileInformationByHandle reports them.
// The two fields match fileid_unix.go so tests can write fileID{1, n}.
type fileID struct{ vol, idx uint64 }

func (f fileID) valid() bool { return f.idx != 0 }

// idCostly: on Windows a file's identity is not in its FileInfo and costs
// opening the file, so scans reuse the identity of unchanged entries.
const idCostly = true

// readID is idOf, reporting also that path no longer names anything.
func readID(path string, _ fs.FileInfo) (id fileID, gone bool) {
	id, err := openID(path)
	return id, errors.Is(err, fs.ErrNotExist)
}

func idOf(path string, _ fs.FileInfo) fileID {
	id, _ := openID(path)
	return id
}

// openID opens path without any access rights, sharing everything (so it never
// stops another program renaming or deleting the file), and reads its
// identity. It is the same open os.SameFile does. A file that cannot be
// opened has no identity. A long path is opened through longPath.
func openID(path string) (fileID, error) {
	p, err := syscall.UTF16PtrFromString(longPath(path))
	if err != nil {
		return fileID{}, err
	}
	h, err := syscall.CreateFile(p, 0,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fileID{}, err
	}
	defer syscall.CloseHandle(h)
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &d); err != nil {
		return fileID{}, err
	}
	return fileID{uint64(d.VolumeSerialNumber), uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)}, nil
}

// errDirectory is ERROR_DIRECTORY, "the directory name is invalid".
const errDirectory syscall.Errno = 267

func isNotDir(err error) bool {
	return errors.Is(err, syscall.ENOTDIR) || errors.Is(err, errDirectory)
}

// transient reports whether opening a file failed for a moment only
// (#563): see winTransient.
func transient(err error) bool { return winTransient(err) }
