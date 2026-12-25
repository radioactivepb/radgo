package elevate

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func isElevated() bool { return os.Geteuid() == 0 }

// prepare reads PKEXEC_UID, then resets the environment: pkexec already
// clears it, but the variables it keeps (LANG, LC_*, TERM, SHELL) are
// not ours (SR0 B2).
func prepare() (Caller, error) {
	c := Caller{UID: -1}
	if u, err := strconv.Atoi(os.Getenv("PKEXEC_UID")); err == nil && u >= 0 {
		c.UID = u
	}
	os.Clearenv()
	fixedEnv("PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8")
	if err := os.Chdir("/"); err != nil {
		return c, err
	}
	syscall.Umask(0o022)
	leaveTerminal()
	return c, resetLimits()
}

// leaveTerminal gives the helper a session of its own, as on macOS:
// pkexec keeps the caller's, whose terminal could otherwise stop the
// helper (Ctrl-Z), and with it all its timeouts, or kill it in the middle
// of a handler, and could type into a program a handler starts that asks
// on /dev/tty.
//
// The leader of a process group, as a shell's job is, cannot start a
// session. It gives up the terminal instead, and catches the signals the
// terminal can still send to its group (and the hangup that giving it up
// sends, when it leads the session too).
func leaveTerminal() {
	if _, err := syscall.Setsid(); err == nil {
		return
	}
	// Notify, not Ignore: see channel.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT,
		syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	// This open fails when there is no terminal to leave.
	if fd, err := syscall.Open("/dev/tty", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0); err == nil {
		syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCNOTTY, 0)
		syscall.Close(fd)
	}
}

// resetLimits undoes the resource limits the caller had: exec keeps
// them, pkexec's too, and with them the caller would choose the byte at
// which a file the helper writes stops growing (RLIMIT_FSIZE), or the
// moment the helper is killed or runs out of memory. The stack limit
// decides whether programs the helper starts run at all, and how their
// memory is laid out: it gets the kernel's default. Core dumps, which
// could hold what the helper read, are off.
//
// Root may raise them all. Where it may not (a container without
// CAP_SYS_RESOURCE) and the caller had a lower hard limit, the helper
// does not start: it would run with a limit of the caller's choice.
func resetLimits() error {
	const unlimited = ^uint64(0) // RLIM_INFINITY
	for _, l := range []struct {
		name string
		res  int
		want syscall.Rlimit
	}{
		{"FSIZE", syscall.RLIMIT_FSIZE, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"CPU", syscall.RLIMIT_CPU, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"AS", syscall.RLIMIT_AS, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"DATA", syscall.RLIMIT_DATA, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"STACK", syscall.RLIMIT_STACK, syscall.Rlimit{Cur: 8 << 20, Max: unlimited}},
		{"CORE", syscall.RLIMIT_CORE, syscall.Rlimit{}},
	} {
		want := l.want
		var have syscall.Rlimit
		if err := syscall.Getrlimit(l.res, &have); err == nil && have == want {
			continue
		}
		// Without root this can fail; Serve then stops with
		// ErrNotElevated, which says more.
		if err := syscall.Setrlimit(l.res, &want); err != nil && os.Geteuid() == 0 {
			return fmt.Errorf("elevate: resetting RLIMIT_%s: %w", l.name, err)
		}
	}
	return nil
}

// splitArgs: on Linux the channel is stdin and stdout, so every
// argument after HelperArg is the app's.
func splitArgs(args []string) (string, []string, error) { return "", args[2:], nil }

// channel keeps stdin and a copy of stdout for the channel, then points
// fd 1 at stderr.
func channel(string, *Caller) (io.Reader, io.Writer, error) {
	fd, err := syscall.Dup(1)
	if err != nil {
		return nil, nil, err
	}
	syscall.CloseOnExec(fd)
	// Non-blocking, so the os.File is pollable and writes can have a
	// deadline (writeTimeout). Only this fd uses the pipe after Dup3.
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, nil, err
	}
	if err := syscall.Dup3(2, 1, 0); err != nil {
		syscall.Close(fd)
		return nil, nil, err
	}
	// fd 1 and 2 are the caller's stderr. Once the caller is gone a
	// write there must fail with EPIPE, not kill the helper with SIGPIPE
	// in the middle of a handler's cleanup.
	// Notify, not Ignore: an ignored signal stays ignored in programs a
	// handler starts, which then miss the SIGPIPE they rely on.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return os.Stdin, os.NewFile(uintptr(fd), "elevate-channel"), nil
}
