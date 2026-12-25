//go:build linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x)

package serial

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// openPty returns the master side of a new pseudo-terminal and the path of
// its slave, which stands in for a serial device.
func openPty(t *testing.T) (*os.File, string) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no /dev/ptmx:", err)
	}
	t.Cleanup(func() { m.Close() })
	var unlock int32
	var n uint32
	rc, _ := m.SyscallConn()
	var e1, e2 syscall.Errno
	rc.Control(func(fd uintptr) {
		_, _, e1 = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock)))
		_, _, e2 = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n)))
	})
	if e1 != 0 || e2 != 0 {
		t.Skip("pty setup:", e1, e2)
	}
	return m, fmt.Sprintf("/dev/pts/%d", n)
}

func TestReadWrite(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, &Options{BaudRate: 4800, DataBits: 7, Parity: Even})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if o := p.Options(); o.BaudRate != 4800 || o.DataBits != 7 || o.Parity != Even {
		t.Fatalf("options %+v", o)
	}
	if _, err := m.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	p.SetReadTimeout(time.Second)
	buf := make([]byte, 16)
	got := ""
	for len(got) < 5 {
		n, err := p.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	if got != "hello" {
		t.Fatalf("read %q", got)
	}
	if _, err := p.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 3)
	if _, err := io.ReadFull(m, b); err != nil || string(b) != "abc" {
		t.Fatalf("master read %q %v", b, err)
	}
}

func TestReadTimeout(t *testing.T) {
	_, name := openPty(t)
	p, err := Open(name, &Options{ReadTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	start := time.Now()
	n, err := p.Read(make([]byte, 4))
	if n != 0 || !errors.Is(err, ErrTimeout) || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if el := time.Since(start); el < 40*time.Millisecond || el > testutil.Scale(2*time.Second) {
		t.Fatalf("timeout took %v", el)
	}
}

func TestCloseUnblocksRead(t *testing.T) {
	_, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.Read(make([]byte, 4))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("read after close: %v", err)
		}
	case <-time.After(testutil.Scale(2 * time.Second)):
		t.Fatal("Read still blocked after Close")
	}
	if err := p.Close(); err == nil {
		t.Fatal("second Close succeeded")
	}
}

// A hang-up (a USB adapter unplugged; here the pty's master closing) is a
// lost port, not the end of a transfer: io.ReadAll must not succeed. The
// error matches io.EOF too, for programs that test it with errors.Is.
func TestReadAtHangup(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := m.Write([]byte("part")); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { m.Close() }) // a Read is waiting
	b, err := io.ReadAll(p)
	if string(b) != "part" || !errors.Is(err, ErrPortLost) || !errors.Is(err, io.EOF) {
		t.Errorf("ReadAll at the hang-up: %q, %v", b, err)
	}
	if n, err := p.Read(make([]byte, 4)); n != 0 || !errors.Is(err, ErrPortLost) || !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), name) {
		t.Errorf("Read after the hang-up: n=%d err=%v", n, err)
	}
}

// After Close every method fails with an error matching os.ErrClosed, as
// Read and Write do, not the poller's own "use of closed file".
func TestMethodsAfterClose(t *testing.T) {
	_, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"SetDTR":           func() error { return p.SetDTR(true) },
		"SetRTS":           func() error { return p.SetRTS(false) },
		"ModemStatus":      func() error { _, err := p.ModemStatus(); return err },
		"Drain":            p.Drain,
		"ResetInputBuffer": p.ResetInputBuffer,
		"SetOptions":       func() error { return p.SetOptions(nil) },
		"Break":            func() error { return p.Break(0) },
		"Write":            func() error { _, err := p.Write([]byte("x")); return err },
		"Read":             func() error { _, err := p.Read(make([]byte, 1)); return err },
		"Close":            p.Close,
	}
	for name, f := range calls {
		if err := f(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s after Close: %v, want os.ErrClosed", name, err)
		}
	}
}

