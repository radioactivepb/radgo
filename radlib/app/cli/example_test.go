package cli_test

import (
	"context"
	"flag"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/app/cli"
)

// A program with two commands and a global flag. Flags are ordinary
// flag.FlagSets; -v and --verbose share one value.
func Example() {
	var verbose bool
	global := flag.NewFlagSet("", flag.ContinueOnError)
	global.BoolVar(&verbose, "v", false, "print more")
	global.BoolVar(&verbose, "verbose", false, "print more")

	var output string
	build := flag.NewFlagSet("", flag.ContinueOnError)
	build.StringVar(&output, "o", "a.out", "write the result to `file`")

	root := &cli.Command{
		Global: global,
		Commands: []*cli.Command{{
			Name:  "build",
			Short: "Build the given packages",
			Usage: "[flags] <package>...",
			Flags: build,
			Args:  cli.RangeArgs(1, -1),
			Exec: func(ctx context.Context, args []string) error {
				fmt.Println("build", args, "to", output, "verbose:", verbose)
				return nil
			},
		}},
	}
	opt := &cli.Options{Name: "tool", Stdout: os.Stdout}
	// Flags may follow arguments, and short flags may be grouped:
	// -vofile is -v -o=file.
	cli.Run(context.Background(), root, []string{"build", "./cmd", "-vofile"}, opt)
	// Output:
	// build [./cmd] to file verbose: true
}

// Split and Run make a REPL on the same tree. A real REPL reads lines
// with a line editor; build the tree again for each line, because a
// FlagSet remembers what was set.
func ExampleSplit() {
	words, err := cli.Split(`greet --name "Ada Lovelace"`)
	fmt.Printf("%q %v\n", words, err)
	_, err = cli.Split(`greet --name "Ada`)
	fmt.Println(err == cli.ErrUnterminated)
	// Output:
	// ["greet" "--name" "Ada Lovelace"] <nil>
	// true
}
