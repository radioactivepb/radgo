//go:build linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x)

package serial

import (
	"fmt"
	"syscall"
)

// ioctl numbers shared by the Linux architectures built here (asm-generic).
const (
	ioctlGetattr = 0x5401 // TCGETS
	ioctlSetattr = 0x5402 // TCSETS
	ioctlTCSBRK  = 0x5409 // TCSBRK; a nonzero argument makes it tcdrain
	ioctlFlush   = 0x540b // TCFLSH
	ioctlExcl    = 0x540c // TIOCEXCL
	ioctlNoExcl  = 0x540d // TIOCNXCL
	ioctlMGET    = 0x5415 // TIOCMGET
	ioctlMBIS    = 0x5416 // TIOCMBIS
	ioctlMBIC    = 0x5417 // TIOCMBIC
	ioctlSBRK    = 0x5427 // TIOCSBRK
	ioctlCBRK    = 0x5428 // TIOCCBRK

	cflagRTSCTS    = 0x80000000 // CRTSCTS
	cflagMarkSpace = 0x40000000 // CMSPAR
	cflagBaud      = 0x100f     // CBAUD | CBAUDEX
	cflagInBaud    = 0x100f0000 // CIBAUD: input speed; zero means the output speed
)

var linuxSpeeds = map[int]uint32{
	50: syscall.B50, 75: syscall.B75, 110: syscall.B110, 134: syscall.B134,
	150: syscall.B150, 200: syscall.B200, 300: syscall.B300, 600: syscall.B600,
	1200: syscall.B1200, 1800: syscall.B1800, 2400: syscall.B2400, 4800: syscall.B4800,
	9600: syscall.B9600, 19200: syscall.B19200, 38400: syscall.B38400,
	57600: syscall.B57600, 115200: syscall.B115200, 230400: syscall.B230400,
	460800: syscall.B460800, 500000: syscall.B500000, 576000: syscall.B576000,
	921600: syscall.B921600, 1000000: syscall.B1000000, 1152000: syscall.B1152000,
	1500000: syscall.B1500000, 2000000: syscall.B2000000, 2500000: syscall.B2500000,
	3000000: syscall.B3000000, 3500000: syscall.B3500000, 4000000: syscall.B4000000,
}

// setSpeed puts a standard baud rate in t. Linux has no portable way to set
// other rates through TCSETS, so they are refused.
func setSpeed(t *syscall.Termios, baud int) (custom bool, err error) {
	sp, ok := linuxSpeeds[baud]
	if !ok {
		return false, fmt.Errorf("%w: baud rate %d is not a standard rate", ErrUnsupported, baud)
	}
	t.Cflag = t.Cflag&^(cflagBaud|cflagInBaud) | sp
	t.Ispeed, t.Ospeed = sp, sp
	return false, nil
}

func (s *sysPort) setCustomSpeed(int) error { return ErrUnsupported }

func (s *sysPort) drain() error { return s.ioctl(ioctlTCSBRK, 1) } // tcdrain

func (s *sysPort) flush(in, out bool) error {
	q := syscall.TCIFLUSH
	switch {
	case in && out:
		q = syscall.TCIOFLUSH
	case out:
		q = syscall.TCOFLUSH
	}
	return s.ioctl(ioctlFlush, uintptr(q))
}
