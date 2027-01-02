//go:build windows

package filecache

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Open opens an entry file for reading. Unlike os.Open it shares
// delete access, so that while a body from Get is being read the entry can
// still be removed (Delete, eviction) or moved aside to be replaced
// (replace); os.Open would make those fail with "access denied" until
// the body is closed (#185). It also asks for FILE_WRITE_ATTRIBUTES, so that
// Touch can set the time through this handle: os.Chtimes opens the file
// again without sharing read access and fails while f is open.
func Open(p string) (*os.File, error) {
	u, err := syscall.UTF16PtrFromString(longPath(p))
	if err != nil {
		return nil, err
	}
	const share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	h, err := syscall.CreateFile(u, syscall.GENERIC_READ|syscall.FILE_WRITE_ATTRIBUTES,
		share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err == syscall.ERROR_ACCESS_DENIED {
		// A file the user may only read (a read-only attribute or ACL):
		// serve it as os.Open would; Touch then cannot set its time.
		h, err = syscall.CreateFile(u, syscall.GENERIC_READ,
			share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	return os.NewFile(uintptr(h), p), nil
}

// Touch sets the modification (and access) time of the entry file f.
func Touch(f *os.File, _ string, t time.Time) {
	ft := syscall.NsecToFiletime(t.UnixNano())
	syscall.SetFileTime(syscall.Handle(f.Fd()), nil, &ft, &ft)
}

// longPath returns p in the \\?\ form when it is too long for the plain
// Windows API, as os does internally for its own calls.
func longPath(p string) string {
	if len(p) < 248 || strings.HasPrefix(p, `\\?\`) {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + abs[2:]
	}
	return `\\?\` + abs
}
