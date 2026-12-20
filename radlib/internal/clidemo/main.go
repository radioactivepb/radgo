// Command clidemo shows app/cli and sys/term/lineedit working together.
// It is for the manual checks in the 0.3 smoke list and is not
// installed:
//
//	go run ./radlib/internal/clidemo repl
//	go run ./radlib/internal/clidemo completion bash
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/app/cli"
	"git.radon.win/radon/radgo/radlib/sys/term/lineedit"
	"git.radon.win/radon/radgo/radlib/sys/term/progress"
)

func main() {
	cli.Main(root(), &cli.Options{Name: "clidemo", Version: "0.3-demo"})
}

func root() *cli.Command {
	r := &cli.Command{
		Name:  "clidemo",
		Short: "Try the command-line tools of radlib",
		Long:  "clidemo shows app/cli commands and completion, and the sys/term/lineedit line editor.",
	}
	r.Commands = []*cli.Command{greetCmd(), openCmd(), fetchCmd(), replCmd(), cli.CompletionCommand()}
	return r
}

func greetCmd() *cli.Command {
	fs := flag.NewFlagSet("greet", flag.ContinueOnError)
	name := fs.String("name", "world", "who to greet")
	color := cli.NewChoice("none", "none", "red", "green", "blue")
	fs.Var(color, "color", "text colour: none, red, green or blue")
	return &cli.Command{
		Name:  "greet",
		Short: "Print a greeting",
		Flags: fs,
		Args:  cli.NoArgs,
		Exec: func(ctx context.Context, args []string) error {
			codes := map[string]string{"red": "31", "green": "32", "blue": "34"}
			if c, ok := codes[color.String()]; ok {
				fmt.Printf("\x1b[%smhello, %s\x1b[m\n", c, *name)
			} else {
				fmt.Printf("hello, %s\n", *name)
			}
			return nil
		},
	}
}

func fetchCmd() *cli.Command {
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	fake := fs.Int("fake", 3, "how many fake downloads to show")
	ascii := fs.Bool("ascii", false, "draw with ASCII only")
	return &cli.Command{
		Name:  "fetch",
		Short: "Show progress bars for fake downloads",
		Long:  "Show progress bars for fake downloads of different speeds. One of them has no known size and shows a spinner. On a pipe or file it prints a few plain lines instead.",
		Flags: fs,
		Args:  cli.NoArgs,
		Exec: func(ctx context.Context, args []string) error {
			return fetch(ctx, *fake, *ascii)
		},
	}
}

func fetch(ctx context.Context, n int, ascii bool) error {
	d := progress.New(&progress.Options{ASCII: ascii})
	defer d.Close()
	done := make(chan struct{}, n)
	for i := range n {
		total := int64(8+4*i) << 20
		label := fmt.Sprintf("file-%d.bin", i+1)
		var b *progress.Bar
		if i == 1 {
			b = d.Bar(label, -1, &progress.BarOptions{Unit: progress.Bytes})
		} else {
			b = d.Bar(label, total, &progress.BarOptions{Unit: progress.Bytes})
		}
		go func() {
			defer func() { done <- struct{}{} }()
			step := int64(256+128*i) << 10
			t := time.NewTicker(50 * time.Millisecond)
			defer t.Stop()
			for got := int64(0); got < total; got += step {
				select {
				case <-ctx.Done():
					b.Fail("interrupted")
					return
				case <-t.C:
				}
				b.Add(min(step, total-got))
				if got > total/2 {
					b.SetText("\x1b[2mhalf way\x1b[m")
				}
			}
			b.Done()
			fmt.Fprintf(d.Writer(), "fetched %s\n", label)
		}()
	}
	for range n {
		<-done
	}
	return ctx.Err()
}

func openCmd() *cli.Command {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	lines := fs.Int("lines", 5, "how many lines to show")
	fs.Bool("raw", false, "show the bytes as they are")
	return &cli.Command{
		Name:  "open",
		Short: "Show the first lines of a file",
		Usage: "[flags] file",
		Flags: fs,
		Args:  cli.ExactArgs(1),
		Complete: func(context.Context, []string, string) ([]cli.Completion, cli.Directive) {
			return nil, cli.FilesOnly
		},
		Exec: func(ctx context.Context, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			l := strings.SplitN(string(data), "\n", *lines+1)
			fmt.Println(strings.Join(l[:min(len(l), *lines)], "\n"))
			return nil
		},
	}
}

func replCmd() *cli.Command {
	fs := flag.NewFlagSet("repl", flag.ContinueOnError)
	timeout := fs.Duration("timeout", 0, "end when no line is entered in this time (0: never)")
	logEvery := fs.Duration("log", 0, "print a log line this often, to show output above the prompt")
	plain := fs.Bool("plain", false, "read plain lines without editing")
	return &cli.Command{
		Name:  "repl",
		Short: "Run commands at an editing prompt",
		Long:  "Run clidemo commands at a prompt with editing, history (Up, Ctrl+R) and Tab completion. Ctrl+D or \"exit\" ends it; Ctrl+C at the prompt ends it with exit code 130.",
		Flags: fs,
		Args:  cli.NoArgs,
		Exec: func(ctx context.Context, args []string) error {
			return repl(ctx, *timeout, *logEvery, *plain)
		},
	}
}

