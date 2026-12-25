package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

// app is a small tree for the tests. Its values are reported by state.
type app struct {
	verbose, all bool
	output       string
	n            int
	color        string
	ran          string
	args         []string
	root         *Command
}

func newApp() *app {
	a := &app{}
	global := flag.NewFlagSet("", flag.ContinueOnError)
	global.BoolVar(&a.verbose, "v", false, "print more")
	global.BoolVar(&a.verbose, "verbose", false, "print more")
	global.StringVar(&a.color, "color", "auto", "when to use `mode` colour")

	open := flag.NewFlagSet("", flag.ContinueOnError)
	open.BoolVar(&a.all, "a", false, "open all")
	open.StringVar(&a.output, "o", "", "write to `file`")
	open.StringVar(&a.output, "output", "", "write to `file`")
	open.IntVar(&a.n, "n", 0, "open n files")

	exec := func(name string) func(context.Context, []string) error {
		return func(_ context.Context, args []string) error {
			a.ran, a.args = name, args
			return nil
		}
	}
	a.root = &Command{
		Name:   "demo",
		Long:   "Demo shows how cli works. It has a few commands.",
		Global: global,
		Commands: []*Command{
			{Name: "open", Aliases: []string{"o"}, Short: "Open files", Usage: "[flags] <file>...",
				Flags: open, Args: RangeArgs(1, -1), Exec: exec("open")},
			{Name: "remote", Short: "Manage remotes", Commands: []*Command{
				{Name: "add", Short: "Add a remote", Args: ExactArgs(2), Exec: exec("remote add")},
				{Name: "remove", Short: "Remove a remote", Args: ExactArgs(1), Exec: exec("remote remove")},
			}},
			{Name: "secret", Hidden: true, Exec: exec("secret")},
			{Name: "version", Short: "Print the version", Args: NoArgs, Exec: exec("version")},
		},
	}
	return a
}

func runApp(t *testing.T, a *app, args []string, o *Options) (stdout, stderr string, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	if o == nil {
		o = &Options{}
	}
	o.Name, o.Stdout, o.Stderr = "demo", &out, &errb
	if o.Getenv == nil {
		o.Getenv = func(string) string { return "" }
	}
	err = Run(context.Background(), a.root, args, o)
	return out.String(), errb.String(), err
}

