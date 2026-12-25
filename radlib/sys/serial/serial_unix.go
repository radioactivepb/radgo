//go:build darwin || (linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package serial

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
	"unsafe"
)

type sysPort struct {
	f     *os.File
	rs485 bool // the driver's RS-485 mode was turned on here
}

func (s *sysPort) open(name string, o Options) error {
	var fd int
	var err error
	for {
		// A signal can interrupt open of a tty (os.Open retries the same way).
		fd, err = syscall.Open(name, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return &os.PathError{Op: "open", Path: name, Err: err}
	}
	// A non-blocking descriptor goes into the runtime poller, which gives
	// Read deadlines and lets Close wake a blocked Read.
	s.f = os.NewFile(uintptr(fd), name)
	// If the poller (epoll, kqueue) refused the device, the descriptor
	// is non-blocking but nothing waits for it: Read would fail at once
	// with EAGAIN, and timeouts and Close could not work. Refuse the port
	// rather than misbehave.
	if err := s.f.SetReadDeadline(time.Time{}); errors.Is(err, os.ErrNoDeadline) {
		s.f.Close()
		return fmt.Errorf("%w: the system cannot poll this device", ErrUnsupported)
	}
	if err := s.ioctl(ioctlExcl, 0); err != nil && !errors.Is(err, syscall.ENOTTY) {
		s.f.Close()
		return err
	}
	if err := s.configure(o, true); err != nil {
		s.close()
		return err
	}
	return nil
}

// ioctl runs an ioctl whose argument is an integer value.
func (s *sysPort) ioctl(req uintptr, arg uintptr) error {
	return s.control(func(fd uintptr) syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg)
		return e
	})
}

// ioctlPtr runs an ioctl whose argument points at p.
func (s *sysPort) ioctlPtr(req uintptr, p unsafe.Pointer) error {
	return s.control(func(fd uintptr) syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p))
		return e
	})
}

// control runs f on the descriptor, again while it fails with EINTR.
// The ioctls here are safe to repeat, and some are not restarted by the
// kernel: Linux ends TCSBRK (tcdrain) with a bare EINTR whenever a signal
// arrives, and the Go runtime signals threads often (SIGURG preemption),
// so a Drain beside a busy Write failed within milliseconds without this.
// Read and Write need no such loop: os.File retries EINTR itself.
func (s *sysPort) control(f func(fd uintptr) syscall.Errno) error {
	rc, err := s.f.SyscallConn()
	if err != nil {
		return err
	}
	var e syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		for {
			if e = f(fd); e != syscall.EINTR {
				return
			}
		}
	}); err != nil {
		// Control fails only once Close has begun; report that as Read
		// and Write do, rather than as the poller's "use of closed file".
		return os.ErrClosed
	}
	if e != 0 {
		return e
	}
	return nil
}

func (s *sysPort) configure(o Options, open bool) error {
	var t syscall.Termios
	if err := s.ioctlPtr(ioctlGetattr, unsafe.Pointer(&t)); err != nil {
		return err
	}
	// First, so that a refusal changes nothing. A port that never had it
	// on is left as it was.
	if o.RS485 || s.rs485 {
		if err := setRS485(s.ioctlPtr, o.RS485); err != nil {
			return err
		}
		s.rs485 = o.RS485
	}
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF | syscall.IXANY | syscall.INPCK
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.PARODD | syscall.CSTOPB | cflagRTSCTS | cflagMarkSpace
	t.Cflag |= syscall.CREAD | syscall.CLOCAL
	switch o.DataBits {
	case 5:
		t.Cflag |= syscall.CS5
	case 6:
		t.Cflag |= syscall.CS6
	case 7:
		t.Cflag |= syscall.CS7
	default:
		t.Cflag |= syscall.CS8
	}
	switch o.Parity {
	case Odd:
		t.Cflag |= syscall.PARENB | syscall.PARODD
	case Even:
		t.Cflag |= syscall.PARENB
	case Mark, Space:
		if cflagMarkSpace == 0 {
			return ErrUnsupported
		}
		t.Cflag |= syscall.PARENB | cflagMarkSpace
		if o.Parity == Mark {
			t.Cflag |= syscall.PARODD
		}
	}
	if o.Parity != None {
		t.Iflag |= syscall.INPCK
	}
	switch o.StopBits {
	case TwoStopBits:
		t.Cflag |= syscall.CSTOPB
	case OnePointFiveStopBits:
		return ErrUnsupported
	}
	if o.HardwareFlowControl {
		t.Cflag |= cflagRTSCTS
	}
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	custom, err := setSpeed(&t, o.BaudRate)
	if err != nil {
		return err
	}
	if err := s.ioctlPtr(ioctlSetattr, unsafe.Pointer(&t)); err != nil {
		return err
	}
	if custom {
		if err := s.setCustomSpeed(o.BaudRate); err != nil {
			return err
		}
	}
	if open {
		if err := s.setLine(lineDTR, o.DTR == LineOn); err != nil && !errors.Is(err, syscall.ENOTTY) && !errors.Is(err, syscall.EINVAL) {
			return err
		}
		if !o.HardwareFlowControl && !o.RS485 {
			if err := s.setLine(lineRTS, o.RTS == LineOn); err != nil && !errors.Is(err, syscall.ENOTTY) && !errors.Is(err, syscall.EINVAL) {
				return err
			}
		}
	}
	return nil
}

