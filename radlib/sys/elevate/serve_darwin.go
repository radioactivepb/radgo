package elevate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// callerEnv carries the caller's user ID across the helper's restart. It
// is informational, as Caller is: whoever starts the helper as root some
// other way could set it too.
const callerEnv = "RADLIB_ELEVATE_CALLER"

// serveHooks let a test run prepare without being root.
var serveHooks = struct {
	uid, euid func() int
	become    func() error
	check     func(p string) error
	exec      func(path string, argv, env []string) error
}{
	uid: syscall.Getuid, euid: syscall.Geteuid, become: becomeRoot,
	check: func(p string) error { return checkUnix(osUnixFS{}, p, false) },
	exec:  syscall.Exec,
}

// prepare restarts the helper as root proper with a fixed environment
// (SR0 I7). The tool that Authorization Services runs keeps the caller's
// real user ID, and with it every variable but DYLD_*, the open files,
// the groups and the limits. In the restarted process prepare clears the
// environment again and returns.
func prepare() (Caller, error) {
	c := Caller{UID: -1}
	uid, root := serveHooks.uid(), serveHooks.euid() == 0
	from, ok := parseUID(os.Getenv(callerEnv))
	if root && (uid != 0 || !ok) {
		return c, restart(uid) // returns only an error
	}
	if ok {
		c.UID = from
	}
	env := baseEnv()
	os.Clearenv()
	fixedEnv(env...)
	if err := os.Chdir("/"); err != nil {
		return c, err
	}
	syscall.Umask(0o022)
	return c, nil
}

// baseEnv is the helper's environment: fixed, but for a LANG that can
// only name a locale.
func baseEnv() []string {
	env := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/root"}
	if l := os.Getenv("LANG"); plainLocale(l) {
		env = append(env, "LANG="+l)
	}
	return env
}

func plainLocale(s string) bool {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == '_', c == '.', c == '@', c == '-':
		default:
			return false
		}
	}
	return s != "" && len(s) <= 32
}

// parseUID reads a user ID as restart writes it.
func parseUID(s string) (int, bool) {
	n, err := strconv.ParseUint(s, 10, 32)
	return int(n), err == nil && strconv.FormatUint(n, 10) == s
}

// restart runs this program again in place, with only stdin, stdout and
// stderr.
func restart(uid int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	// Start checked this path, but any program can have the helper
	// started from anywhere.
	if err := serveHooks.check(exe); err != nil {
		return err
	}
	if err := serveHooks.become(); err != nil {
		return err
	}
	// A session of its own: the caller's terminal could otherwise stop
	// the helper (Ctrl-Z), and with it all its timeouts, or kill it in
	// the middle of a handler. This fails only for the leader of a
	// process group, which macOS's tool never is; sudo may make it one.
	if _, err := syscall.Setsid(); err != nil && uid != 0 {
		return fmt.Errorf("elevate: setsid: %w", err)
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	syscall.Umask(0o022)
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 0)
	if err := resetLimits(); err != nil {
		return err
	}
	if err := closeOnExec(); err != nil {
		return err
	}
	if err := resetSignals(); err != nil {
		return err
	}
	env := append(baseEnv(), callerEnv+"="+strconv.Itoa(uid))
	err = serveHooks.exec(exe, append([]string{exe}, os.Args[1:]...), env)
	if err == nil {
		err = errors.New("exec returned")
	}
	return fmt.Errorf("elevate: restarting the helper: %w", err)
}

// resetSignals makes the program that this thread execs start with every
// signal at its default action and none blocked: exec keeps ignored and
// blocked signals, and the programs a handler starts would inherit them.
func resetSignals() error {
	// exec resets a signal that has a handler.
	signal.Notify(make(chan os.Signal, 1))
	runtime.LockOSThread() // until exec
	lib, err := libSystem()
	if err != nil {
		return err
	}
	mask, err := lib.Sym("pthread_sigmask")
	if err != nil {
		return err
	}
	const setMask = 3 // SIG_SETMASK
	f := new(ffi.Frame).Int(setMask).Ptr(unsafe.Pointer(new(uint32))).Int(0)
	if err := f.Call(mask); err != nil {
		return err
	}
	if int32(f.R0) != 0 {
		return errors.New("elevate: pthread_sigmask failed")
	}
	return nil
}

