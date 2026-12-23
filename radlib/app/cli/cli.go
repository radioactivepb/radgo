package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

// Command is one command of a tree.
type Command struct {
	// Name is how the command is called. For the root it is used only
	// when Options.Name is empty and no program name is known.
	Name string
	// Aliases are other names for the command.
	Aliases []string
	// Usage follows the command path in the usage line, such as
	// "[flags] <file>...". Empty means one made from the flags and
	// subcommands.
	Usage string
	// Short is one line for command lists.
	Short string
	// Long is shown in the command's help. Paragraphs are separated by a
	// blank line and wrapped; lines that start with a space or tab are
	// printed as they are.
	Long string
	// Flags are the command's flags; nil means none.
	Flags *flag.FlagSet
	// Global flags are valid on this command and every command below it.
	Global *flag.FlagSet
	// Commands are the subcommands.
	Commands []*Command
	// Args checks the positional arguments; nil accepts any. See
	// [NoArgs], [ExactArgs] and [RangeArgs].
	Args func(args []string) error
	// Exec runs the command with its positional arguments. A command
	// without Exec needs a subcommand.
	Exec func(ctx context.Context, args []string) error
	// Complete returns candidates for the positional argument being
	// typed, given the positional arguments before it and the prefix
	// typed so far. nil offers file names. It must not have side effects:
	// the shell calls it on every Tab.
	Complete func(ctx context.Context, args []string, prefix string) ([]Completion, Directive)
	// Hidden leaves the command out of help and suggestions.
	Hidden bool
}

// Syntax is how flags are read from the arguments.
type Syntax int

const (
	// GNU syntax allows flags among positional arguments and grouped
	// short flags: -abc is -a -b -c and -ofile is -o=file.
	GNU Syntax = iota
	// GoFlag syntax is exactly flag.Parse's rules: flags end at the first
	// positional argument.
	GoFlag
)

// Options configure [Run], [Main] and [Help]. A nil *Options means the
// zero value.
type Options struct {
	// Name is the program name; "" means the base name of os.Args[0]
	// without ".exe".
	Name string
	// Version, when not empty, adds a --version flag to the root command
	// that prints "<name> <Version>".
	Version string
	// Syntax is the flag syntax; the zero value is GNU.
	Syntax Syntax
	// EnvPrefix turns on environment fallbacks: "MYAPP" reads
	// --output-dir from MYAPP_OUTPUT_DIR. "" means none.
	EnvPrefix string
	// Stdout and Stderr receive help and usage errors; nil means
	// os.Stdout and os.Stderr.
	Stdout, Stderr io.Writer
	// Getenv reads environment variables; nil means os.Getenv.
	Getenv func(string) string
}

// UsageError is a mistake in the command line: a bad flag, an unknown
// command or a wrong number of arguments. Run has already printed it.
type UsageError struct {
	// Path is the names of the command being parsed, from the program
	// name down.
	Path []string
	// Err is what was wrong.
	Err error
}

// Error gives the command path and the error. Controls in the text
// (from an argument the error quotes) are escaped,
// so printing it cannot drive the terminal. Unwrap gives the raw error.
func (e *UsageError) Error() string {
	return strings.Join(e.Path, " ") + ": " + escapeControls(e.Err.Error())
}

// Unwrap returns e.Err.
func (e *UsageError) Unwrap() error { return e.Err }

// NoArgs accepts no positional arguments.
func NoArgs(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	return nil
}

// ExactArgs accepts exactly n positional arguments.
func ExactArgs(n int) func([]string) error {
	return RangeArgs(n, n)
}

// RangeArgs accepts min to max positional arguments; max < 0 means no
// upper limit.
func RangeArgs(min, max int) func([]string) error {
	return func(args []string) error {
		switch {
		case len(args) < min:
			return fmt.Errorf("needs %s, got %d", count(min, max), len(args))
		case max >= 0 && len(args) > max:
			return fmt.Errorf("takes %s, got %d", count(min, max), len(args))
		}
		return nil
	}
}

func count(min, max int) string {
	plural := func(n int) string {
		if n == 1 {
			return "1 argument"
		}
		return fmt.Sprintf("%d arguments", n)
	}
	switch {
	case min == max:
		return plural(min)
	case max < 0:
		return "at least " + plural(min)
	}
	return fmt.Sprintf("%d to %s", min, plural(max))
}

// opts is Options with the defaults filled in.
type opts struct {
	Options
	name string
}

func fill(o *Options, root *Command) *opts {
	var r opts
	if o != nil {
		r.Options = *o
	}
	if r.Stdout == nil {
		r.Stdout = os.Stdout
	}
	if r.Stderr == nil {
		r.Stderr = os.Stderr
	}
	if r.Getenv == nil {
		r.Getenv = os.Getenv
	}
	r.name = r.Name
	if r.name == "" && len(os.Args) > 0 && os.Args[0] != "" {
		r.name = filepath.Base(os.Args[0])
		if ext := filepath.Ext(r.name); strings.EqualFold(ext, ".exe") {
			r.name = r.name[:len(r.name)-len(ext)]
		}
	}
	if r.name == "" && root != nil {
		r.name = root.Name
	}
	// os.Args[0] is the caller's to choose: it must not drive the
	// terminal from help and error messages.
	r.name = escapeControls(r.name)
	return &r
}

// Run runs the command of root's tree that args name. args do not
// include the program name. When args[0] is "__complete" it answers a
// completion script instead (see [Script]). It returns Exec's error, [flag.ErrHelp]
// after printing help, or a [*UsageError] after printing it. See the
// package doc for what Run changes in the flag sets.
func Run(ctx context.Context, root *Command, args []string, opt *Options) error {
	o := fill(opt, root)
	if len(args) > 0 && (args[0] == "__complete" || args[0] == "__completew") && find(root, args[0]) == nil {
		completeProto(ctx, root, args[1:], o, args[0] == "__completew")
		return nil
	}
	r, err := resolve(root, args, o)
	if err != nil {
		return err
	}
	return r.cmd.Exec(context.WithValue(ctx, runKey{}, o), r.args)
}

// runKey is the context key under which Run passes its options to Exec,
// for CompletionCommand.
type runKey struct{}

// Main runs [Run] on os.Args[1:] with a context that SIGINT cancels, and
// exits: 0 on success or help, 1 for an error from Exec (printed as
// "<name>: <error>" to Stderr), 2 for a usage error, 130 on interrupt.
func Main(root *Command, opt *Options) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// After the first Ctrl+C, a second one stops the program the
	// default way, even if Exec does not watch ctx.
	context.AfterFunc(ctx, stop)
	code := run(ctx, root, os.Args[1:], opt)
	stop()
	os.Exit(code)
}

// run is Main without the exit.
func run(ctx context.Context, root *Command, args []string, opt *Options) int {
	err := Run(ctx, root, args, opt)
	var ue *UsageError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &ue):
		return 2
	case ctx.Err() != nil:
		return 130
	}
	o := fill(opt, root)
	// Escaped line by line: a multi-line error keeps its lines, indented
	// so that text from an argument cannot pass for a line of its own.
	lines := strings.Split(err.Error(), "\n")
	for i := range lines {
		lines[i] = escapeControls(lines[i])
	}
	fmt.Fprintf(o.Stderr, "%s: %s\n", o.name, strings.Join(lines, "\n  "))
	return 1
}