func TestRun(t *testing.T) {
	tests := []struct {
		args    string
		ran     string
		pos     []string
		verbose bool
		all     bool
		output  string
		n       int
		color   string
		usage   bool
	}{
		{args: "open f", ran: "open", pos: []string{"f"}, color: "auto"},
		{args: "o f", ran: "open", pos: []string{"f"}, color: "auto"},
		{args: "open -a -o x f", ran: "open", pos: []string{"f"}, all: true, output: "x", color: "auto"},
		{args: "open -ao x f", ran: "open", pos: []string{"f"}, all: true, output: "x", color: "auto"},
		{args: "open -aox f", ran: "open", pos: []string{"f"}, all: true, output: "x", color: "auto"},
		{args: "open -va f", ran: "open", pos: []string{"f"}, all: true, verbose: true, color: "auto"},
		{args: "open -n3 f", ran: "open", pos: []string{"f"}, n: 3, color: "auto"},
		// As in getopt, '=' inside an attached value is part of it, and
		// right after the letter it is flag's separator.
		{args: "open -okey=v f", ran: "open", pos: []string{"f"}, output: "key=v", color: "auto"},
		{args: "open -aokey=v f", ran: "open", pos: []string{"f"}, all: true, output: "key=v", color: "auto"},
		{args: "open -o=x f", ran: "open", pos: []string{"f"}, output: "x", color: "auto"},
		{args: "open -a=true f", ran: "open", pos: []string{"f"}, all: true, color: "auto"},
		{args: "open -ao=x f", usage: true},
		{args: "open -va=true f", usage: true},
		{args: "open f -a g --output=y", ran: "open", pos: []string{"f", "g"}, all: true, output: "y", color: "auto"},
		{args: "open f -- -a", ran: "open", pos: []string{"f", "-a"}, color: "auto"},
		{args: "open -o -- f", ran: "open", pos: []string{"f"}, output: "--", color: "auto"},
		{args: "open -o -a f", ran: "open", pos: []string{"f"}, output: "-a", color: "auto"},
		{args: "open - f", ran: "open", pos: []string{"-", "f"}, color: "auto"},
		{args: "-v open f", ran: "open", pos: []string{"f"}, verbose: true, color: "auto"},
		{args: "--verbose --color never open f", ran: "open", pos: []string{"f"}, verbose: true, color: "never"},
		{args: "open --color=always f", ran: "open", pos: []string{"f"}, color: "always"},
		{args: "remote add -v a b", ran: "remote add", pos: []string{"a", "b"}, verbose: true, color: "auto"},
		{args: "secret", ran: "secret", pos: []string{}, color: "auto"},
		{args: "open", usage: true},
		{args: "open -x f", usage: true},
		{args: "open -ax f", usage: true},
		{args: "remote", usage: true},
		{args: "remote ad a b", usage: true},
		{args: "version x", usage: true},
		{args: "nope", usage: true},
		{args: "open -n x f", usage: true},
	}
	for _, tt := range tests {
		a := newApp()
		_, stderr, err := runApp(t, a, strings.Fields(tt.args), nil)
		if tt.usage {
			var ue *UsageError
			if !errors.As(err, &ue) {
				t.Errorf("%q: err = %v, want a UsageError", tt.args, err)
			} else if !strings.Contains(stderr, "--help' for usage") {
				t.Errorf("%q: stderr = %q", tt.args, stderr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v (stderr %q)", tt.args, err, stderr)
			continue
		}
		got := []any{a.ran, a.args, a.verbose, a.all, a.output, a.n, a.color}
		want := []any{tt.ran, tt.pos, tt.verbose, tt.all, tt.output, tt.n, tt.color}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, want %v", tt.args, got, want)
		}
	}
}

func TestGoFlagSyntax(t *testing.T) {
	a := newApp()
	_, _, err := runApp(t, a, strings.Fields("open f -a"), &Options{Syntax: GoFlag})
	if err != nil || a.all || !reflect.DeepEqual(a.args, []string{"f", "-a"}) {
		t.Errorf("GoFlag: err %v, all %v, args %q", err, a.all, a.args)
	}
	a = newApp()
	if _, _, err := runApp(t, a, strings.Fields("open -ao x f"), &Options{Syntax: GoFlag}); err == nil {
		t.Error("GoFlag: grouped flags accepted")
	}
}

func TestUnknownSuggest(t *testing.T) {
	a := newApp()
	_, stderr, _ := runApp(t, a, []string{"opne"}, nil)
	if !strings.Contains(stderr, `unknown command "opne"; did you mean open?`) {
		t.Errorf("stderr = %q", stderr)
	}
	_, stderr, _ = runApp(t, a, []string{"secrte"}, nil)
	if strings.Contains(stderr, "did you mean") {
		t.Errorf("hidden command suggested: %q", stderr)
	}
}

func TestEnv(t *testing.T) {
	env := map[string]string{"DEMO_VERBOSE": "true", "DEMO_OUTPUT": "envout", "DEMO_COLOR": "never", "DEMO_V": "false"}
	getenv := func(k string) string { return env[k] }

	a := newApp()
	_, _, err := runApp(t, a, strings.Fields("open f"), &Options{EnvPrefix: "DEMO", Getenv: getenv})
	if err != nil || !a.verbose || a.output != "envout" || a.color != "never" {
		t.Errorf("env: err %v verbose %v output %q color %q", err, a.verbose, a.output, a.color)
	}
	// The command line wins, also for a global set before the command.
	a = newApp()
	_, _, err = runApp(t, a, strings.Fields("--color always open -o cli f"), &Options{EnvPrefix: "DEMO", Getenv: getenv})
	if err != nil || a.output != "cli" || a.color != "always" {
		t.Errorf("env precedence: err %v output %q color %q", err, a.output, a.color)
	}
	// A bad value is a usage error naming the variable.
	env["DEMO_N"] = "many"
	a = newApp()
	_, stderr, err := runApp(t, a, strings.Fields("open f"), &Options{EnvPrefix: "DEMO", Getenv: getenv})
	var ue *UsageError
	if !errors.As(err, &ue) || !strings.Contains(stderr, "DEMO_N") {
		t.Errorf("bad env: err %v stderr %q", err, stderr)
	}
}

func TestHelpAndVersion(t *testing.T) {
	for _, args := range []string{"-h", "--help", "help", "open --help", "help open", "remote add -h", "help remote add"} {
		a := newApp()
		out, _, err := runApp(t, a, strings.Fields(args), nil)
		if !errors.Is(err, flag.ErrHelp) || !strings.HasPrefix(out, "Usage:") {
			t.Errorf("%q: err %v out %q", args, err, out)
		}
		if a.ran != "" {
			t.Errorf("%q ran %s", args, a.ran)
		}
	}
	a := newApp()
	out, _, err := runApp(t, a, []string{"--version"}, &Options{Version: "1.2.3"})
	if !errors.Is(err, flag.ErrHelp) || out != "demo 1.2.3\n" {
		t.Errorf("--version: err %v out %q", err, out)
	}
	// The version command is still a command.
	a = newApp()
	if _, _, err := runApp(t, a, []string{"version"}, &Options{Version: "1.2.3"}); err != nil || a.ran != "version" {
		t.Errorf("version command: err %v ran %q", err, a.ran)
	}
}

const rootHelp = `Usage:
  demo [flags] <command>

Demo shows how cli works. It has a few commands.

Commands:
  open, o  Open files
  remote   Manage remotes
  version  Print the version

Flags:
      --color mode  when to use mode colour (default "auto") (env DEMO_COLOR)
  -v, --verbose     print more (env DEMO_VERBOSE)
  -h, --help        show this help
      --version     print the version and exit

Run 'demo <command> --help' for more about a command.
`

const openHelp = `Usage:
  demo open [flags] <file>...

Aliases: open, o

Open files

Flags:
  -a                 open all (env DEMO_A)
  -n int             open n files (env DEMO_N)
  -o, --output file  write to file (env DEMO_OUTPUT)
  -h, --help         show this help

Global flags:
      --color mode  when to use mode colour (default "auto") (env DEMO_COLOR)
  -v, --verbose     print more (env DEMO_VERBOSE)
`

func TestHelpText(t *testing.T) {
	o := &Options{Version: "1", EnvPrefix: "DEMO"}
	a := newApp()
	out, _, _ := runApp(t, a, []string{"--help"}, o)
	if out != rootHelp {
		t.Errorf("root help:\n%s\nwant:\n%s", out, rootHelp)
	}
	a = newApp()
	out, _, _ = runApp(t, a, []string{"open", "--help"}, o)
	if out != openHelp {
		t.Errorf("open help:\n%s\nwant:\n%s", out, openHelp)
	}
	// Help before any Run gives the same flags.
	var b bytes.Buffer
	if err := Help(&b, newApp().root, &Options{Name: "demo", Version: "1", EnvPrefix: "DEMO"}); err != nil || b.String() != rootHelp {
		t.Errorf("Help:\n%s", b.String())
	}
}

func TestHelpWraps(t *testing.T) {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.String("a-very-long-flag-name-that-is-long", "", strings.Repeat("word ", 30))
	var b bytes.Buffer
	Help(&b, &Command{Long: strings.Repeat("long text ", 20) + "\n\n  kept   as is\n", Flags: fs, Exec: func(context.Context, []string) error { return nil }}, &Options{Name: "x"})
	for _, l := range strings.Split(b.String(), "\n") {
		if len(l) > 80 {
			t.Errorf("line over 80: %q", l)
		}
	}
	if !strings.Contains(b.String(), "\n  kept   as is\n") {
		t.Errorf("indented line changed:\n%s", b.String())
	}
}

func TestMainCodes(t *testing.T) {
	boom := errors.New("boom")
	root := &Command{Exec: func(ctx context.Context, args []string) error {
		if len(args) > 0 && args[0] == "fail" {
			return boom
		}
		if len(args) > 0 && args[0] == "wait" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}
	var errb bytes.Buffer
	o := &Options{Name: "x", Stdout: io.Discard, Stderr: &errb}
	ctx := context.Background()
	for _, tt := range []struct {
		args string
		code int
	}{{"", 0}, {"-h", 0}, {"fail", 1}, {"-nope", 2}} {
		if got := run(ctx, root, strings.Fields(tt.args), o); got != tt.code {
			t.Errorf("%q: exit %d, want %d", tt.args, got, tt.code)
		}
	}
	if !strings.Contains(errb.String(), "x: boom\n") {
		t.Errorf("stderr %q", errb.String())
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if got := run(cctx, root, []string{"wait"}, o); got != 130 {
		t.Errorf("interrupted: exit %d, want 130", got)
	}
}

func TestSplit(t *testing.T) {
	tests := []struct {
		in   string
		want []string
		err  error
	}{
		{"", nil, nil},
		{"  a  b\tc\n", []string{"a", "b", "c"}, nil},
		{`'a b' "c d" e\ f`, []string{"a b", "c d", "e f"}, nil},
		{`"a\"b\$c\n"`, []string{`a"b$c\n`}, nil},
		{`'a\b'`, []string{`a\b`}, nil},
		{`"" ''`, []string{"", ""}, nil},
		{`a"b"'c'd`, []string{"abcd"}, nil},
		{"a \\\nb", []string{"a", "b"}, nil},
		{"$(rm -rf ~) `x` *", []string{"$(rm", "-rf", "~)", "`x`", "*"}, nil},
		{"a #comment\nb", []string{"a", "b"}, nil},
		{"a#b", []string{"a#b"}, nil},
		{`"open`, nil, ErrUnterminated},
		{`'open`, nil, ErrUnterminated},
		{`open\`, nil, ErrUnterminated},
		{strings.Repeat("a ", MaxWords+1), nil, ErrTooManyWords},
		{strings.Repeat("a", MaxLine+1), nil, ErrTooLong},
	}
	for _, tt := range tests {
		got, err := Split(tt.in)
		if err != tt.err || !reflect.DeepEqual(got, tt.want) {
			name := tt.in
			if len(name) > 40 {
				name = name[:40]
			}
			t.Errorf("Split(%q) = %q, %v; want %q, %v", name, got, err, tt.want, tt.err)
		}
	}
}

// quote writes words so that Split reads them back.
func quote(words []string) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("'" + strings.ReplaceAll(w, "'", `'\''`) + "'")
	}
	return b.String()
}

func FuzzSplit(f *testing.F) {
	for _, s := range []string{`a 'b c' "d\"e"`, "x\\\ny", "#c", `"`, `a\`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		w, err := Split(s)
		if err != nil {
			return
		}
		back, err := Split(quote(w))
		if err != nil || !reflect.DeepEqual(back, w) && len(w) > 0 {
			t.Fatalf("Split(quote(%q)) = %q, %v", w, back, err)
		}
	})
}

// diffSet builds the same flag set for both sides of the differential
// test.
func diffSet(vals *[]string) *flag.FlagSet {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, n := range []string{"a", "b", "verbose"} {
		fs.Bool(n, false, "")
	}
	for _, n := range []string{"o", "name"} {
		fs.String(n, "", "")
	}
	fs.Int("n", 0, "")
	fs.Func("f", "", func(s string) error {
		*vals = append(*vals, s)
		if s == "bad" {
			return errors.New("bad")
		}
		return nil
	})
	return fs
}

func snapshot(fs *flag.FlagSet, funcVals []string) string {
	var b strings.Builder
	fs.VisitAll(func(f *flag.Flag) { fmt.Fprintf(&b, "%s=%s;", f.Name, f.Value) })
	b.WriteString("|")
	fs.Visit(func(f *flag.Flag) { fmt.Fprintf(&b, "%s;", f.Name) })
	fmt.Fprintf(&b, "|%q", funcVals)
	return b.String()
}

var diffTokens = []string{"-a", "-b", "--verbose", "-verbose=false", "-o", "--o=x", "-name", "--name",
	"-n", "-n=5", "7", "x", "y", "-", "--", "-f", "bad", "-f=ok", "-zz", "-h", "--=", "---a", "-a=true", "-b=maybe", ""}

func FuzzDifferential(f *testing.F) {
	f.Add([]byte{0, 4, 10, 11, 1})
	f.Add([]byte{14, 4, 13, 2, 11})
	f.Add([]byte{15, 16, 10})
	f.Fuzz(func(t *testing.T, sel []byte) {
		if len(sel) > 12 {
			sel = sel[:12]
		}
		args := make([]string, len(sel))
		for i, c := range sel {
			args[i] = diffTokens[int(c)%len(diffTokens)]
		}
		var fv1, fv2 []string
		fs1 := diffSet(&fv1)
		err1 := fs1.Parse(args)
		want := snapshot(fs1, fv1)
		rest1 := fs1.Args()

		for _, syn := range []Syntax{GoFlag, GNU} {
			if syn == GNU {
				// GNU equals flag when no flag-like token follows the
				// first positional argument (no grouping is possible
				// with this vocabulary: -zz has no letters defined).
				for _, a := range rest1 {
					if len(a) > 1 && a[0] == '-' {
						return
					}
				}
			}
			fv2 = nil
			fs2 := diffSet(&fv2)
			var rest2 []string
			root := &Command{Flags: fs2, Exec: func(_ context.Context, a []string) error { rest2 = a; return nil }}
			err2 := Run(context.Background(), root, args, &Options{Name: "x", Syntax: syn, Stdout: io.Discard, Stderr: io.Discard})
			if (err1 == nil) != (err2 == nil) {
				t.Fatalf("%v %q: flag err %v, cli err %v", syn, args, err1, err2)
			}
			if got := snapshot(fs2, fv2); got != want {
				t.Fatalf("%v %q: values\n cli  %s\n flag %s", syn, args, got, want)
			}
			if err1 == nil && !reflect.DeepEqual(rest2, append([]string{}, rest1...)) {
				t.Fatalf("%v %q: args cli %q flag %q", syn, args, rest2, rest1)
			}
		}
	})
}

type level struct{ s string }

func (l *level) UnmarshalText(b []byte) error { l.s = string(b); return nil }
func (l *level) MarshalText() ([]byte, error) { return []byte(l.s), nil }

func TestValueIdentity(t *testing.T) {
	var lvl level
	global := flag.NewFlagSet("", flag.ContinueOnError)
	global.TextVar(&lvl, "l", &level{"warn"}, "log level")
	global.TextVar(&lvl, "level", &level{"warn"}, "log level")
	sub := flag.NewFlagSet("", flag.ContinueOnError)
	var inc, exc []string
	add := func(name string, to *[]string) {
		sub.Func(name, "add a pattern", func(s string) error { *to = append(*to, s); return nil })
	}
	add("include", &inc)
	add("exclude", &exc)
	ran := false
	root := &Command{Global: global, Commands: []*Command{{Name: "sub", Flags: sub,
		Exec: func(context.Context, []string) error { ran = true; return nil }}}}
	env := map[string]string{"APP_LEVEL": "info", "APP_EXCLUDE": "*.o"}
	o := &Options{Name: "app", EnvPrefix: "APP", Getenv: func(k string) string { return env[k] }, Stdout: io.Discard, Stderr: io.Discard}
	if err := Run(context.Background(), root, strings.Fields("--level=debug sub --include x"), o); err != nil || !ran {
		t.Fatal(err)
	}
	if lvl.s != "debug" || !reflect.DeepEqual(inc, []string{"x"}) || !reflect.DeepEqual(exc, []string{"*.o"}) {
		t.Errorf("level %q include %q exclude %q", lvl.s, inc, exc)
	}
	var b bytes.Buffer
	o.Stdout = &b
	Run(context.Background(), root, strings.Fields("sub --help"), o)
	h := b.String()
	if !strings.Contains(h, "--exclude value") || !strings.Contains(h, "--include value") ||
		!strings.Contains(h, "Global flags:\n  -l, --level value") {
		t.Errorf("help:\n%s", h)
	}
}

func TestLiteralAfterTerminator(t *testing.T) {
	for _, syn := range []Syntax{GNU, GoFlag} {
		var got []string
		root := &Command{
			Exec:     func(_ context.Context, a []string) error { got = a; return nil },
			Commands: []*Command{{Name: "sub", Exec: func(context.Context, []string) error { got = []string{"SUB"}; return nil }}},
		}
		o := &Options{Name: "x", Syntax: syn, Stdout: io.Discard, Stderr: io.Discard}
		for _, args := range [][]string{{"--", "help"}, {"--", "sub"}} {
			got = nil
			if err := Run(context.Background(), root, args, o); err != nil || !reflect.DeepEqual(got, args[1:]) {
				t.Errorf("%v %q: err %v, Exec got %q", syn, args, err, got)
			}
		}
	}
}

func TestGlobalFunc(t *testing.T) {
	var exc []string
	tree := func() *Command {
		global := flag.NewFlagSet("", flag.ContinueOnError)
		global.Func("exclude", "skip a pattern", func(s string) error { exc = append(exc, s); return nil })
		sub := flag.NewFlagSet("", flag.ContinueOnError)
		sub.Bool("x", false, "")
		return &Command{Global: global, Commands: []*Command{{Name: "sub", Flags: sub, Exec: func(context.Context, []string) error { return nil }}}}
	}
	env := map[string]string{"APP_EXCLUDE": "*.o"}
	var b bytes.Buffer
	o := &Options{Name: "app", EnvPrefix: "APP", Getenv: func(k string) string { return env[k] }, Stdout: &b, Stderr: io.Discard}
	for _, tt := range []struct {
		args string
		want []string
	}{{"sub --exclude x", []string{"x"}}, {"sub", []string{"*.o"}}, {"--exclude y sub", []string{"y"}}} {
		exc = nil
		if err := Run(context.Background(), tree(), strings.Fields(tt.args), o); err != nil || !reflect.DeepEqual(exc, tt.want) {
			t.Errorf("%q: err %v exclude %q, want %q", tt.args, err, exc, tt.want)
		}
	}
	Run(context.Background(), tree(), strings.Fields("sub --help"), o)
	if n := strings.Count(b.String(), "--exclude"); n != 1 {
		t.Errorf("--exclude listed %d times:\n%s", n, b.String())
	}
}
