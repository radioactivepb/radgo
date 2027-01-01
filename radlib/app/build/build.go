package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Errors returned by [Builder.Run]. A failed step is reported as a
// [*StepError].
var (
	// ErrUsage reports bad command-line arguments: an unknown flag or
	// option, or an option value of the wrong type.
	ErrUsage = errors.New("build: usage")
	// ErrUnknownStep reports a step name on the command line that no
	// step has.
	ErrUnknownStep = errors.New("build: unknown step")
	// ErrCycle reports steps that depend on each other in a loop.
	ErrCycle = errors.New("build: dependency cycle")
)

// StepError is a step's failure.
type StepError struct {
	Step string // the step's name
	Err  error  // what the step returned
}

// Error returns "build: STEP: ERR".
func (e *StepError) Error() string { return "build: " + e.Step + ": " + e.Err.Error() }

// Unwrap returns Err.
func (e *StepError) Unwrap() error { return e.Err }

// Options configure [New]. The zero value and nil mean every default.
type Options struct {
	// Dir is the project root: commands run there and relative paths
	// are relative to it. Empty means the current directory.
	Dir string
	// OutDir is where steps write what they build. Relative paths are
	// relative to Dir. Empty means "dist".
	OutDir string
	// CacheDir holds cache keys and downloaded tools. Relative paths
	// are relative to Dir. Empty means ".build-cache".
	CacheDir string
	// Args are the command-line arguments, without the program name.
	// Nil means os.Args[1:].
	Args []string
	// Go is the go command. Empty means "go" from PATH.
	Go string
	// Stdout and Stderr receive step output and messages. Nil means
	// os.Stdout and os.Stderr.
	Stdout, Stderr io.Writer
	// TagPrefix is what release tags start with, before the version
	// number: [Builder.Version] only considers tags that are TagPrefix
	// followed by a digit (git describe --match 'TagPrefix[0-9]*') and
	// strips TagPrefix from the result, and [Builder.App] names its
	// releases TagPrefix + version. Empty means "v" (tags v1.2.0). Set
	// it for other schemes, such as "pad-v" for tags pad-v1.2.0 in a
	// repository with several programs. New panics if it holds a glob
	// character (*, ?, [ or \).
	TagPrefix string
}

// Builder holds the step graph and the parsed command line. Make one
// with [New], describe the steps, then call [Builder.Main] or
// [Builder.Run] once. Describe the graph from one goroutine; it must not
// change once running starts.
type Builder struct {
	dir, outDir, cacheDir, goCmd string
	stdout, stderr               io.Writer
	outMu                        sync.Mutex   // serializes writes to stdout and stderr
	active                       atomic.Int32 // steps running now
	ui                           *ui          // set while running

	// For programs run in the foreground (see foreground.go).
	fg            chan struct{} // taken by the one that runs
	fgInterrupted atomic.Bool   // one ended well after Ctrl+C
	holding       bool          // output waits; guarded by outMu, as the three below
	held          []heldText
	heldSize      int
	heldDropped   bool

	writers  map[string]string // the step that writes each file, see Step.claim
	steps    map[string]*Step
	order    []*Step // in creation order, for listing
	defaults []*Step
	opts     []*option
	optIndex map[string]*option

	// Parsed command line.
	defines map[string]string
	jobs    int
	dryRun  bool
	force   bool
	verbose bool
	list    bool
	targets []string
	argErr  error
	ran     bool

	// From git, computed once (see source.go).
	tagPrefix             string
	versionOnce, dateOnce sync.Once
	version               string
	date                  time.Time
	dateFromEnv           bool // SOURCE_DATE_EPOCH was set (date holds it if valid)

	// Windows resource files written in this run, by path, with the
	// SHA-256 of their contents (see winres_step.go).
	winresMu    sync.Mutex
	winresFiles map[string][32]byte
}

type option struct {
	name, kind, def, usage string
}

