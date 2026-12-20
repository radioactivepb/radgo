package cli

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// helpCtx is what help needs to know: the options, the names from the
// program down and the commands from the root down.
type helpCtx struct {
	o     *opts
	names []string
	path  []*Command
}

// Help writes the help of cmd to w, as if cmd were the root of its tree.
// It does not change cmd's flag sets.
func Help(w io.Writer, cmd *Command, opt *Options) error {
	o := fill(opt, cmd)
	return writeHelp(w, &helpCtx{o: o, names: []string{o.name}, path: []*Command{cmd}})
}

// helpWidth is the width help is wrapped to.
func helpWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok && term.IsTerminal(f) {
		if ws, err := term.Size(f); err == nil && ws.Col > 20 {
			return min(int(ws.Col), 100)
		}
	}
	return 80
}

// row is one line of a two-column list.
type row struct{ left, right string }

func writeHelp(w io.Writer, h *helpCtx) error {
	bw := bufio.NewWriter(w)
	width := helpWidth(w)
	cmd := h.path[len(h.path)-1]
	path := strings.Join(h.names, " ")

	fmt.Fprintf(bw, "Usage:\n  %s %s\n", path, usageLine(cmd))
	if len(cmd.Aliases) > 0 {
		fmt.Fprintf(bw, "\nAliases: %s\n", strings.Join(append([]string{cmd.Name}, cmd.Aliases...), ", "))
	}
	text := cmd.Long
	if text == "" {
		text = cmd.Short
	}
	if text != "" {
		bw.WriteString("\n")
		writeText(bw, text, width)
	}

	var cmds []row
	for _, c := range cmd.Commands {
		if c.Hidden {
			continue
		}
		cmds = append(cmds, row{strings.Join(append([]string{c.Name}, c.Aliases...), ", "), c.Short})
	}
	if len(cmds) > 0 {
		bw.WriteString("\nCommands:\n")
		writeRows(bw, cmds, width)
	}

	own, global := flagRows(h)
	if len(own) > 0 {
		bw.WriteString("\nFlags:\n")
		writeRows(bw, own, width)
	}
	if len(global) > 0 {
		bw.WriteString("\nGlobal flags:\n")
		writeRows(bw, global, width)
	}
	if len(cmds) > 0 {
		fmt.Fprintf(bw, "\nRun '%s <command> --help' for more about a command.\n", path)
	}
	return bw.Flush()
}

func usageLine(cmd *Command) string {
	if cmd.Usage != "" {
		return cmd.Usage
	}
	var p []string
	p = append(p, "[flags]")
	visible := slices.ContainsFunc(cmd.Commands, func(c *Command) bool { return !c.Hidden })
	switch {
	case visible && cmd.Exec != nil:
		p = append(p, "[<command>]")
	case visible:
		p = append(p, "<command>")
	}
	return strings.Join(p, " ")
}

// writeText writes paragraphs wrapped to width; lines that start with a
// space or tab are written as they are.
func writeText(w io.Writer, text string, width int) {
	var para []string
	flush := func() {
		if len(para) > 0 {
			for _, l := range ansi.Wrap(strings.Join(para, " "), width, ansi.Runes) {
				fmt.Fprintln(w, l)
			}
			para = para[:0]
		}
	}
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		switch {
		case strings.TrimSpace(l) == "":
			flush()
			fmt.Fprintln(w)
		case l[0] == ' ' || l[0] == '\t':
			flush()
			fmt.Fprintln(w, l)
		default:
			para = append(para, strings.TrimSpace(l))
		}
	}
	flush()
}

// writeRows writes a two-column list, the right column wrapped.
func writeRows(w io.Writer, rows []row, width int) {
	col := 0
	for _, r := range rows {
		col = max(col, ansi.Width(r.left, ansi.Runes))
	}
	col = min(col, 30) + 4 // two spaces before, two after
	for _, r := range rows {
		left := "  " + r.left
		lw := ansi.Width(left, ansi.Runes)
		lines := ansi.Wrap(r.right, max(width-col, 20), ansi.Runes)
		if lw+2 > col && len(lines) > 0 {
			fmt.Fprintln(w, left)
			left, lw = "", 0
		}
		if len(lines) == 0 {
			fmt.Fprintln(w, left)
			continue
		}
		for i, l := range lines {
			if i > 0 {
				left, lw = "", 0
			}
			fmt.Fprintf(w, "%s%s%s\n", left, strings.Repeat(" ", col-lw), l)
		}
	}
}

// flagGroup is the names of one flag value.
type flagGroup struct {
	names []string
	f     *flag.Flag // the flag of the longest name
}

