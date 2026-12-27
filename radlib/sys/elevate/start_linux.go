package elevate

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/sandbox"
)

// pkexecPaths are the only places pkexec is taken from; never PATH.
var pkexecPaths = []string{"/usr/bin/pkexec", "/bin/pkexec"}

// startHooks are what start reads from the system, so tests can stand in
// a fake pkexec (the test binary) in a folder the user owns.
var startHooks = struct {
	check   func(p string, setuidOK bool) error
	sandbox func() bool
	execed  func(pid int) (root, known bool)
	env     func() []string
}{
	check:   func(p string, setuidOK bool) error { return checkUnix(osUnixFS{}, p, setuidOK) },
	sandbox: inSandbox,
	execed:  execedAsRoot,
	env:     pkexecEnv,
}

// inSandbox reports that this program is a Flatpak or Snap app, where
// pkexec cannot reach the host. The variables of a terminal it was
// started from do not count.
func inSandbox() bool { return sandbox.Flatpak() || sandbox.Snap() }

// helperPath resolves the helper: opt.Path, or the running executable,
// which must still be the file that started (/proc/self/exe).
func helperPath(p string) (string, error) {
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		if l, err := os.Readlink("/proc/self/exe"); err == nil && strings.HasSuffix(l, " (deleted)") {
			return "", &PathError{exe, "the program was replaced since it started; restart it first"}
		}
		r, err := filepath.EvalSymlinks(exe)
		if err != nil {
			return "", err
		}
		a, err1 := os.Stat(r)
		b, err2 := os.Stat("/proc/self/exe")
		if err1 != nil || err2 != nil || !os.SameFile(a, b) {
			return "", &PathError{r, "is not the running program (replaced since it started?)"}
		}
		return r, nil
	}
	return filepath.EvalSymlinks(p)
}

func checkPath(p string) error { return checkUnix(osUnixFS{}, p, false) }

func checkFolder(p string) error { return checkUnixFolder(osUnixFS{}, p) }

func start(ctx context.Context, o *Options) (*Helper, error) {
	if startHooks.sandbox() {
		return nil, fmt.Errorf("%w (inside Flatpak or Snap)", ErrUnsupported)
	}
	path, err := helperPath(o.Path)
	if err != nil {
		return nil, err
	}
	if err := visiblePath(path); err != nil {
		return nil, err
	}
	if err := startHooks.check(path, false); err != nil {
		return nil, err
	}
	pkexec := ""
	for _, p := range pkexecPaths {
		if _, err := os.Lstat(p); err == nil {
			pkexec = p
			break
		}
	}
	if pkexec == "" {
		return nil, fmt.Errorf("%w (no pkexec)", ErrUnsupported)
	}
	// pkexec is setuid root; otherwise it is checked like the helper
	// (SR0 I5), and the resolved path that passed is the one run.
	pkexec, err = filepath.EvalSymlinks(pkexec)
	if err != nil {
		return nil, err
	}
	if err := startHooks.check(pkexec, true); err != nil {
		return nil, err
	}

	// The channel is two plain pipes, so that reaping the process never
	// closes the end the reader is still draining.
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	// argv: pkexec, helper, HelperArg, args. The helper path is
	// absolute, so pkexec never takes it for an option.
	cmd := exec.Command(pkexec, append([]string{path, HelperArg}, o.Args...)...)
	cmd.Env = startHooks.env()
	cmd.Stdin, cmd.Stdout = inR, outW
	stderr := &firstLine{max: maxText}
	cmd.Stderr = stderr
	// A program a handler started may keep the helper's stderr open
	// after the helper exits; Wait then stops copying after this long
	// instead of waiting for it.
	cmd.WaitDelay = time.Second
	if err := ctx.Err(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, err // no prompt for a request already given up
	}
	err = cmd.Start()
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, fmt.Errorf("elevate: starting pkexec: %w", err)
	}

	var waitErr error
	exited := make(chan struct{})
	go func() { waitErr = cmd.Wait(); close(exited) }()
	wait := func(timeout time.Duration) error {
		defer outR.Close()
		select {
		case <-exited:
		case <-time.After(timeout):
			return errors.New("elevate: the helper did not exit in time")
		}
		return exitStatus(waitErr)
	}
	// fail closes the channel, so a helper that started exits, and stops
	// pkexec if it is still ours to stop (before it execs the helper it
	// runs with our real uid; after, the signal is refused). The process
	// is reaped in the background.
	fail := func(err error) (*Helper, error) {
		inW.Close()
		outR.Close()
		cmd.Process.Signal(syscall.SIGTERM)
		return nil, err
	}

	type hello struct {
		h   *Helper
		err error
	}
	got := make(chan hello, 1)
	go func() {
		h, err := handshake(outR, inW, o.MaxMessage, wait)
		got <- hello{h, err}
	}()
	// The prompt runs inside pkexec, so there is no timer while it is
	// open. Once pkexec has exec'd the helper (its real uid is root),
	// the helper has helloTimeout to answer (SR0 I6). Where /proc hides
	// other users' processes (hidepid), that cannot be seen: then the
	// prompt and the helper together get unseenTimeout.
	execed := make(chan time.Duration, 1)
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		for {
			root, known := startHooks.execed(cmd.Process.Pid)
			if root || !known {
				d := helloTimeout
				if !known {
					d = unseenTimeout
				}
				execed <- d
				return
			}
			select {
			case <-stopWatch:
				return
			case <-exited:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	var helloT <-chan time.Time
	for {
		select {
		case r := <-got:
			if errors.Is(r.err, errProtocol) || errors.Is(r.err, ErrTooLarge) {
				return fail(r.err) // a helper that sent a bad first frame
			}
			if r.err != nil {
				// No frame at all: usually pkexec has exited (cancelled,
				// denied). Closing stdin ends a helper that did start.
				inW.Close()
				select {
				case <-exited:
					return fail(pkexecError(waitErr, stderr.String(), r.err))
				case <-time.After(graceTimeout):
					return fail(r.err)
				}
			}
			// pkexec execs the helper in place: same process, and root.
			if r.h.pid != cmd.Process.Pid || r.h.euid != 0 {
				return fail(fmt.Errorf("%w: hello from pid %d euid %d, started pid %d", errProtocol, r.h.pid, r.h.euid, cmd.Process.Pid))
			}
			return r.h, nil
		case d := <-execed:
			helloT = time.After(d)
		case <-helloT:
			return fail(errors.New("elevate: the helper did not answer in time"))
		case <-ctx.Done():
			// The user may still see the prompt; fail stops pkexec.
			return fail(ctx.Err())
		}
	}
}

// pkexecEnv is the environment pkexec gets: what its dialog and text
// agent need, nothing else. pkexec refuses (exit 127) a SHELL not in
// /etc/shells, and values it keeps that contain "%", ".." or (except
// XAUTHORITY) "/", which would look like a denial, so those are left
// out. pkexec finds the session's polkit agent itself.
func pkexecEnv() []string {
	env := []string{"PATH=/usr/bin:/bin"}
	for _, k := range []string{"DISPLAY", "XAUTHORITY", "LANG", "TERM"} {
		v := os.Getenv(k)
		if v == "" || strings.Contains(v, "%") || strings.Contains(v, "..") || k != "XAUTHORITY" && strings.Contains(v, "/") {
			continue
		}
		env = append(env, k+"="+v)
	}
	return env
}

// execedAsRoot reports whether process pid has root as its real user
// ID: pkexec switches to it just before it execs the helper, after the
// prompt. known is false when /proc does not show the process (hidepid,
// or it has exited).
func execedAsRoot(pid int) (root, known bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "Uid:" {
			return f[1] == "0", true
		}
	}
	return false, false
}