// becomeRoot makes root the real, effective and saved user, and wheel
// the only group.
func becomeRoot() error {
	if err := syscall.Setgroups([]int{0}); err != nil {
		return fmt.Errorf("elevate: setgroups: %w", err)
	}
	if err := syscall.Setgid(0); err != nil {
		return fmt.Errorf("elevate: setgid: %w", err)
	}
	if err := syscall.Setuid(0); err != nil {
		return fmt.Errorf("elevate: setuid: %w", err)
	}
	if syscall.Getuid() != 0 || syscall.Getgid() != 0 {
		return errors.New("elevate: could not become root")
	}
	return nil
}

// closeOnExec marks every open file but the first three, so the
// restarted helper has none of the caller's.
func closeOnExec() error {
	d, err := os.Open("/dev/fd")
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, n := range names {
		if fd, err := strconv.Atoi(n); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}

// resetLimits undoes the caller's resource limits, as on Linux (see
// there). The stack's hard limit stays: macOS has one of its own.
func resetLimits() error {
	const unlimited = 1<<63 - 1 // RLIM_INFINITY
	for _, l := range []struct {
		name string
		res  int
		want syscall.Rlimit
	}{
		{"FSIZE", syscall.RLIMIT_FSIZE, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"CPU", syscall.RLIMIT_CPU, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"AS", syscall.RLIMIT_AS, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"DATA", syscall.RLIMIT_DATA, syscall.Rlimit{Cur: unlimited, Max: unlimited}},
		{"STACK", syscall.RLIMIT_STACK, syscall.Rlimit{Cur: 8 << 20, Max: 8 << 20}},
		{"CORE", syscall.RLIMIT_CORE, syscall.Rlimit{}},
	} {
		want := l.want
		var have syscall.Rlimit
		if err := syscall.Getrlimit(l.res, &have); err == nil {
			if l.res == syscall.RLIMIT_STACK {
				want.Max = max(have.Max, want.Cur)
			}
			if have == want {
				continue
			}
		}
		if err := syscall.Setrlimit(l.res, &want); err != nil {
			return fmt.Errorf("elevate: resetting RLIMIT_%s: %w", l.name, err)
		}
	}
	return nil
}

// splitArgs: as on Linux the channel is stdin and stdout, so every
// argument after HelperArg is the app's.
func splitArgs(args []string) (string, []string, error) { return "", args[2:], nil }

// channel takes stdin and stdout, which are one socket, for the channel.
// It then points stdin at /dev/null and stdout at stderr.
func channel(string, *Caller) (io.Reader, io.Writer, error) {
	var files [2]*os.File
	for i := range files {
		fd, err := syscall.Dup(i)
		if err != nil {
			return nil, nil, err
		}
		syscall.CloseOnExec(fd)
		// Non-blocking, so reads and writes can have a deadline
		// (writeTimeout). It counts for the other half too, as both
		// share the socket, so both are made here.
		if err := syscall.SetNonblock(fd, true); err != nil {
			return nil, nil, err
		}
		files[i] = os.NewFile(uintptr(fd), "elevate-channel")
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, nil, err
	}
	defer null.Close()
	if err := syscall.Dup2(int(null.Fd()), 0); err != nil {
		return nil, nil, err
	}
	if err := syscall.Dup2(2, 1); err != nil {
		return nil, nil, err
	}
	// As on Linux: a write to a stderr nobody reads fails with EPIPE
	// instead of killing the helper in the middle of a handler.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return files[0], files[1], nil
}
