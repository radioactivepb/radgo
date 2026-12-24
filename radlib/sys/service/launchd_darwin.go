package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// launchctl is run by absolute path with an argument list, never through
// a shell.
const launchctl = "/bin/launchctl"

const daemonDir = "/Library/LaunchDaemons"

func notOnUserAsRoot(scope Scope) error {
	if scope == User && os.Geteuid() == 0 {
		// Root writing into a folder another user can change (sudo
		// keeps HOME) could be led through links that user plants.
		return fmt.Errorf("%w (User scope as root; use System)", ErrUnsupported)
	}
	return nil
}

func plistPath(scope Scope, name string) (string, error) {
	if scope == System {
		return filepath.Join(daemonDir, name+".plist"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", name+".plist"), nil
}

// readOwnPlist reads a plist: present says it exists, own that it is a
// regular file carrying the marker.
func readOwnPlist(path string) (present, own bool, err error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return true, false, fileErr(err)
	}
	if !fi.Mode().IsRegular() {
		return true, false, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return true, false, fileErr(err)
	}
	return true, hasPlistMarker(b), nil
}

func fileErr(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (%v)", ErrNeedsElevation, err)
	}
	return err
}

// domain is the launchd domain for scope: system, gui/<uid> when the user
// has a GUI session, else user/<uid>.
func domain(ctx context.Context, scope Scope) string {
	if scope == System {
		return "system"
	}
	uid := strconv.Itoa(os.Getuid())
	if _, _, err := runLaunchctl(ctx, "print", "gui/"+uid); err == nil {
		return "gui/" + uid
	}
	return "user/" + uid
}

// launchctlError is a failed launchctl run.
type launchctlError struct {
	args []string
	code int
	text string
}

func (e *launchctlError) Error() string {
	return fmt.Sprintf("service: launchctl %s: exit status %d: %s", strings.Join(e.args, " "), e.code, e.text)
}

// runLaunchctl runs launchctl and returns its output, at most 64 KiB.
func runLaunchctl(ctx context.Context, args ...string) (stdout []byte, code int, err error) {
	cmd := exec.CommandContext(ctx, launchctl, args...)
	var out, errb limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		text := strings.TrimSpace(errb.String())
		if text == "" {
			text = strings.TrimSpace(out.String())
		}
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[:i]
		}
		le := &launchctlError{args: args, code: ee.ExitCode(), text: text}
		if strings.Contains(text, "Operation not permitted") || strings.Contains(text, "Permission denied") ||
			strings.Contains(text, "requires root") {
			return out.Bytes(), le.code, fmt.Errorf("%w (%v)", ErrNeedsElevation, le)
		}
		return out.Bytes(), le.code, le
	}
	if err != nil {
		return nil, -1, fmt.Errorf("service: launchctl: %w", err)
	}
	return out.Bytes(), 0, nil
}

// limitedBuffer keeps the first 64 KiB written to it.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxLaunchctlList - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// loaded reports whether the job is loaded in dom. Only launchctl's "no
// such job" answers mean false; other failures are errors.
func loaded(ctx context.Context, dom, name string) (bool, error) {
	_, _, err := runLaunchctl(ctx, "print", dom+"/"+name)
	var le *launchctlError
	if errors.As(err, &le) && notFound(le.code) {
		return false, nil
	}
	return err == nil, err
}

// notFound reports launchctl's exit codes for a job that is not loaded:
// ESRCH (3) and 113 ("Could not find service").
func notFound(code int) bool { return code == 3 || code == 113 }

func install(ctx context.Context, c *Config) error {
	if err := notOnUserAsRoot(c.Scope); err != nil {
		return err
	}
	if c.Scope == System && !c.AllowWritableExec {
		if err := checkExecSafe(c.Exec[0]); err != nil {
			return err
		}
		// launchd opens a root daemon's log as root and follows links:
		// a folder others can change would let them aim it at any file.
		if c.LogPath != "" && c.Account == "" {
			if err := checkDirSafe(filepath.Dir(c.LogPath)); err != nil {
				return fmt.Errorf("service: LogPath: %w", err)
			}
		}
	}
	path, err := plistPath(c.Scope, c.Name)
	if err != nil {
		return err
	}
	present, own, err := readOwnPlist(path)
	if err != nil {
		return err
	}
	if present && !own {
		return fmt.Errorf("%w: %s", ErrExists, path)
	}
	home, _ := os.UserHomeDir()
	b, err := marshalJob(c, home)
	if err != nil {
		return err
	}
	if c.Scope == User {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fileErr(err)
		}
	}
	if err := writeDefinition(path, b, c.Scope); err != nil {
		return err
	}
	// A job that starts on demand is loaded now, so that its sockets
	// listen from here on, as a systemd socket unit does. One that starts
	// at load waits for Start or the next login or boot, as Install does
	// not start the program.
	if len(c.Listen) > 0 && c.Start == StartManual {
		return bootstrap(ctx, domain(ctx, c.Scope), c.Name, path)
	}
	return nil
}

