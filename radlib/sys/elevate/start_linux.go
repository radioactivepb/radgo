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
	"strings"
	"sync"
	"syscall"
	"time"
)

// pkexecPaths are the only places pkexec is taken from; never PATH.
var pkexecPaths = []string{"/usr/bin/pkexec", "/bin/pkexec"}

// startHooks are what start reads from the system, so tests can stand in
// a fake pkexec (the test binary) in a folder the user owns.
var startHooks = struct {
	check   func(p string, setuidOK bool) error
	sandbox func() bool
}{
	check:   func(p string, setuidOK bool) error { return checkUnix(osUnixFS{}, p, setuidOK) },
	sandbox: inSandbox,
}

// inSandbox reports Flatpak or Snap, where pkexec cannot reach the host.
func inSandbox() bool {
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return true
	}
	return os.Getenv("FLATPAK_ID") != "" || os.Getenv("SNAP") != ""
}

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

func start(ctx context.Context, o *Options) (*Helper, error) {
	if startHooks.sandbox() {
		return nil, fmt.Errorf("%w (inside Flatpak or Snap)", ErrUnsupported)
	}
	path, err := helperPath(o.Path)
	if err != nil {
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
	// (SR0 I5). A /bin -> usr/bin link is resolved first.
	if r, err := filepath.EvalSymlinks(pkexec); err != nil {
		return nil, err
	} else if err := startHooks.check(r, true); err != nil {
		return nil, err
	}

	// argv: pkexec, helper, HelperArg, args. The helper path is
	// absolute, so pkexec never takes it for an option.
	cmd := exec.Command(pkexec, append([]string{path, HelperArg}, o.Args...)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &firstLine{max: maxText}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("elevate: starting pkexec: %w", err)
	}

	var waitErr error
	exited := make(chan struct{})
	go func() { waitErr = cmd.Wait(); close(exited) }()
	wait := func(timeout time.Duration) error {
		select {
		case <-exited:
		case <-time.After(timeout):
			return errors.New("elevate: the helper did not exit in time")
		}
		return exitStatus(waitErr)
	}

	type hello struct {
		h   *Helper
		err error
	}
	got := make(chan hello, 1)
	go func() {
		h, err := handshake(stdout, stdin, o.MaxMessage, wait)
		got <- hello{h, err}
	}()
	select {
	case r := <-got:
		if r.err == nil {
			return r.h, nil
		}
		stdin.Close()
		select {
		case <-exited:
			return nil, pkexecError(waitErr, stderr.String(), r.err)
		case <-time.After(graceTimeout):
			return nil, r.err
		}
	case <-ctx.Done():
		// The user may still see the prompt. pkexec runs with our real
		// uid until it execs the helper, so it can be stopped; after
		// that, closing the channel ends the helper.
		stdin.Close()
		cmd.Process.Signal(syscall.SIGTERM)
		return nil, ctx.Err()
	}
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
		return ErrCanceled
	case 127:
		if stderr != "" {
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
