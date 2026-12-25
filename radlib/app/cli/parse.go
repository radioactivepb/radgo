package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// resolved is the result of parsing: the command to run, its positional
// arguments, and the commands from the root down to it.
type resolved struct {
	cmd  *Command
	args []string
	path []*Command
	sets []*flag.FlagSet // the flag set parsed at each level of path
}

func (r *resolved) names(o *opts) []string {
	n := []string{o.name}
	for _, c := range r.path[1:] {
		n = append(n, c.Name)
	}
	return n
}

// versionFlag is the bool flag Options.Version adds.
type versionFlag struct{ set bool }

func (v *versionFlag) String() string { return "false" }
func (v *versionFlag) Set(s string) error {
	b, err := strconv.ParseBool(s)
	v.set = b
	return err
}
func (v *versionFlag) IsBoolFlag() bool { return true }

// globalValue is a Global flag added to a command's flag set: it sets
// the global's own Value, and tells cli where it came from.
type globalValue struct {
	flag.Value
	origin *flag.Flag
}

func (g *globalValue) IsBoolFlag() bool { return isBool(g.origin) }

// Get returns the global value's Get, or nil when it has none.
func (g *globalValue) Get() any {
	if v, ok := g.Value.(flag.Getter); ok {
		return v.Get()
	}
	return nil
}

// origin returns the flag that f stands for: the Global flag for one
// Run added, or f itself.
func origin(f *flag.Flag) *flag.Flag {
	if g, ok := f.Value.(*globalValue); ok {
		return g.origin
	}
	return f
}

// same reports whether two flags set one value: the same flag, a copy
// of a Global flag, or aliases that share a value.
func same(a, b *flag.Flag) bool {
	a, b = origin(a), origin(b)
	return a == b || sameValue(a.Value, b.Value)
}

