//go:build linux

package memfd

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// Close does not mark the File closed: a second Close (a deferred Close
// after an explicit one) closes whatever descriptor now has the same
// number, here an unrelated *os.File.
func TestB4DoubleCloseClosesOtherFD(t *testing.T) {
	f, err := Create("b4", 4096)
	if err != nil {
		t.Fatal(err)
	}
	fd := f.FD
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := os.Open("/dev/null") // takes the lowest free number: fd
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if int(other.Fd()) != fd {
		t.Skipf("descriptor %d not reused (got %d)", fd, other.Fd())
	}
	err = f.Close()
	if !errors.Is(err, syscall.EBADF) {
		t.Errorf("second Close: %v, want EBADF", err)
	}
	if _, serr := other.Stat(); serr != nil {
		t.Errorf("second Close of the memfd closed an unrelated file (fd %d): %v", fd, serr)
	}
}
