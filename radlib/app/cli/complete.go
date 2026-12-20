package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Completion is one candidate for the word being completed. Shells print
// candidates as they are, so a Value holding a control character (an
// escape sequence or a line break) or invalid UTF-8 is dropped, and a
// Description keeps only its first line, without escape sequences or
// controls.
type Completion struct {
	Value       string
	Description string // one line; may be empty
}

// Directive tells the shell what to do besides offering the candidates.
type Directive uint

const (
	// NoSpace: do not add a space after the completed word.
	NoSpace Directive = 1 << iota
	// NoFiles: do not offer file names when there are no candidates.
	NoFiles
	// FilesOnly: offer file names instead of candidates.
	FilesOnly
	// DirsOnly: offer directory names instead of candidates.
	DirsOnly
)

// Completer is an optional interface of a flag.Value: Complete returns
// the values that start with prefix. A flag whose value has it gets those
// candidates and no file names.
type Completer interface {
	Complete(prefix string) []Completion
}

// Choice is a flag.Value that accepts one of a fixed set of strings, and
// completes them. Use it with FlagSet.Var.
type Choice struct {
	value   string
	choices []string
}

// NewChoice returns a Choice set to def that accepts choices.
func NewChoice(def string, choices ...string) *Choice {
	return &Choice{value: def, choices: choices}
}

// String returns the value.
func (c *Choice) String() string {
	if c == nil {
		return ""
	}
	return c.value
}

// Set sets the value, or returns an error naming the choices.
func (c *Choice) Set(s string) error {
	if !slices.Contains(c.choices, s) {
		return fmt.Errorf("must be one of %s", strings.Join(c.choices, ", "))
	}
	c.value = s
	return nil
}

// Get returns the value as a string.
func (c *Choice) Get() any { return c.value }

// Choices returns the accepted values.
func (c *Choice) Choices() []string { return slices.Clone(c.choices) }

// Complete returns the choices that start with prefix.
func (c *Choice) Complete(prefix string) []Completion {
	var r []Completion
	for _, s := range c.choices {
		if strings.HasPrefix(s, prefix) {
			r = append(r, Completion{Value: s})
		}
	}
	return r
}

// Complete returns the candidates for the last word of args, which is the
// word being completed ("" for a new word); the words before it are the
// arguments typed so far, without the program name. It follows the tree
// as Run does, with the same flag syntax, but sets no flag and runs no
// Exec: flag values come from a value's [Completer] and positional
// arguments from the command's Complete function. Candidates holding a
// newline or a tab are left out.
func Complete(ctx context.Context, root *Command, args []string, opt *Options) ([]Completion, Directive) {
	o := fill(opt, root)
	if len(args) == 0 {
		args = []string{""}
	}
	words, cur := args[:len(args)-1], args[len(args)-1]
	w := walk(root, words, o)
	var c []Completion
	var d Directive
	switch {
	case w.pending != nil:
		c, d = completeValue(w.pending, cur, "")
	case !w.literal && strings.HasPrefix(cur, "-") && len(cur) > 1 && strings.Contains(cur, "="):
		name, val, _ := strings.Cut(strings.TrimLeft(cur, "-"), "=")
		if f := w.fs.Lookup(name); f != nil && !isBool(f) {
			c, d = completeValue(f, val, cur[:len(cur)-len(val)])
		} else {
			d = NoFiles
		}
	case !w.literal && strings.HasPrefix(cur, "-"):
		c, d = completeFlags(w, cur, o), NoFiles
	default:
		cmd := w.cmd()
		if len(w.pos) == 0 && !w.literal {
			for _, s := range cmd.Commands {
				if !s.Hidden && strings.HasPrefix(s.Name, cur) {
					c = append(c, Completion{s.Name, s.Short})
				}
			}
			if len(c) > 0 || cmd.Exec == nil {
				d = NoFiles
			}
		}
		if cmd.Complete != nil && cmd.Exec != nil {
			more, md := cmd.Complete(ctx, w.pos, cur)
			c = append(c, more...)
			d |= md
		}
	}
	return clean(c), d
}

