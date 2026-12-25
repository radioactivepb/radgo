// Package shellenv reads the environment the user's login shell would
// give, so that a GUI program finds the same commands as a terminal.
//
// A program started from the macOS Dock or Finder, or from some Linux
// launchers, inherits a minimal environment: PATH lacks Homebrew, the Go
// and Node installs, ~/.local/bin and everything else the user's shell
// start-up files add, so git, go or npm are "not found" although they work
// in a terminal. This package starts the user's shell once as a login,
// interactive shell (as a terminal would), has it print its environment,
// and caches the result for the life of the process.
//
//	// Find git where the user's terminal would find it.
//	git, err := shellenv.LookPath(ctx, "git")
//
//	// Run a tool with the user's full shell environment.
//	cmd := exec.CommandContext(ctx, git, "status")
//	cmd.Env, _ = shellenv.Environ(ctx)
//
// The shell is $SHELL, or the user's entry in /etc/passwd, or /bin/sh. It
// runs with fixed arguments (-l -i -c and a fixed command), no terminal (in
// a new session), standard input from the null device and standard error
// discarded, and it is killed with everything it started when the time
// limit (DefaultTimeout) passes. Anything the start-up files print is
// skipped: only the text between two random markers is parsed, and the
// output is cut off at DefaultMaxBytes. The command it runs is env -0, which
// GNU coreutils, BusyBox, FreeBSD and macOS provide.
//
// SessionEnviron is about something else: on Linux it returns the desktop
// session's variables (DISPLAY, WAYLAND_DISPLAY and the like) to a program
// that was started outside the session, over ssh or by a service.
//
// On Windows there is no login shell to ask: programs already inherit the
// user's environment, Load and Environ return os.Environ and LookPath is
// exec.LookPath.
//
// # Status
//
// Experimental: tested with stand-in shells only, on Linux, GitHub's
// Macs and a real Mac (Apple silicon, macOS 27). Real bash, zsh and fish start-up files are untested, on macOS
// (where this matters most) too. Shells that do not take -l -i -c (csh,
// tcsh, nushell) fail with an error and the caller keeps its own
// environment. The command run needs env -0, which older macOS releases
// may lack (unverified).
// On macOS /etc/passwd does not list ordinary users, so with $SHELL
// unset /bin/sh is used.
package shellenv

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Limits used when the matching Options field is zero.
const (
	// DefaultTimeout is how long the shell may take to start and print its
	// environment before it is killed.
	DefaultTimeout = 5 * time.Second

	// DefaultMaxBytes is the most output, in bytes, read from the shell,
	// start-up file noise included.
	DefaultMaxBytes = 1 << 20
)

var (
	// ErrTooLarge is returned when the shell prints more than MaxBytes.
	ErrTooLarge = errors.New("shellenv: shell output too large")

	// ErrNoEnv is returned when the shell exits without printing an
	// environment: it failed to start its command, does not take -l -i -c,
	// or has no env -0.
	ErrNoEnv = errors.New("shellenv: shell printed no environment")
)

// Options control Load. The zero value, or nil, means the defaults.
type Options struct {
	// Shell is the absolute path of the shell to run. Empty means $SHELL,
	// then the user's login shell from /etc/passwd, then /bin/sh.
	Shell string

	// Timeout limits how long the shell may run. Zero or negative means
	// DefaultTimeout. The context's deadline also applies.
	Timeout time.Duration

	// MaxBytes limits the shell's output, in bytes. Zero or negative means
	// DefaultMaxBytes.
	MaxBytes int
}

// Load runs the user's login shell and returns the environment it prints,
// as "key=value" strings in the form of os.Environ. It does not use or
// fill the cache that Environ keeps.
//
// The shell inherits the calling process's environment, so the result
// holds every variable the process has plus what the start-up files set
// or change.
func Load(ctx context.Context, opts *Options) ([]string, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	return load(ctx, o)
}

var cache struct {
	mu   sync.Mutex
	done bool
	env  []string
	err  error
}

// Environ returns the login shell's environment, running the shell with
// the default Options the first time and caching the result for later
// calls. Calls made while the shell runs wait for it.
//
// If the shell fails, Environ returns os.Environ together with the error,
// so a caller that only wants the best environment can ignore the error.
// A failure is cached too, so a broken shell costs its time limit once,
// not on every call; a failure caused by ctx being cancelled is not.
// Reset drops the cache.
func Environ(ctx context.Context) ([]string, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.done {
		env, err := Load(ctx, nil)
		if err != nil && ctx.Err() != nil {
			return os.Environ(), err
		}
		if err != nil {
			env = os.Environ()
		}
		cache.done, cache.env, cache.err = true, env, err
	}
	return slices.Clone(cache.env), cache.err
}

// Reset drops the environment Environ cached, so the next call runs the
// shell again: after the user changed their start-up files, for example.
func Reset() {
	cache.mu.Lock()
	cache.done, cache.env, cache.err = false, nil, nil
	cache.mu.Unlock()
}

// Getenv returns the value of key in the environment Environ returns, or
// "" if it is not set there.
func Getenv(ctx context.Context, key string) string {
	env, _ := Environ(ctx)
	return lookup(env, key)
}

// lookup returns the last value of key in env, as the os package does
// when a key repeats.
func lookup(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if k, v, ok := strings.Cut(kv, "="); ok && envKeyEqual(k, key) {
			return v
		}
	}
	return ""
}

// LookPath searches for an executable named file in the directories of
// the PATH that Environ returns, as exec.LookPath does with the process's
// own PATH. A file name that contains a path separator is not searched
// for but checked with exec.LookPath. Empty and relative PATH entries are
// skipped, so the result is always an absolute path.
//
// When nothing is found, the error is an *exec.Error that matches
// exec.ErrNotFound under errors.Is, as from exec.LookPath.
func LookPath(ctx context.Context, file string) (string, error) {
	if strings.ContainsRune(file, '/') || strings.ContainsRune(file, filepath.Separator) {
		return exec.LookPath(file)
	}
	if !loginShells {
		return exec.LookPath(file)
	}
	path := Getenv(ctx, "PATH")
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if p, err := exec.LookPath(filepath.Join(dir, file)); err == nil {
			return p, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}