// New returns a Builder for opt (nil means all defaults) and parses its
// command line. Parse errors are kept and returned by [Builder.Run], so
// that options declared later can still be listed.
func New(opt *Options) *Builder {
	if opt == nil {
		opt = &Options{}
	}
	b := &Builder{
		dir: opt.Dir, goCmd: opt.Go, stdout: opt.Stdout, stderr: opt.Stderr,
		steps: map[string]*Step{}, optIndex: map[string]*option{}, defines: map[string]string{},
		jobs: runtime.NumCPU(), fg: make(chan struct{}, 1),
	}
	if b.dir == "" {
		b.dir = "."
	}
	if abs, err := filepath.Abs(b.dir); err == nil {
		b.dir = abs
	}
	b.outDir = b.abs(opt.OutDir, "dist")
	b.cacheDir = b.abs(opt.CacheDir, ".build-cache")
	if b.goCmd == "" {
		b.goCmd = "go"
	}
	if b.stdout == nil {
		b.stdout = os.Stdout
	}
	if b.stderr == nil {
		b.stderr = os.Stderr
	}
	args := opt.Args
	if args == nil && len(os.Args) > 1 {
		args = os.Args[1:]
	}
	b.tagPrefix = opt.TagPrefix
	if b.tagPrefix == "" {
		b.tagPrefix = "v"
	}
	if strings.ContainsAny(b.tagPrefix, "*?[\\") {
		panic(fmt.Sprintf("build: Options.TagPrefix %q holds a glob character", opt.TagPrefix))
	}
	b.parseArgs(args)
	b.declare("version", "string", "from git describe", "the version for packages and archives")
	if v, ok := b.defines["version"]; ok {
		if err := checkVersion(b.trimTagPrefix(v)); err != nil {
			b.usageErr("-Dversion: %v", err)
		}
	}
	// SOURCE_DATE_EPOCH is read here rather than when SourceDate is
	// first called, so that a malformed value fails Run whichever steps
	// use the date and whenever they ask for it.
	if v := os.Getenv("SOURCE_DATE_EPOCH"); v != "" {
		b.dateFromEnv = true
		if sec, err := strconv.ParseInt(v, 10, 64); err != nil {
			b.usageErr("SOURCE_DATE_EPOCH is not a number of seconds: %q", v)
		} else {
			b.date = time.Unix(sec, 0).UTC()
		}
	}
	return b
}

