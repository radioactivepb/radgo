package service

import (
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// newNotifier reads NOTIFY_SOCKET and the watchdog variables, removes them
// from the environment, and returns a Notifier for them.
func newNotifier() *Notifier {
	sock := os.Getenv("NOTIFY_SOCKET")
	wdUsec := os.Getenv("WATCHDOG_USEC")
	wdPID := os.Getenv("WATCHDOG_PID")
	os.Unsetenv("NOTIFY_SOCKET")
	os.Unsetenv("WATCHDOG_USEC")
	os.Unsetenv("WATCHDOG_PID")
	return notifierFrom(sock, wdUsec, wdPID, os.Getpid(), underSystemd())
}

func notifierFrom(sock, wdUsec, wdPID string, pid int, managed bool) *Notifier {
	n := &Notifier{managed: managed}
	if strings.HasPrefix(sock, "/") || (strings.HasPrefix(sock, "@") && len(sock) > 1) {
		n.b = &sdNotifier{addr: &net.UnixAddr{Name: sock, Net: "unixgram"}}
		n.managed = true
	}
	if us, err := strconv.ParseUint(wdUsec, 10, 63); err == nil && us > 0 &&
		(wdPID == "" || wdPID == strconv.Itoa(pid)) && us < uint64(1<<63-1)/1000 {
		n.wd = time.Duration(us) * time.Microsecond
	}
	return n
}

// underSystemd reports whether systemd started this process: systemd sets
// INVOCATION_ID for every unit it runs, and is the parent of the main
// process (PID 1 for system units, a "systemd" process for user units).
// A shell in a terminal that a unit started inherits INVOCATION_ID but has
// another parent.
func underSystemd() bool {
	if os.Getenv("INVOCATION_ID") == "" {
		return false
	}
	pp := os.Getppid()
	if pp == 1 {
		return true
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pp) + "/comm")
	return err == nil && string(b) == "systemd\n"
}

// sdNotifier sends sd_notify datagrams.
type sdNotifier struct {
	addr *net.UnixAddr
}

func (s *sdNotifier) send(msg string) error {
	c, err := net.DialUnix("unixgram", nil, s.addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Write([]byte(msg))
	return err
}

func (s *sdNotifier) ready() error             { return s.send("READY=1") }
func (s *sdNotifier) status(text string) error { return s.send("STATUS=" + text) }
func (s *sdNotifier) watchdog() error          { return s.send("WATCHDOG=1") }
func (s *sdNotifier) stopping() error          { return s.send("STOPPING=1") }
func (s *sdNotifier) extendTimeout(d time.Duration) error {
	return s.send("EXTEND_TIMEOUT_USEC=" + strconv.FormatInt(d.Microseconds(), 10))
}

// reloading sends RELOADING=1 with MONOTONIC_USEC, which systemd 253 and
// later require for Type=notify-reload.
func (s *sdNotifier) reloading() error {
	msg := "RELOADING=1"
	if us, ok := monotonicUsec(); ok {
		msg += "\nMONOTONIC_USEC=" + strconv.FormatInt(us, 10)
	}
	return s.send(msg)
}

// monotonicUsec reads CLOCK_MONOTONIC, the clock systemd compares
// MONOTONIC_USEC with.
func monotonicUsec() (int64, bool) {
	var ts syscall.Timespec
	const clockMonotonic = 1
	_, _, e := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, clockMonotonic, uintptr(unsafe.Pointer(&ts)), 0)
	if e != 0 {
		return 0, false
	}
	return int64(ts.Sec)*1e6 + int64(ts.Nsec)/1e3, true
}