// flagSet returns the flag set to parse for the last command of path,
// with the Global flags of path added.
func flagSet(path []*Command, name string) *flag.FlagSet {
	cmd := path[len(path)-1]
	fs := cmd.Flags
	if fs == nil {
		fs = flag.NewFlagSet(name, flag.ContinueOnError)
	}
	fs.Init(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	for i := len(path) - 1; i >= 0; i-- {
		g := path[i].Global
		if g == nil || g == fs {
			continue
		}
		g.VisitAll(func(f *flag.Flag) {
			if fs.Lookup(f.Name) == nil {
				fs.Var(&globalValue{f.Value, f}, f.Name, f.Usage)
				fs.Lookup(f.Name).DefValue = f.DefValue
			}
		})
	}
	return fs
}

// resolve parses args down the tree and checks the positional arguments.
// It prints help and usage errors itself.
func resolve(root *Command, args []string, o *opts) (*resolved, error) {
	r := &resolved{path: []*Command{root}}
	var version *versionFlag
	for {
		cmd := r.path[len(r.path)-1]
		fs := flagSet(r.path, strings.Join(r.names(o), " "))
		if len(r.path) == 1 && o.Version != "" {
			if f := fs.Lookup("version"); f == nil {
				version = new(versionFlag)
				fs.Var(version, "version", "print the version and exit")
			} else if v, ok := f.Value.(*versionFlag); ok {
				version, v.set = v, false
			}
		}
		r.sets = append(r.sets, fs)
		pos, sub, rest, literal, err := parseLevel(fs, cmd, args, o.Syntax)
		if err != nil {
			if errors.Is(err, flag.ErrHelp) {
				writeHelp(o.Stdout, helpOpts(o, r))
				return nil, flag.ErrHelp
			}
			return nil, usage(o, r, err)
		}
		if version != nil && version.set {
			fmt.Fprintf(o.Stdout, "%s %s\n", o.name, o.Version)
			return nil, flag.ErrHelp
		}
		if sub != nil {
			r.path = append(r.path, sub)
			args = rest
			continue
		}
		if len(cmd.Commands) > 0 && len(pos) > 0 && !literal && pos[0] == "help" && find(cmd, "help") == nil {
			return nil, helpCommand(o, r, pos[1:])
		}
		if cmd.Exec == nil {
			if len(pos) > 0 && !literal {
				return nil, usage(o, r, unknown(cmd, pos[0]))
			}
			return nil, usage(o, r, errors.New("missing command"))
		}
		if err := envFallback(r, o); err != nil {
			return nil, usage(o, r, err)
		}
		if cmd.Args != nil {
			if err := cmd.Args(pos); err != nil {
				return nil, usage(o, r, err)
			}
		}
		r.cmd, r.args = cmd, pos
		if r.args == nil {
			r.args = []string{}
		}
		return r, nil
	}
}

// helpOpts gives Help what it needs to know about the command's place.
func helpOpts(o *opts, r *resolved) *helpCtx {
	return &helpCtx{o: o, names: r.names(o), path: r.path}
}

// escapeControls writes controls and invalid bytes as Go escapes.
func escapeControls(s string) string {
	if strings.IndexFunc(s, isControl) < 0 && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(s[i:], "\uFFFD"):
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case isControl(r):
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func usage(o *opts, r *resolved, err error) error {
	e := &UsageError{Path: r.names(o), Err: err}
	fmt.Fprintf(o.Stderr, "%s\nRun '%s --help' for usage.\n", e.Error(), strings.Join(e.Path, " "))
	return e
}

// helpCommand prints the help for "help <names...>".
func helpCommand(o *opts, r *resolved, names []string) error {
	for _, n := range names {
		cmd := r.path[len(r.path)-1]
		sub := find(cmd, n)
		if sub == nil {
			return usage(o, r, unknown(cmd, n))
		}
		r.path = append(r.path, sub)
	}
	writeHelp(o.Stdout, helpOpts(o, r))
	return flag.ErrHelp
}

// find returns the subcommand of cmd called name, or nil.
func find(cmd *Command, name string) *Command {
	for _, c := range cmd.Commands {
		if c.Name == name {
			return c
		}
		for _, a := range c.Aliases {
			if a == name {
				return c
			}
		}
	}
	return nil
}

// unknown is the error for a command name that is not there, with
// suggestions.
func unknown(cmd *Command, name string) error {
	var near []string
	for _, c := range cmd.Commands {
		if c.Hidden {
			continue
		}
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if distance(name, n) <= 2 {
				near = append(near, c.Name)
				break
			}
		}
	}
	if len(near) == 0 {
		return fmt.Errorf("unknown command %q", name)
	}
	return fmt.Errorf("unknown command %q; did you mean %s?", name, strings.Join(near, " or "))
}

// distance is the Levenshtein distance between a and b in runes, capped
// at 3 for long inputs.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) > 64 || len(rb) > 64 {
		return 3
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// token is how flag would read one argument.
type token int

const (
	positional token = iota
	terminator       // "--"
	flagTok          // a flag, possibly with "=value"
)

// classify reads a like flag.FlagSet.parseOne does: name is the flag name
// and hasValue reports "=value" in the token.
func classify(a string) (t token, name string, hasValue bool) {
	if len(a) < 2 || a[0] != '-' {
		return positional, "", false
	}
	n := 1
	if a[1] == '-' {
		n = 2
		if len(a) == 2 {
			return terminator, "", false
		}
	}
	name = a[n:]
	if name == "" || name[0] == '-' || name[0] == '=' {
		return flagTok, "", true // bad syntax: Parse reports it
	}
	if i := strings.IndexByte(name[1:], '='); i >= 0 {
		return flagTok, name[:i+1], true
	}
	return flagTok, name, false
}

// isBool reports whether flag treats f as a flag without a value.
func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// takesNext reports whether the flag token a, as Parse reads it, takes the
// next argument as its value.
func takesNext(fs *flag.FlagSet, a string) bool {
	t, name, hasValue := classify(a)
	if t != flagTok || hasValue {
		return false
	}
	f := fs.Lookup(name)
	return f != nil && !isBool(f)
}

// expand rewrites a grouped short flag token (-abc, -ofile) into the
// tokens flag reads. A token it cannot expand is returned as it is. As
// in getopt, everything after a letter that takes a value is its value,
// '=' included (-Dkey=value); right after the letter, '=' is flag's own
// separator.
func expand(fs *flag.FlagSet, a string) []string {
	t, name, _ := classify(a)
	if t != flagTok || a[1] == '-' || name == "" || fs.Lookup(name) != nil {
		return []string{a}
	}
	body := a[1:]
	var out []string
	for i, r := range body {
		f := fs.Lookup(string(r))
		if f == nil {
			return []string{a}
		}
		if isBool(f) {
			out = append(out, "-"+string(r))
			continue
		}
		rest := body[i+len(string(r)):]
		switch {
		case rest == "":
			out = append(out, "-"+string(r))
		case rest[0] != '=':
			out = append(out, "-"+string(r)+"="+rest)
		default:
			return []string{a}
		}
		return out
	}
	return out
}

// parseLevel parses the flags of one command. It returns the positional
// arguments, or the subcommand named by the first positional argument
// together with the arguments after it. literal reports that the first
// positional argument came after "--", so it names no command.
func parseLevel(fs *flag.FlagSet, cmd *Command, args []string, syn Syntax) (pos []string, sub *Command, rest []string, literal bool, err error) {
	if syn == GoFlag {
		if err := fs.Parse(args); err != nil {
			return nil, nil, nil, false, err
		}
		pos = fs.Args()
		literal = endedByTerminator(fs, args[:len(args)-len(pos)])
		if len(pos) > 0 && len(cmd.Commands) > 0 && !literal {
			if s := find(cmd, pos[0]); s != nil {
				return nil, s, pos[1:], false, nil
			}
		}
		return pos, nil, nil, literal, nil
	}
	// GNU: expand the tokens up to the subcommand, noting where "--"
	// ends the flags, then call Parse again after each positional.
	var toks []string
	dd := -1
	seen := false // a positional argument was seen
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch t, _, _ := classify(a); t {
		case terminator:
			dd = len(toks)
			toks = append(toks, args[i:]...)
			i = len(args)
		case positional:
			if !seen && len(cmd.Commands) > 0 {
				if s := find(cmd, a); s != nil {
					sub, rest = s, args[i+1:]
					i = len(args)
					continue
				}
			}
			seen = true
			toks = append(toks, a)
		default:
			e := expand(fs, a)
			toks = append(toks, e...)
			if takesNext(fs, e[len(e)-1]) && i+1 < len(args) {
				i++
				toks = append(toks, args[i])
			}
		}
	}
	base := 0 // index in toks of the first token of the next Parse
	for {
		if err := fs.Parse(toks[base:]); err != nil {
			return nil, nil, nil, false, err
		}
		left := fs.Args()
		base = len(toks) - len(left)
		if dd >= 0 && dd < base {
			literal = len(pos) == 0
			pos = append(pos, left...) // Parse took the "--"
			break
		}
		if len(left) == 0 {
			break
		}
		pos = append(pos, left[0])
		base++
	}
	return pos, sub, rest, literal, nil
}

