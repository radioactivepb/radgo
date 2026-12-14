package pty

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// open does what posix_openpt, grantpt, unlockpt and ptsname do in
// libc: the ioctls of xnu's ptmx driver.
func open() (ptm, tty *os.File, err error) {
	ptm, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			ptm.Close()
		}
	}()
	if err = ioctl(ptm, syscall.TIOCPTYGRANT, nil); err != nil {
		return nil, nil, err
	}
	if err = ioctl(ptm, syscall.TIOCPTYUNLK, nil); err != nil {
		return nil, nil, err
	}
	var name [128]byte // TIOCPTYGNAME's argument is char[128]
	if err = ioctl(ptm, syscall.TIOCPTYGNAME, unsafe.Pointer(&name)); err != nil {
		return nil, nil, err
	}
	n := bytes.IndexByte(name[:], 0)
	if n < 0 {
		n = len(name)
	}
	tty, err = os.OpenFile(string(name[:n]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	return ptm, tty, nil
}
