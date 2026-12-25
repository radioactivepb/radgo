package elevate

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

// hooks are what Serve and IsElevated read from the system, so tests
// can run Serve over pipes without administrator rights.
type hooks struct {
	getenv   func(string) string
	args     func() []string
	elevated func() bool
	// prepare reads the caller, resets the environment (SR0 B2), and
	// sets the working folder and umask.
	prepare func() (Caller, error)
	// split takes the channel's name from the helper's arguments (the
	// pipe and its owner on Windows, checked before anything opens it: SR0 I3) and
	// returns the arguments meant for Server.CheckArgs.
	split func(args []string) (name string, extra []string, err error)
	// channel opens the channel named by split and points stdout at
	// stderr on Unix. On Windows it also fills c.SID.
	channel func(name string, c *Caller) (io.Reader, io.Writer, error)
	exit    func(int)
	euid    func() int
}

var sys = hooks{
	getenv:   os.Getenv,
	args:     func() []string { return os.Args },
	elevated: isElevated,
	prepare:  prepare,
	split:    splitArgs,
	channel:  channel,
	exit:     os.Exit,
	euid:     os.Geteuid,
}

// Serve runs the helper. Call it first in main when IsHelper(os.Args)
// says so, before flags, settings, logging or crash setup (SR0 I4); then
// exit. In order it: refuses a set GODEBUG (ErrUnsafeEnv), clears the
// environment and sets a fixed one, checks the arguments after HelperArg
// with s.CheckArgs (none allowed when nil), checks IsElevated
// (ErrNotElevated), sets the working folder to /, the umask to 022 and
// the resource limits (Linux and macOS; see the package doc),
// opens the channel (stdin and stdout on Linux and macOS, then points stdout at
// stderr, so a stray print cannot corrupt it; on Windows the pipe named
// after HelperArg, which must have exactly the form Start makes and belong
// to the user named with it), and answers calls until the caller closes the channel or exits, IdleTimeout passes, or ctx
// ends. It returns nil on a clean end.
//
// When the caller goes away while a handler runs, Serve cancels the
// handler's ctx and exits the process with status 2 if the handler has
// not returned 5 s later. Serve writes no files and no logs. On macOS it
// first starts the program again in place (see the package doc).
func Serve(ctx context.Context, s *Server) error {
	// GODEBUG was read by the runtime before main and cannot be undone
	// (SR0 B2). The program's own //go:debug lines are not in it.
	if sys.getenv("GODEBUG") != "" {
		return ErrUnsafeEnv
	}
	if s == nil || len(s.Commands) == 0 {
		return errors.New("elevate: Serve needs a Server with commands")
	}
	args := sys.args()
	if !IsHelper(args) {
		return errors.New("elevate: Serve called without HelperArg")
	}
	name, extra, err := sys.split(args)
	if err != nil {
		return err
	}
	caller, err := sys.prepare()
	if err != nil {
		return err
	}
	if len(extra) > 0 || s.CheckArgs != nil {
		if s.CheckArgs == nil {
			return errors.New("elevate: the helper takes no arguments (Server.CheckArgs is nil)")
		}
		if err := checkArgs(extra); err != nil {
			return err
		}
		if err := s.CheckArgs(extra); err != nil {
			return err
		}
	}
	if !sys.elevated() {
		return ErrNotElevated
	}
	r, w, err := sys.channel(name, &caller)
	if err != nil {
		return err
	}
	return s.serve(ctx, r, w, caller, sys.exit)
}

// fixedEnv applies a fixed environment after os.Clearenv.
func fixedEnv(kv ...string) {
	for _, e := range kv {
		k, v, _ := strings.Cut(e, "=")
		os.Setenv(k, v)
	}
}