func (b *Builder) abs(p, def string) string {
	if p == "" {
		p = def
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(b.dir, p)
}

// Dir returns the absolute project root.
func (b *Builder) Dir() string { return b.dir }

// OutDir returns the absolute output directory.
func (b *Builder) OutDir() string { return b.outDir }

// CacheDir returns the absolute cache directory.
func (b *Builder) CacheDir() string { return b.cacheDir }

// DryRun reports whether -n was given.
func (b *Builder) DryRun() bool { return b.dryRun }

// Verbose reports whether -v was given.
func (b *Builder) Verbose() bool { return b.verbose }

func (b *Builder) usageErr(format string, args ...any) {
	if b.argErr == nil {
		b.argErr = fmt.Errorf("%w: "+format, append([]any{ErrUsage}, args...)...)
	}
}

func (b *Builder) parseArgs(args []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			b.targets = append(b.targets, args[i+1:]...)
			return
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			b.targets = append(b.targets, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		// value returns the flag's value: after '=', glued on (-j4,
		// -Dx=y), or the next argument.
		value := func(flag string) (string, bool) {
			rest := strings.TrimPrefix(name, flag)
			if rest != "" {
				return strings.TrimPrefix(rest, "="), true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			b.usageErr("flag -%s needs a value", flag)
			return "", false
		}
		switch {
		case name == "n" || name == "dry-run":
			b.dryRun = true
		case name == "f" || name == "force":
			b.force = true
		case name == "v" || name == "verbose":
			b.verbose = true
		case name == "l" || name == "list" || name == "h" || name == "help":
			b.list = true
		case strings.HasPrefix(name, "D"):
			v, ok := value("D")
			if !ok {
				continue
			}
			k, val, found := strings.Cut(v, "=")
			if !found {
				val = "true"
			}
			if k == "" {
				b.usageErr("empty option name in %q", a)
				continue
			}
			b.defines[k] = val
		case strings.HasPrefix(name, "j"):
			v, ok := value("j")
			if !ok {
				continue
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				b.usageErr("-j wants a positive number, not %q", v)
				continue
			}
			b.jobs = n
		default:
			b.usageErr("unknown flag %s", a)
		}
	}
}

func (b *Builder) declare(name, kind, def, usage string) (string, bool) {
	if !validName(name) {
		panic(fmt.Sprintf("build: invalid option name %q", name))
	}
	if _, dup := b.optIndex[name]; dup {
		if name == "version" {
			panic("build: the version option is built in; use Builder.Version")
		}
		panic(fmt.Sprintf("build: option %q declared twice", name))
	}
	o := &option{name: name, kind: kind, def: def, usage: usage}
	b.opts = append(b.opts, o)
	b.optIndex[name] = o
	v, ok := b.defines[name]
	return v, ok
}

// String declares a string option and returns its value: the
// -Dname=value given on the command line, or def. It panics if name is
// not made of letters, digits and "-_./:", or was declared before
// ("version" is always declared: see [Builder.Version]).
func (b *Builder) String(name, def, usage string) string {
	if v, ok := b.declare(name, "string", def, usage); ok {
		return v
	}
	return def
}

// Bool declares a boolean option and returns its value. -Dname alone
// means true; values are parsed with strconv.ParseBool. A malformed
// value returns def and makes [Builder.Run] fail with [ErrUsage]. It
// panics like [Builder.String].
func (b *Builder) Bool(name string, def bool, usage string) bool {
	v, ok := b.declare(name, "bool", strconv.FormatBool(def), usage)
	if !ok {
		return def
	}
	x, err := strconv.ParseBool(v)
	if err != nil {
		b.usageErr("option %s wants true or false, not %q", name, v)
		return def
	}
	return x
}

// Int declares an integer option and returns its value. A malformed
// value returns def and makes [Builder.Run] fail with [ErrUsage]. It
// panics like [Builder.String].
func (b *Builder) Int(name string, def int, usage string) int {
	v, ok := b.declare(name, "int", strconv.Itoa(def), usage)
	if !ok {
		return def
	}
	x, err := strconv.Atoi(v)
	if err != nil {
		b.usageErr("option %s wants a whole number, not %q", name, v)
		return def
	}
	return x
}

// Default sets the steps run when the command line names none,
// replacing those of an earlier call (including the defaults
// [Builder.App] sets); Default() with no steps clears them. Without
// defaults, running with no step names lists the steps.
func (b *Builder) Default(steps ...*Step) {
	defaults := make([]*Step, 0, len(steps))
	for _, t := range steps {
		defaults = append(defaults, b.own(t))
	}
	b.defaults = defaults
}

// Main runs the build from the command line and exits: with status 0
// on success, 1 if a step failed, 2 for a usage error. If the failure is
// that of a program run in the foreground ([Run.Foreground]), the status
// is that program's. Interrupting the program (Ctrl+C) cancels the
// steps' context.
func (b *Builder) Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := b.Run(ctx)
	stop()
	if err == nil {
		os.Exit(0)
	}
	b.printf(b.stderr, "%v\n", err)
	if errors.Is(err, ErrUsage) || errors.Is(err, ErrUnknownStep) {
		b.printf(b.stderr, "run with -l to list steps and options\n")
		os.Exit(2)
	}
	var x *exitError
	if errors.As(err, &x) {
		os.Exit(x.code)
	}
	os.Exit(1)
}

// Run runs the steps named on the command line (or the defaults) and
// everything they depend on, and returns when all have finished. It
// returns an error wrapping [ErrUsage], [ErrUnknownStep] or [ErrCycle]
// before running anything, the [*StepError] of each step to run that
// cannot (an archive or AppImage step whose version is not valid in a
// file name, see [Builder.Version]) also before running anything, ctx's error if ctx is cancelled first, and
// otherwise the failed steps' [*StepError] values, joined with
// errors.Join. With -l it prints the listing and runs nothing. Run may
// be called once.
func (b *Builder) Run(ctx context.Context) error {
	if b.ran {
		return errors.New("build: Run called twice")
	}
	b.ran = true
	if b.argErr != nil {
		return b.argErr
	}
	var unknown []string
	for k := range b.defines {
		if b.optIndex[k] == nil {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("%w: unknown option %s", ErrUsage, strings.Join(unknown, ", "))
	}
	if b.list || (len(b.targets) == 0 && len(b.defaults) == 0) {
		b.printList()
		return nil
	}
	roots := b.defaults
	if len(b.targets) > 0 {
		roots = nil
		for _, name := range b.targets {
			s := b.steps[name]
			if s == nil {
				return fmt.Errorf("%w %q", ErrUnknownStep, name)
			}
			roots = append(roots, s)
		}
	}
	plan, err := topo(roots)
	if err != nil {
		return err
	}
	var bad []error
	for _, s := range plan {
		if s.invalid != nil {
			bad = append(bad, &StepError{Step: s.name, Err: s.invalid})
		}
	}
	if len(bad) > 0 {
		return errors.Join(bad...)
	}
	return b.execute(ctx, plan)
}

// printList writes the steps, options and flags.
func (b *Builder) printList() {
	var sb strings.Builder
	sb.WriteString("usage: go run build.go [flags] [step...]\n\nSteps:\n")
	width := 0
	for _, s := range b.order {
		width = max(width, len(s.name))
	}
	isDefault := map[*Step]bool{}
	for _, s := range b.defaults {
		isDefault[s] = true
	}
	for _, s := range b.order {
		desc := s.desc
		if isDefault[s] {
			desc += " (default)"
		}
		fmt.Fprintf(&sb, "  %-*s  %s\n", width, s.name, strings.TrimSpace(desc))
	}
	if len(b.opts) > 0 {
		sb.WriteString("\nOptions (-Dname=value):\n")
		width = 0
		for _, o := range b.opts {
			width = max(width, len(o.name)+len(o.kind)+1)
		}
		for _, o := range b.opts {
			fmt.Fprintf(&sb, "  %-*s  %s (default %q)\n", width, o.name+"="+o.kind, o.usage, o.def)
		}
	}
	sb.WriteString(`
Flags:
  -Dname=value  set an option
  -j N          run at most N steps at once
  -n            dry run: print what would run
  -f            ignore the cache
  -v            stream every step's output, print each command
  -l            list steps and options
`)
	b.printf(b.stdout, "%s", sb.String())
}

func (b *Builder) printf(w io.Writer, format string, args ...any) {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	b.write(w, fmt.Appendf(nil, format, args...))
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '/' || r == ':') {
			return false
		}
	}
	return true
}
