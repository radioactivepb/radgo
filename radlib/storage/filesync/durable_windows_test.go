package filesync

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Moves may leave it to syncDirs only where the flush of a folder makes
// them durable: on a local NTFS drive, and not on a server's.
func TestMovesWait(t *testing.T) {
	dir := tempDir(t)
	root, err := syscall.UTF16PtrFromString(filepath.VolumeName(dir) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	var name [32]uint16
	r, _, en := kernel32.NewProc("GetVolumeInformationW").Call(uintptr(unsafe.Pointer(root)), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&name)), uintptr(len(name)))
	if r == 0 {
		t.Skip(en)
	}
	ntfs := syscall.UTF16ToString(name[:]) == "NTFS"
	waits := func(dir string) bool {
		t.Helper()
		f, err := Dir(dir, nil)
		if err != nil {
			t.Skip(err)
		}
		l, err := f.(*localFolder).open()
		if err != nil {
			t.Skip(err)
		}
		defer l.close()
		d, err := l.(*local).folder("")
		if err != nil {
			t.Fatal(err)
		}
		defer d.close()
		got := movesWait(d)
		if errs := l.syncDirs([]string{""}); errs[0] != nil {
			t.Error(dir, errs[0])
		}
		return got
	}
	if got := waits(dir); got != ntfs {
		t.Errorf("%s (%s): moves wait: %v", dir, syscall.UTF16ToString(name[:]), got)
	}
	// The same folder by way of the network, where the drive is shared with
	// administrators.
	if waits(`\\localhost\` + strings.Replace(dir, ":", "$", 1)) {
		t.Error("moves wait on a server's drive")
	}
}
