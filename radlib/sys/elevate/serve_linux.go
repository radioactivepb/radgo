package elevate

import (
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
	return c, nil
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
