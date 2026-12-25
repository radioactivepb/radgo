//go:build linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x)

package serial

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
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
	ioctlGRS485  = 0x542e // TIOCGRS485
	ioctlSRS485  = 0x542f // TIOCSRS485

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

// serialRS485 is struct serial_rs485 of linux/serial.h (32 bytes).
type serialRS485 struct {
	Flags              uint32
	DelayRTSBeforeSend uint32 // milliseconds
	DelayRTSAfterSend  uint32 // milliseconds
	_                  [5]uint32
}

const (
	rs485Enabled      = 1 << 0
	rs485RTSOnSend    = 1 << 1
	rs485RTSAfterSend = 1 << 2
)

// setRS485 turns the driver's RS-485 mode on, with RTS set while sending
// and clear afterwards, or off. The delays and other flags the device has
// (from its device tree, say) are kept.
func setRS485(ioctl func(uintptr, unsafe.Pointer) error, on bool) error {
	var c serialRS485
	err := ioctl(ioctlGRS485, unsafe.Pointer(&c))
	if err == nil {
		c.Flags &^= rs485Enabled | rs485RTSOnSend | rs485RTSAfterSend
		if on {
			c.Flags |= rs485Enabled | rs485RTSOnSend
		}
		// The driver writes back what it took.
		err = ioctl(ioctlSRS485, unsafe.Pointer(&c))
	}
	switch {
	case errors.Is(err, syscall.ENOTTY), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.EOPNOTSUPP):
		return fmt.Errorf("%w: the driver has no RS-485 mode (%w)", ErrUnsupported, err)
	case err != nil:
		return err
	case on && c.Flags&(rs485Enabled|rs485RTSOnSend) != rs485Enabled|rs485RTSOnSend:
		return fmt.Errorf("%w: the driver did not take RS-485 mode with RTS on send", ErrUnsupported)
	}
	return nil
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
