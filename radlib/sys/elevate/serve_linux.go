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
	return c, resetLimits()
}

// resetLimits undoes the resource limits the caller had: exec keeps
// them, pkexec's too, and with them the caller would choose the byte at
// which a file the helper writes stops growing (RLIMIT_FSIZE), or the
// moment the helper is killed or runs out of memory. Root may raise
// them. Core dumps, which could hold what the helper read, are off.
func resetLimits() error {
	const unlimited = ^uint64(0) // RLIM_INFINITY
	for _, l := range []struct {
		name string
		res  int
		want uint64
	}{
		{"FSIZE", syscall.RLIMIT_FSIZE, unlimited},
		{"CPU", syscall.RLIMIT_CPU, unlimited},
		{"AS", syscall.RLIMIT_AS, unlimited},
		{"DATA", syscall.RLIMIT_DATA, unlimited},
		{"CORE", syscall.RLIMIT_CORE, 0},
	} {
		want := syscall.Rlimit{Cur: l.want, Max: l.want}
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