// clean drops candidates whose value the protocol cannot carry, and cuts
// descriptions to their first line.
func clean(c []Completion) []Completion {
	// Shells print candidates as they are: a value with a control byte
	// (an escape sequence, a line break) is dropped, and a description
	// loses its escape sequences and controls.
	c = slices.DeleteFunc(c, func(x Completion) bool {
		return x.Value == "" || !utf8.ValidString(x.Value) || strings.IndexFunc(x.Value, isControl) >= 0
	})
	for i := range c {
		d, _, _ := strings.Cut(c[i].Description, "\n")
		d = strings.Map(func(r rune) rune {
			if r == '\t' {
				return ' '
			}
			if isControl(r) {
				return -1
			}
			return r
		}, ansi.Strip(strings.ToValidUTF8(d, "\uFFFD")))
		c[i].Description = strings.TrimSpace(d)
	}
	return c
}

// isControl reports C0 and C1 controls and DEL.
func isControl(r rune) bool { return r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 }

func completeValue(f *flag.Flag, prefix, before string) ([]Completion, Directive) {
	c, ok := origin(f).Value.(Completer)
	if !ok {
		return nil, 0
	}
	var r []Completion
	for _, x := range c.Complete(prefix) {
		if strings.HasPrefix(x.Value, prefix) {
			x.Value = before + x.Value
			r = append(r, x)
		}
	}
	return r, NoFiles
}

func completeFlags(w *walked, cur string, o *opts) []Completion {
	var r []Completion
	for _, g := range groups(func(name string) bool {
		_, v := w.fs.Lookup(name).Value.(*versionFlag)
		return v && len(w.path) > 1
	}, w.fs) {
		for _, n := range g.names {
			s := "-" + n
			if o.Syntax == GNU && len([]rune(n)) > 1 {
				s = "--" + n
			}
			if strings.HasPrefix(s, cur) {
				_, usage := flag.UnquoteUsage(origin(g.f))
				r = append(r, Completion{s, usage})
			}
		}
	}
	return r
}

// walked is where the words typed so far lead.
type walked struct {
	path    []*Command
	fs      *flag.FlagSet
	pos     []string
	pending *flag.Flag // a flag waiting for its value: the current word
	literal bool       // after "--", or (GoFlag) after the first positional
}

func (w *walked) cmd() *Command { return w.path[len(w.path)-1] }

// walk follows words down the tree by flag arity only, setting nothing.
func walk(root *Command, words []string, o *opts) *walked {
	w := &walked{path: []*Command{root}}
	names := []string{o.name}
level:
	for {
		cmd := w.cmd()
		w.fs = flagSet(w.path, strings.Join(names, " "))
		if len(w.path) == 1 && o.Version != "" && w.fs.Lookup("version") == nil {
			w.fs.Var(new(versionFlag), "version", "print the version and exit")
		}
		ended := false // GoFlag: flags ended at the first positional
		for i := 0; i < len(words); i++ {
			a := words[i]
			if w.literal {
				w.pos = append(w.pos, a)
				continue
			}
			t, _, _ := classify(a)
			if ended && t != positional {
				t = positional
			}
			switch t {
			case terminator:
				w.literal = true
			case positional:
				if len(w.pos) == 0 && len(cmd.Commands) > 0 {
					if s := find(cmd, a); s != nil {
						w.path = append(w.path, s)
						names = append(names, s.Name)
						words = words[i+1:]
						continue level
					}
				}
				w.pos = append(w.pos, a)
				if o.Syntax == GoFlag {
					ended = true
				}
			default:
				last := a
				if o.Syntax == GNU {
					e := expand(w.fs, a)
					last = e[len(e)-1]
				}
				if takesNext(w.fs, last) {
					if i+1 < len(words) {
						i++
					} else {
						_, name, _ := classify(last)
						w.pending = w.fs.Lookup(name)
					}
				}
			}
		}
		if ended {
			w.literal = true
		}
		return w
	}
}

// completeProto answers "__complete" (words as they are) and
// "__completew" (each word with a leading "w", for shells that drop empty
// arguments): one candidate per line as value TAB description, then a
// line ":<directive>".
func completeProto(ctx context.Context, root *Command, args []string, o *opts, prefixed bool) {
	if prefixed {
		args = slices.Clone(args)
		for i, a := range args {
			args[i] = strings.TrimPrefix(a, "w")
		}
	}
	c, d := Complete(ctx, root, args, &o.Options)
	writeCompletions(o.Stdout, c, d)
}

func writeCompletions(w io.Writer, c []Completion, d Directive) {
	var b strings.Builder
	for _, x := range c {
		b.WriteString(x.Value)
		if x.Description != "" {
			b.WriteString("\t" + x.Description)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, ":%d\n", d)
	io.WriteString(w, b.String())
}