// groups collects the flags of sets by value, in the order of their
// first name, leaving out names in skip.
func groups(skip func(string) bool, sets ...*flag.FlagSet) []*flagGroup {
	var gs []*flagGroup
	for _, fs := range sets {
		if fs == nil {
			continue
		}
		fs.VisitAll(func(f *flag.Flag) {
			if skip(f.Name) {
				return
			}
			for _, g := range gs {
				if slices.Contains(g.names, f.Name) {
					return
				}
				if sameValue(g.f.Value, f.Value) {
					g.names = append(g.names, f.Name)
					if len(f.Name) > len(g.f.Name) {
						g.f = f
					}
					return
				}
			}
			gs = append(gs, &flagGroup{names: []string{f.Name}, f: f})
		})
	}
	for _, g := range gs {
		slices.SortStableFunc(g.names, func(a, b string) int { return len(a) - len(b) })
	}
	return gs
}

// flagRows lists the command's own flags and the global flags of the
// commands above it.
func flagRows(h *helpCtx) (own, global []row) {
	cmd := h.path[len(h.path)-1]
	// Run adds the global flags of the commands above to cmd.Flags.
	inherited := func(name string) bool {
		if cmd.Flags == nil || cmd.Flags.Lookup(name) == nil {
			return false
		}
		for _, c := range h.path[:len(h.path)-1] {
			if c.Global != nil {
				if g := c.Global.Lookup(name); g != nil && sameValue(g.Value, cmd.Flags.Lookup(name).Value) {
					return true
				}
			}
		}
		return false
	}
	isVersion := func(name string) bool {
		if name != "version" || cmd.Flags == nil || cmd.Flags.Lookup(name) == nil {
			return false
		}
		_, ok := cmd.Flags.Lookup(name).Value.(*versionFlag)
		return ok
	}
	defined := func(name string) bool {
		return cmd.Flags != nil && cmd.Flags.Lookup(name) != nil && !inherited(name) && !isVersion(name) ||
			cmd.Global != nil && cmd.Global.Lookup(name) != nil
	}
	ownSkip := func(name string) bool { return isVersion(name) || inherited(name) }
	for _, g := range groups(ownSkip, cmd.Flags, cmd.Global) {
		own = append(own, flagRow(h.o, g))
	}
	if !defined("h") && !defined("help") {
		own = append(own, row{names(h.o, []string{"h", "help"}), "show this help"})
	}
	if len(h.path) == 1 && h.o.Version != "" && !defined("version") {
		own = append(own, row{names(h.o, []string{"version"}), "print the version and exit"})
	}
	var above []*flag.FlagSet
	for i := len(h.path) - 2; i >= 0; i-- {
		above = append(above, h.path[i].Global)
	}
	for _, g := range groups(defined, above...) {
		global = append(global, flagRow(h.o, g))
	}
	return own, global
}

func names(o *opts, ns []string) string {
	var b strings.Builder
	if o.Syntax == GNU && len([]rune(ns[0])) > 1 {
		b.WriteString("    ") // line up with "-x, "
	}
	for i, n := range ns {
		if i > 0 {
			b.WriteString(", ")
		}
		if o.Syntax == GNU && len([]rune(n)) > 1 {
			b.WriteString("--")
		} else {
			b.WriteString("-")
		}
		b.WriteString(n)
	}
	return b.String()
}

func flagRow(o *opts, g *flagGroup) row {
	typ, usage := flag.UnquoteUsage(g.f)
	left := names(o, g.names)
	if typ != "" {
		left += " " + typ
	}
	if !isZero(g.f) {
		if reflect.TypeOf(g.f.Value).String() == "*flag.stringValue" {
			usage += fmt.Sprintf(" (default %q)", g.f.DefValue)
		} else {
			usage += fmt.Sprintf(" (default %s)", g.f.DefValue)
		}
	}
	if o.EnvPrefix != "" {
		usage += " (env " + envName(o.EnvPrefix, g.f.Name) + ")"
	}
	return row{left, usage}
}

// isZero reports whether f's default is its type's zero value, as flag's
// own PrintDefaults decides.
func isZero(f *flag.Flag) (zero bool) {
	defer func() {
		if recover() != nil {
			zero = f.DefValue == ""
		}
	}()
	t := reflect.TypeOf(f.Value)
	var z reflect.Value
	if t.Kind() == reflect.Pointer {
		z = reflect.New(t.Elem())
	} else {
		z = reflect.Zero(t)
	}
	v, ok := z.Interface().(flag.Value)
	if !ok {
		return f.DefValue == ""
	}
	return f.DefValue == v.String()
}