// pkexecError maps pkexec's exit before the helper's hello (design
// section 3, "Exit and cancel mapping").
func pkexecError(waitErr error, stderr string, readErr error) error {
	var ee *exec.ExitError
	if !errors.As(waitErr, &ee) {
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		return fmt.Errorf("elevate: the helper exited before answering")
	}
	switch ee.ExitCode() {
	case 126:
		return ErrCancelled
	case 127:
		// pkexec does not translate these texts.
		switch {
		case strings.HasSuffix(stderr, ": Not authorized"):
			// A cancelled prompt ends like this too with KDE's agent, which
			// does not tell polkit that the user cancelled (#493).
			return fmt.Errorf("%w: the password prompt was cancelled, or the password was not accepted", ErrDenied)
		case strings.Contains(stderr, "No authentication agent found"),
			strings.Contains(stderr, "Error creating textual authentication agent"):
			return fmt.Errorf("%w: this session has no password prompt", ErrDenied)
		case stderr != "":
			return fmt.Errorf("%w: %s", ErrDenied, stderr)
		}
		return ErrDenied
	}
	if stderr != "" {
		return fmt.Errorf("elevate: the helper exited with status %d: %s", ee.ExitCode(), stderr)
	}
	return fmt.Errorf("elevate: the helper exited with status %d", ee.ExitCode())
}

func exitStatus(err error) error {
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // exited with 0; something it started still holds stderr
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("elevate: the helper exited with status %d", ee.ExitCode())
	}
	return err
}

// firstLine keeps the first non-empty line written to it, sanitized
// (SR0 M6), and drops the rest.
type firstLine struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (f *firstLine) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buf.Len() < 4*f.max {
		f.buf.Write(p[:min(len(p), 4*f.max-f.buf.Len())])
	}
	return len(p), nil
}

func (f *firstLine) String() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	sc := bufio.NewScanner(bytes.NewReader(f.buf.Bytes()))
	for sc.Scan() {
		if l := sanitize(sc.Text(), f.max); l != "" {
			return l
		}
	}
	return ""
}
