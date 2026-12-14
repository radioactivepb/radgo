package fileop

import (
	"os"
	"syscall"
	"testing"
)

// MoveFileEx reports a rename across volumes as ERROR_NOT_SAME_DEVICE
// (17); access denied (5) and sharing violations (32) are not it.
func TestCrossDeviceWindowsErrno(t *testing.T) {
	link := func(err error) error { return &os.LinkError{Op: "rename", Old: `C:\a`, New: `D:\a`, Err: err} }
	if !crossDevice(link(syscall.Errno(17))) {
		t.Error("ERROR_NOT_SAME_DEVICE not recognised")
	}
	for _, e := range []syscall.Errno{5, 32, 183} {
		if crossDevice(link(e)) {
			t.Errorf("errno %d taken for a cross-device rename", e)
		}
	}
}
