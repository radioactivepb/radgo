//go:build unix

package shellenv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const loginShells = true

func envKeyEqual(a, b string) bool { return a == b }

// passwdFile is read to find the user's login shell when $SHELL is unset.
// Tests point it elsewhere.
var passwdFile = "/etc/passwd"

// shellPath picks the shell to run.
func shellPath(o Options) string {
	if o.Shell != "" {
		return o.Shell
	}
	if s := os.Getenv("SHELL"); filepath.IsAbs(s) {
		return s
	}
	if s := passwdShell(passwdFile, os.Getuid()); s != "" {
		return s
	}
	return "/bin/sh"
}

// passwdShell returns the login shell of uid in the passwd file at path,
// or "" if it has none there.
func passwdShell(path string, uid int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	want := strconv.Itoa(uid)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// name:password:uid:gid:gecos:home:shell
		fields := strings.Split(sc.Text(), ":")
		if len(fields) == 7 && fields[2] == want && filepath.IsAbs(fields[6]) {
			return fields[6]
		}
	}
	return ""
}

func load(ctx context.Context, o Options) ([]string, error) {
	shell := shellPath(o)
	if !filepath.IsAbs(shell) {
		return nil, fmt.Errorf("shellenv: shell %q is not an absolute path", shell)
	}
	var b [16]byte
	rand.Read(b[:])
	marker := "_SHELLENV_" + hex.EncodeToString(b[:]) + "_"
	// Plain enough for sh, bash, zsh, ksh and fish alike. "command"
	// skips an alias or function named env from the start-up files.
	script := "printf '%s' " + marker + "; command env -0; printf '%s' " + marker

	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", script)
	// A new session: no controlling terminal for an interactive shell to
	// take over, and one process group to kill with everything the
	// start-up files started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	// A background job left behind by a start-up file can hold the
	// output pipe open after the shell exits.
	cmd.WaitDelay = time.Second
	out := &capWriter{max: o.MaxBytes}
	cmd.Stdout = out
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("shellenv: %s: %w", shell, ctx.Err())
	}
	if out.over {
		return nil, ErrTooLarge
	}
	env, ok := parse(out.buf.Bytes(), marker)
	if !ok {
		if runErr != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrNoEnv, shell, runErr)
		}
		return nil, fmt.Errorf("%w: %s", ErrNoEnv, shell)
	}
	// The exit status is ignored once the environment was printed: a
	// failing last command in a start-up file does not spoil it.
	return env, nil
}

// capWriter keeps at most max bytes and swallows the rest, so the shell
// never blocks on a full pipe and is not killed early by a write error.
type capWriter struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); len(p) > room {
		w.over = true
		if room > 0 {
			w.buf.Write(p[:room])
		}
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}