// endedByTerminator reports whether flag, having read the tokens
// consumed, stopped because of a "--" (and not a "--" that was a value).
func endedByTerminator(fs *flag.FlagSet, consumed []string) bool {
	for i := 0; i < len(consumed); i++ {
		switch t, _, _ := classify(consumed[i]); {
		case t == terminator:
			return true
		case t == flagTok && takesNext(fs, consumed[i]):
			i++
		}
	}
	return false
}

// sameValue reports whether two flag values are one (aliases): the same
// pointer or map, or equal comparable values such as the struct
// flag.TextVar makes around a pointer. Func values are never the same:
// two closures can share a code pointer, so flag.Func flags have no
// aliases.
func sameValue(a, b flag.Value) (same bool) {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	switch va.Kind() {
	case reflect.Pointer, reflect.Map, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	case reflect.Func, reflect.Slice, reflect.Chan:
		return false
	}
	if !va.Type().Comparable() {
		return false
	}
	defer func() {
		if recover() != nil {
			same = false // an interface field holds an uncomparable value
		}
	}()
	return a == b
}

// envName is the environment variable for a flag name.
func envName(prefix, name string) string {
	m := strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == '.':
			return '_'
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, name)
	return prefix + "_" + m
}

// envFallback sets the flags not set on the command line from the
// environment, at every level of r.
func envFallback(r *resolved, o *opts) error {
	if o.EnvPrefix == "" {
		return nil
	}
	var done []*flag.Flag
	has := func(f *flag.Flag) bool {
		for _, d := range done {
			if same(d, f) {
				return true
			}
		}
		return false
	}
	for _, fs := range r.sets {
		fs.Visit(func(f *flag.Flag) {
			if !has(f) {
				done = append(done, f)
			}
		})
	}
	var err error
	for i := len(r.sets) - 1; i >= 0 && err == nil; i-- {
		fs := r.sets[i]
		set := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
		fs.VisitAll(func(f *flag.Flag) {
			if err != nil || set[f.Name] || has(f) || longerAlias(fs, f) {
				return
			}
			if _, ok := f.Value.(*versionFlag); ok {
				return
			}
			env := envName(o.EnvPrefix, f.Name)
			v := o.Getenv(env)
			if v == "" {
				return
			}
			done = append(done, f)
			if e := fs.Set(f.Name, v); e != nil {
				err = fmt.Errorf("invalid value %q for %s: %v", v, env, e)
			}
		})
	}
	return err
}

// longerAlias reports whether fs has a longer name for f's value; only
// the longest name of a value is read from the environment.
func longerAlias(fs *flag.FlagSet, f *flag.Flag) bool {
	longer := false
	fs.VisitAll(func(g *flag.Flag) {
		if g != f && same(g, f) && (len(g.Name) > len(f.Name) || len(g.Name) == len(f.Name) && g.Name < f.Name) {
			longer = true
		}
	})
	return longer
}
