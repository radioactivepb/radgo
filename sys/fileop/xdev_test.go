package fileop

import (
	"os"
	"syscall"
	"testing"
)

// The cross-device check must only accept "different file system"
// errors: any other rename failure is returned, never answered by a
// copy-and-delete.
func TestCrossDeviceOnlyForCrossDevice(t *testing.T) {
	link := func(err error) error { return &os.LinkError{Op: "rename", Old: "a", New: "b", Err: err} }
	if !crossDevice(link(syscall.EXDEV)) {
		t.Error("EXDEV not recognised")
	}
	for _, err := range []error{syscall.ENOENT, syscall.EACCES, os.ErrExist} {
		if crossDevice(link(err)) {
			t.Errorf("%v taken for a cross-device rename", err)
		}
	}
}