// A separate input speed left in CIBAUD by an earlier program must not
// survive Open: the line would then receive at that rate.
func TestOpenClearsInputSpeed(t *testing.T) {
	_, name := openPty(t)
	fd, err := syscall.Open(name, syscall.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var tio syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlGetattr, uintptr(unsafe.Pointer(&tio))); e != 0 {
		t.Fatal(e)
	}
	tio.Cflag = tio.Cflag&^cflagInBaud | syscall.B1200<<16
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlSetattr, uintptr(unsafe.Pointer(&tio))); e != 0 {
		t.Fatal(e)
	}
	syscall.Close(fd)
	p, err := Open(name, &Options{BaudRate: 4800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.sys.ioctlPtr(ioctlGetattr, unsafe.Pointer(&tio)); err != nil {
		t.Fatal(err)
	}
	if in, out := tio.Cflag&cflagInBaud, tio.Cflag&cflagBaud; in != 0 || out != syscall.B4800 {
		t.Fatalf("cflag %#x: input speed bits %#x, output %#x", tio.Cflag, in, out)
	}
}

func TestExclusive(t *testing.T) {
	_, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if os.Geteuid() == 0 {
		t.Skip("root ignores TIOCEXCL")
	}
	if q, err := Open(name, nil); err == nil {
		q.Close()
		t.Fatal("second Open succeeded")
	}
}

// A closed pseudo-terminal can be opened again while its other end is open.
func TestReopen(t *testing.T) {
	_, name := openPty(t)
	for _, o := range []*Options{nil, {BaudRate: 9600}} {
		p, err := Open(name, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// Root could open an exclusive one too, so ask.
	f, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const getExcl = 2<<30 | 4<<16 | 'T'<<8 | 0x40 // TIOCGEXCL
	exclusive := int32(-1)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), getExcl, uintptr(unsafe.Pointer(&exclusive))); e != 0 {
		t.Skip("TIOCGEXCL:", e)
	}
	if exclusive != 0 {
		t.Errorf("exclusive = %d after Close", exclusive)
	}
}

func TestSetOptionsAndFlush(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetOptions(&Options{BaudRate: 115200, StopBits: TwoStopBits, Parity: Odd}); err != nil {
		t.Fatal(err)
	}
	if o := p.Options(); o.BaudRate != 115200 || o.StopBits != TwoStopBits {
		t.Fatalf("options %+v", o)
	}
	// Reading the first byte shows that the rest has arrived too.
	m.Write([]byte("xstale"))
	p.SetReadTimeout(10 * time.Second)
	if _, err := io.ReadFull(p, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := p.ResetInputBuffer(); err != nil {
		t.Fatal(err)
	}
	p.SetReadTimeout(50 * time.Millisecond)
	if n, err := p.Read(make([]byte, 8)); !errors.Is(err, ErrTimeout) {
		t.Fatalf("after flush read n=%d err=%v", n, err)
	}
}

func TestInvalidOptions(t *testing.T) {
	for _, o := range []Options{{DataBits: 9}, {DataBits: 4}, {Parity: 9}, {StopBits: 5}, {BaudRate: -1}, {DTR: 3}} {
		if _, err := Open("/dev/null", &o); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	_, name := openPty(t)
	if _, err := Open(name, &Options{BaudRate: 12345}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("non-standard baud: %v", err)
	}
}

// A device the poller refuses (epoll does not take /dev/null) is refused
// by Open, rather than giving Reads that fail at once with EAGAIN.
func TestOpenUnpollable(t *testing.T) {
	if _, err := Open("/dev/null", nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("open /dev/null: %v, want ErrUnsupported", err)
	}
}

func TestOpenMissing(t *testing.T) {
	if _, err := Open("/dev/does-not-exist-serial", nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestPorts(t *testing.T) {
	ps, err := Ports()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if len(p) < 6 || p[:5] != "/dev/" {
			t.Errorf("port %q", p)
		}
	}
}

// Drain is tcdrain (ioctl TCSBRK), which Linux ends with EINTR, not
// restarted, when a signal arrives; the Go runtime sends SIGURG to preempt
// goroutines, so a Drain beside a busy Write used to fail within
// milliseconds. Drain must retry and never report EINTR.
func TestDrainConcurrentWrite(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Read the master side so the slave's output never fills up.
	go io.Copy(io.Discard, m)

	d := 3 * time.Second
	if testing.Short() {
		d = 500 * time.Millisecond
	}
	stop := make(chan struct{})
	werr := make(chan error, 1)
	go func() {
		buf := make([]byte, 512)
		for {
			select {
			case <-stop:
				werr <- nil
				return
			default:
			}
			if _, err := p.Write(buf); err != nil {
				werr <- err
				return
			}
		}
	}()
	drains := 0
	for end := time.Now().Add(d); time.Now().Before(end); drains++ {
		if err := p.Drain(); err != nil {
			close(stop)
			<-werr
			t.Fatalf("Drain %d: %v", drains, err)
		}
	}
	close(stop)
	if err := <-werr; err != nil {
		t.Fatalf("Write: %v", err)
	}
	t.Logf("%d drains", drains)
}

// After a hang-up Linux fails Write and Drain with EIO (wrapped); the
// doc comments of Write and Drain say so.
func TestWriteDrainAtHangup(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	m.Close()
	if _, err := p.Write([]byte("x")); !errors.Is(err, syscall.EIO) {
		t.Fatalf("Write after hang-up: %v, want EIO", err)
	}
	if err := p.Drain(); !errors.Is(err, syscall.EIO) {
		t.Fatalf("Drain after hang-up: %v, want EIO", err)
	}
}

// After a hang-up every method reports a lost port and keeps the system's
// error, which is io.EOF for Read. While the
// device is there, a request it does not take is not a lost port: a pty
// has no modem lines.
func TestPortLostAtHangup(t *testing.T) {
	m, name := openPty(t)
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	calls := portCalls(p)
	calls["Write"] = func() error { _, err := p.Write([]byte("x")); return err }
	calls["Drain"] = p.Drain
	for name, f := range calls {
		if err := f(); errors.Is(err, ErrPortLost) {
			t.Errorf("%s before the hang-up: %v", name, err)
		}
	}
	m.Close()
	for name, f := range calls {
		if err := f(); !errors.Is(err, ErrPortLost) || !errors.Is(err, syscall.EIO) {
			t.Errorf("%s after the hang-up: %v, want ErrPortLost and EIO", name, err)
		}
	}
	if n, err := p.Read(make([]byte, 4)); n != 0 || !errors.Is(err, ErrPortLost) || !errors.Is(err, io.EOF) {
		t.Errorf("Read after the hang-up: n=%d err=%v, want ErrPortLost and io.EOF", n, err)
	}
	p.Close()
	for name, f := range calls {
		if err := f(); !errors.Is(err, os.ErrClosed) || errors.Is(err, ErrPortLost) {
			t.Errorf("%s after Close: %v, want os.ErrClosed", name, err)
		}
	}
}