func (s *sysPort) read(b []byte, d time.Duration) (int, error) {
	if d > 0 {
		s.f.SetReadDeadline(time.Now().Add(d))
	} else {
		s.f.SetReadDeadline(time.Time{})
	}
	n, err := s.f.Read(b)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return n, ErrTimeout
	}
	if err != io.EOF && errors.Is(s.lost(err), ErrPortLost) {
		// The system reports a lost port as the end of the file, or fails
		// the read, as macOS does now and then for a revoked tty. The error
		// matches io.EOF either way.
		err = fmt.Errorf("%w: %w", io.EOF, err)
	}
	return n, err
}

func (s *sysPort) write(b []byte) (int, error) { return s.f.Write(b) }

func (s *sysPort) setLine(l line, on bool) error {
	bit := uint32(syscall.TIOCM_DTR)
	if l == lineRTS {
		bit = syscall.TIOCM_RTS
	}
	req := uintptr(ioctlMBIC)
	if on {
		req = ioctlMBIS
	}
	return s.ioctlPtr(req, unsafe.Pointer(&bit))
}

func (s *sysPort) status() (ModemStatus, error) {
	var bits uint32
	if err := s.ioctlPtr(ioctlMGET, unsafe.Pointer(&bits)); err != nil {
		return ModemStatus{}, err
	}
	return ModemStatus{
		CTS: bits&syscall.TIOCM_CTS != 0,
		DSR: bits&syscall.TIOCM_DSR != 0,
		RI:  bits&syscall.TIOCM_RI != 0,
		DCD: bits&syscall.TIOCM_CD != 0,
	}, nil
}

func (s *sysPort) setBreak(on bool) error {
	if on {
		return s.ioctl(ioctlSBRK, 0)
	}
	return s.ioctl(ioctlCBRK, 0)
}

// close gives up the exclusive use first. A device forgets it when it is
// closed, but a pseudo-terminal (socat's virtual ports) not before its other
// end is closed too, and nobody could open it again until then.
func (s *sysPort) close() error {
	s.ioctl(ioctlNoExcl, 0)
	return s.f.Close()
}

// lost makes the errors of an operation on the open port match ErrPortLost
// (with the system's error wrapped too) when the device has gone. ENXIO
// and ENODEV say so by themselves. Other codes do not: EIO is what a tty
// that has hung up gives on Linux, but a driver also gives it when the
// device, still there, refused a request such as setting DTR, and a revoked
// tty on macOS gives ENOENT or ENOTTY. So for those lost reads the terminal
// settings, which the kernel answers without asking the device. That worked
// when the port was opened, so if it fails now the port is lost. A read that
// meets the end of the file, which only a tty that has hung up has, is a lost
// port too.
func (s *sysPort) lost(err error) error {
	return lostErr(err, func() error {
		var t syscall.Termios
		return s.ioctlPtr(ioctlGetattr, unsafe.Pointer(&t))
	})
}

// lostErr is lost with the settings request as a parameter, for the tests.
func lostErr(err error, settings func() error) error {
	if err == io.EOF {
		return fmt.Errorf("%w: %w", ErrPortLost, err)
	}
	var code syscall.Errno
	if !errors.As(err, &code) {
		return err
	}
	if code != syscall.ENXIO && code != syscall.ENODEV {
		// Anything but a system error means that it worked, or that Close
		// has begun.
		if _, failed := settings().(syscall.Errno); !failed {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrPortLost, err)
}