// bootstrap loads the job; one that is loaded already keeps the
// definition it has.
func bootstrap(ctx context.Context, dom, name, path string) error {
	ok, err := loaded(ctx, dom, name)
	if err != nil || ok {
		return err
	}
	_, _, err = runLaunchctl(ctx, "bootstrap", dom, path)
	var le *launchctlError
	if errors.As(err, &le) && (le.code == 37 || le.code == 5) {
		// EALREADY, or EIO, which macOS also gives for a job that is
		// already loaded, and for one the user switched off in Login
		// Items: only the first is fine.
		if now, lerr := loaded(ctx, dom, name); lerr == nil && now {
			err = nil
		}
	}
	return err
}

func uninstall(ctx context.Context, scope Scope, name string) error {
	if err := notOnUserAsRoot(scope); err != nil {
		return err
	}
	path, err := plistPath(scope, name)
	if err != nil {
		return err
	}
	present, own, err := readOwnPlist(path)
	if err != nil {
		return err
	}
	dom := domain(ctx, scope)
	if !present {
		// Uninstall boots the job out before it removes the plist, so a
		// job still loaded without it is not ours to stop.
		if ok, err := loaded(ctx, dom, name); err != nil {
			return err
		} else if ok {
			return fmt.Errorf("%w: job %s/%s", ErrExists, dom, name)
		}
		return ErrNotInstalled
	}
	if !own {
		return fmt.Errorf("%w: %s", ErrExists, path)
	}
	if err := bootout(ctx, dom, name); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fileErr(err)
	}
	return nil
}

// bootout unloads the job, which stops it; a job that is not loaded is
// fine.
func bootout(ctx context.Context, dom, name string) error {
	if ok, err := loaded(ctx, dom, name); err != nil || !ok {
		return err
	}
	_, _, err := runLaunchctl(ctx, "bootout", dom+"/"+name)
	var le *launchctlError
	// Not loaded any more is done; EINPROGRESS (36) and EIO (5) come
	// back while the job is still exiting: wait below.
	if errors.As(err, &le) && (notFound(le.code) || le.code == 36 || le.code == 5) {
		err = nil
	}
	if err != nil {
		return err
	}
	for {
		ok, err := loaded(ctx, dom, name)
		if err != nil || !ok {
			return err
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

func start(ctx context.Context, scope Scope, name string) error {
	if err := notOnUserAsRoot(scope); err != nil {
		return err
	}
	path, err := plistPath(scope, name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	dom := domain(ctx, scope)
	if err := bootstrap(ctx, dom, name, path); err != nil {
		return err
	}
	if _, _, err := runLaunchctl(ctx, "kickstart", dom+"/"+name); err != nil {
		return err
	}
	// kickstart has started the program. Wait a little for it to show as
	// running or to fail; a program that ends at once still started.
	for i := 0; i < 20; i++ {
		info, err := query(ctx, scope, name)
		if err != nil {
			return err
		}
		switch info.State {
		case Running:
			return nil
		case Failed:
			return fmt.Errorf("service: %s exited with status %d", name, info.ExitCode)
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func stop(ctx context.Context, scope Scope, name string) error {
	if err := notOnUserAsRoot(scope); err != nil {
		return err
	}
	path, err := plistPath(scope, name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	return bootout(ctx, domain(ctx, scope), name)
}

func reload(ctx context.Context, scope Scope, name string) error {
	if err := notOnUserAsRoot(scope); err != nil {
		return err
	}
	path, err := plistPath(scope, name)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	if err != nil {
		return fileErr(err)
	}
	if !hasPlistReload(b) {
		return ErrNoReload
	}
	if scope == System && os.Geteuid() != 0 {
		return fmt.Errorf("%w (only root can signal a system job)", ErrNeedsElevation)
	}
	_, _, err = runLaunchctl(ctx, "kill", "SIGHUP", domain(ctx, scope)+"/"+name)
	var le *launchctlError
	if errors.As(err, &le) && notFound(le.code) {
		return ErrNotRunning // not loaded, or loaded with no process
	}
	return err
}

func query(ctx context.Context, scope Scope, name string) (Info, error) {
	if err := notOnUserAsRoot(scope); err != nil {
		return Info{}, err
	}
	if scope == System && os.Geteuid() != 0 {
		// "launchctl list" shows the system domain only to root, and
		// "launchctl print" output is not meant for parsing.
		return Info{}, fmt.Errorf("%w (launchctl shows system jobs only to root)", ErrNeedsElevation)
	}
	path, err := plistPath(scope, name)
	if err != nil {
		return Info{}, err
	}
	var in Info
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ok, err := loaded(ctx, domain(ctx, scope), name)
		if err != nil {
			return Info{}, err
		}
		if !ok {
			return Info{State: NotInstalled}, nil
		}
	case err != nil:
		return Info{}, fileErr(err)
	default:
		var job struct {
			RunAtLoad bool `plist:"RunAtLoad"`
		}
		plist.Unmarshal(b, &job)
		in.AutoStart = job.RunAtLoad
	}
	in.State = Stopped
	out, _, err := runLaunchctl(ctx, "list", name)
	if err != nil {
		return in, nil // not loaded
	}
	l, err := parseLaunchctlList(out)
	if err != nil {
		return Info{}, err
	}
	if l.HasPID && l.PID > 0 {
		in.State, in.PID = Running, l.PID
	} else if l.HasLastExit {
		in.ExitCode, in.ExitKnown = launchdExit(l.LastExit), true
		if in.ExitCode != 0 {
			in.State = Failed
		}
	}
	return in, nil
}
