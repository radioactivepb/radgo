//go:build darwin

package serial

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	ioctlGetattr = syscall.TIOCGETA
	ioctlSetattr = syscall.TIOCSETA
	ioctlDrain   = syscall.TIOCDRAIN
	ioctlFlush   = syscall.TIOCFLUSH
	ioctlExcl    = syscall.TIOCEXCL
	ioctlNoExcl  = syscall.TIOCNXCL
	ioctlMGET    = syscall.TIOCMGET
	ioctlMBIS    = syscall.TIOCMBIS
	ioctlMBIC    = syscall.TIOCMBIC
	ioctlSBRK    = syscall.TIOCSBRK
	ioctlCBRK    = syscall.TIOCCBRK
	ioctlSpeed   = 0x80085402 // IOSSIOSPEED, _IOW('T', 2, speed_t)

	cflagRTSCTS    = 0x30000 // CCTS_OFLOW | CRTS_IFLOW
	cflagMarkSpace = 0       // no mark or space parity

	fread  = 1 // FREAD
	fwrite = 2 // FWRITE
)

// darwinSpeeds are the rates the tty layer takes in c_ispeed/c_ospeed.
// Others are set after tcsetattr with IOSSIOSPEED.
var darwinSpeeds = map[int]bool{
	50: true, 75: true, 110: true, 134: true, 150: true, 200: true, 300: true,
	600: true, 1200: true, 1800: true, 2400: true, 4800: true, 7200: true,
	9600: true, 14400: true, 19200: true, 28800: true, 38400: true,
	57600: true, 76800: true, 115200: true, 230400: true,
}

func setSpeed(t *syscall.Termios, baud int) (custom bool, err error) {
	if darwinSpeeds[baud] {
		t.Ispeed, t.Ospeed = uint64(baud), uint64(baud)
		return false, nil
	}
	// Set a valid placeholder; IOSSIOSPEED replaces it.
	t.Ispeed, t.Ospeed = 9600, 9600
	return true, nil
}

func (s *sysPort) setCustomSpeed(baud int) error {
	sp := uint64(baud) // speed_t is unsigned long
	return s.ioctlPtr(ioctlSpeed, unsafe.Pointer(&sp))
}

func (s *sysPort) drain() error { return s.ioctl(ioctlDrain, 0) }

func (s *sysPort) flush(in, out bool) error {
	var which int32
	if in {
		which |= fread
	}
	if out {
		which |= fwrite
	}
	return s.ioctlPtr(ioctlFlush, unsafe.Pointer(&which))
}

// setRS485 refuses: macOS has no RS-485 mode.
func setRS485(func(uintptr, unsafe.Pointer) error, bool) error {
	return fmt.Errorf("%w: macOS has no RS-485 mode", ErrUnsupported)
}