// repl runs lines on a new command tree each time: a flag.FlagSet keeps
// the values the last line set.
func repl(ctx context.Context, timeout, logEvery time.Duration, plain bool) error {
	hist := lineedit.NewHistory(nil)
	if dir, err := os.UserCacheDir(); err == nil {
		if h, err := lineedit.OpenHistory(filepath.Join(dir, "clidemo_history"), nil); err == nil {
			hist = h
		}
	}
	defer hist.Close()
	ed, err := lineedit.New(&lineedit.Options{
		Prompt:   "\x1b[1mclidemo>\x1b[m ",
		History:  hist,
		Plain:    plain,
		Complete: completer(ctx),
	})
	if err != nil {
		return err
	}
	defer ed.Close()
	if logEvery > 0 {
		t := time.NewTicker(logEvery)
		defer t.Stop()
		go func() {
			for n := 1; ; n++ {
				select {
				case <-ctx.Done():
					return
				case now := <-t.C:
					fmt.Fprintf(ed.Writer(), "log %d at %s\n", n, now.Format("15:04:05"))
				}
			}
		}()
	}
	opt := &cli.Options{Name: "clidemo", Stdout: ed.Writer(), Stderr: ed.Writer()}
	for {
		rctx, cancel := ctx, context.CancelFunc(func() {})
		if timeout > 0 {
			rctx, cancel = context.WithTimeout(ctx, timeout)
		}
		line, err := ed.ReadLine(rctx)
		cancel()
		switch {
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
			fmt.Println("timed out")
			return nil
		case errors.Is(err, lineedit.ErrInterrupted):
			// Ctrl+C at the prompt ends the demo as a shell's would end
			// a command. The terminal is already restored.
			ed.Close()
			hist.Close()
			os.Exit(130)
		case err == io.EOF:
			return nil
		case err != nil:
			return err
		}
		args, err := cli.Split(line)
		if err != nil {
			fmt.Fprintln(ed.Writer(), "clidemo:", err)
			continue
		}
		if len(args) == 0 {
			continue
		}
		if args[0] == "exit" {
			return nil
		}
		if args[0] == "repl" {
			fmt.Fprintln(ed.Writer(), "clidemo: already in the repl")
			continue
		}
		if err := cli.Run(ctx, root(), args, opt); err != nil && !errors.As(err, new(*cli.UsageError)) {
			// The error may quote an argument: no controls to the terminal.
			fmt.Fprintln(ed.Writer(), "clidemo:", strings.Map(func(r rune) rune {
				if r < 0x20 && r != '\n' || r == 0x7f || r >= 0x80 && r < 0xa0 {
					return '?'
				}
				return r
			}, err.Error()))
		}
	}
}

// completer completes a REPL line through the command tree, as the
// shell scripts do.
func completer(ctx context.Context) func(string, int) (int, []lineedit.Completion) {
	return func(text string, cursor int) (int, []lineedit.Completion) {
		start := strings.LastIndexAny(text[:cursor], " \t") + 1
		words, err := cli.Split(text[:start])
		if err != nil {
			return 0, nil
		}
		cur := text[start:cursor]
		cs, dir := cli.Complete(ctx, root(), append(words, cur), nil)
		if dir&(cli.FilesOnly|cli.DirsOnly) != 0 || len(cs) == 0 && dir&cli.NoFiles == 0 && len(words) > 0 {
			fs := files(cur, dir&cli.DirsOnly != 0)
			for i := range fs {
				fs[i].Value = quote(fs[i].Value)
			}
			return start, fs
		}
		out := make([]lineedit.Completion, len(cs))
		for i, c := range cs {
			out[i] = lineedit.Completion{Value: quote(c.Value), Description: c.Description, NoSpace: dir&cli.NoSpace != 0}
		}
		return start, out
	}
}

// files lists the file names that start with prefix.
func files(prefix string, dirsOnly bool) []lineedit.Completion {
	dir, base := filepath.Split(prefix)
	list := dir
	if list == "" {
		list = "."
	}
	ents, err := os.ReadDir(list)
	if err != nil {
		return nil
	}
	var out []lineedit.Completion
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), base) || strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(base, ".") {
			continue
		}
		if e.IsDir() {
			out = append(out, lineedit.Completion{Value: dir + e.Name() + string(filepath.Separator), NoSpace: true})
		} else if !dirsOnly {
			out = append(out, lineedit.Completion{Value: dir + e.Name()})
		}
	}
	return out
}

// quote puts a value that cli.Split would not read back as one word in
// single quotes: one with spaces, quotes, backslashes or line breaks, or
// starting with # (a comment).
func quote(v string) string {
	if !strings.ContainsAny(v, " \t\n'\"\\") && !strings.HasPrefix(v, "#") {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}
