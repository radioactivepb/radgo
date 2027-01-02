package lineedit_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/app/cli"
	"git.radon.win/radon/radgo/radlib/sys/term/lineedit"
)

// A REPL: each line is split into words and run on the commands a
// program uses for its arguments, and Tab completes through them. The
// tree is built again for each line, as a flag.FlagSet keeps the values
// the last line set.
func Example_repl() {
	newRoot := func() *cli.Command {
		greet := &cli.Command{
			Name:  "greet",
			Short: "say hello",
			Exec: func(ctx context.Context, args []string) error {
				fmt.Println("hello", strings.Join(args, " "))
				return nil
			},
		}
		return &cli.Command{Name: "demo", Commands: []*cli.Command{greet}}
	}

	// The history may hold secrets: keep it in the user's own folder.
	hist := lineedit.NewHistory(nil)
	if dir, err := os.UserCacheDir(); err == nil {
		if h, err := lineedit.OpenHistory(filepath.Join(dir, "demo_history"), nil); err == nil {
			hist = h
		}
	}
	defer hist.Close()
	ctx := context.Background()
	ed, err := lineedit.New(&lineedit.Options{
		Prompt:  "demo> ",
		History: hist,
		Complete: func(text string, cursor int) (int, []lineedit.Completion) {
			start := strings.LastIndexAny(text[:cursor], " \t") + 1
			words, err := cli.Split(text[:start])
			if err != nil {
				return 0, nil
			}
			cs, dir := cli.Complete(ctx, newRoot(), append(words, text[start:cursor]), nil)
			out := make([]lineedit.Completion, len(cs))
			for i, c := range cs {
				out[i] = lineedit.Completion{Value: c.Value, Description: c.Description, NoSpace: dir&cli.NoSpace != 0}
			}
			return start, out
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ed.Close()
	for {
		line, err := ed.ReadLine(ctx)
		if errors.Is(err, lineedit.ErrInterrupted) {
			continue
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		args, err := cli.Split(line)
		if err != nil {
			fmt.Println(err)
			continue
		}
		if len(args) == 0 {
			continue
		}
		if err := cli.Run(ctx, newRoot(), args, &cli.Options{Stdout: ed.Writer(), Stderr: ed.Writer()}); err != nil {
			fmt.Println(err)
		}
	}
}

// With LiveResize the prompt is drawn at each new size while the window is
// dragged, not only when the drag has ended.
func Example_liveResize() {
	ed, err := lineedit.New(&lineedit.Options{Prompt: "demo> ", LiveResize: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ed.Close()
	line, err := ed.ReadLine(context.Background())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("you typed", line)
}
