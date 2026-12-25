// Command zzsrrun is a throwaway check of a screen reader with zzsr's
// window: it presses the keys of steps.txt and compares what Narrator
// says. Not for committing.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

//go:embed steps.txt
var stepsText string

type step struct {
	mode string
	keys []string
	wait time.Duration
	want string
	not  bool // want must not be said
	what string
}

func parse(text string) (steps []step, err error) {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l == "" || l[0] == '#' {
			continue
		}
		// The words may hold "|", so take three fields from the left and one
		// from the right.
		f := strings.SplitN(l, " | ", 4)
		if len(f) != 4 {
			return nil, fmt.Errorf("bad step %q", l)
		}
		i := strings.LastIndex(f[3], "| ")
		if i < 0 {
			return nil, fmt.Errorf("bad step %q", l)
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, err
		}
		want, not := strings.CutPrefix(strings.TrimSpace(f[3][:i]), "!")
		steps = append(steps, step{f[0], strings.Fields(f[1]), time.Duration(n) * time.Second, want, not, f[3][i+2:]})
	}
	return steps, nil
}

func main() {
	exe := flag.String("exe", `.\zzsr.exe`, "the window to check")
	out := flag.String("out", "reader-report.txt", "report")
	list := flag.Bool("list", false, "only print the steps")
	flag.Parse()
	steps, err := parse(stepsText)
	if err == nil && *list {
		for i, s := range steps {
			fmt.Printf("%2d %s: press %s. Should say: %s%q (%s)\n", i+1, s.mode, strings.Join(s.keys, " "), map[bool]string{true: "NOT "}[s.not], s.want, s.what)
		}
		return
	}
	if err == nil {
		err = drive(*exe, *out, steps)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "zzsrrun:", err)
		os.Exit(1)
	}
}
