//go:build windows

package fswatch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

// longPath returns path in the \\?\ form that Windows needs to open a
// path of MAX_PATH characters or more when long paths are not turned on
// for the system, as package os does for its own calls (fixLongPath). A
// shorter path, and one already in that form or a device path, is
// returned as it is.
func longPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return path
		}
		path = abs
	}
	// Bytes, not UTF-16 units: never fewer, so a path that needs the
	// prefix always gets it. 248 is where package os starts: a
	// directory path must leave room for an 8.3 name below it.
	if len(path) < 248 {
		return path
	}
	path = filepath.Clean(path) // the \\?\ form takes no "." or ".." and no '/'
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}

// listDir is os.ReadDir, with the directory opened
// so that it can be renamed and deleted while it is being read: os.Open
// does not share delete access, so a program that renames or deletes a
// directory just as the watcher lists it would get "being used by
// another process". Long paths are opened through longPath.
func listDir(path string) ([]os.DirEntry, error) {
	p, err := syscall.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	des, err := f.ReadDir(-1) // a file gives ENOTDIR, as os.ReadDir does
	slices.SortFunc(des, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return des, err
}

var procGetDriveTypeW = kernel32.Proc("GetDriveTypeW")

const (
	driveRemovable = 2 // DRIVE_REMOVABLE
	driveCDROM     = 5 // DRIVE_CDROM
)

// onRemovable reports whether path is on a drive letter that Windows
// calls removable (a USB stick, a memory card) or an optical drive. A
// directory handle held open there stops the user ejecting the drive,
// so such roots are polled. A USB hard disk or SSD is usually a fixed
// drive and is not detected, nor is a volume mounted in a folder. A
// variable so that tests can pretend.
var onRemovable = func(path string) bool {
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return false
		}
		path = abs
	}
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' {
		return false // a UNC path: a network share
	}
	p, err := syscall.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return false
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	return r == driveRemovable || r == driveCDROM
}
