// Command zzsrrun is a throwaway check of a screen reader with zzsr's
// windows. It presses the keys of probe.txt in the native window and in
// radgo's, once per RADGO_TRY variant, and notes what Narrator says. With
// -old it presses the keys of steps.txt instead and compares. Not for
// merging.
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

//go:embed probe.txt
var probeText string

// run is one window and the steps to take in it.
type run struct {
	label, mode string
	try         string // RADGO_TRY for the window; "" leaves it unset
	steps       []step
}

// runs is what there is to do: the probe, or the old steps.
func runs(old bool) ([]run, error) {
	if old {
		steps, err := parse(stepsText)
		var rs []run
		for _, mode := range []string{"controls", "terminal"} {
			r := run{label: mode, mode: mode}
			for _, s := range steps {
				if s.mode == mode {
					r.steps = append(r.steps, s)
				}
			}
			rs = append(rs, r)
		}
		return rs, err
	}
	steps, err := parse(probeText)
	rs := []run{{label: "native", mode: "native", steps: steps}}
	for _, try := range []string{"", "sel", "focus", "lct"} {
		label := "radgo " + try
		if try == "" {
			label = "radgo base"
		}
		rs = append(rs, run{label, "probe", try, steps})
	}
	return rs, err
}

// childEnv is env with RADGO_TRY set to try, or unset when try is "".
// Windows' variable names have no case.
func childEnv(env []string, try string) []string {
	var out []string
	for _, e := range env {
		if name, _, _ := strings.Cut(e, "="); !strings.EqualFold(name, "RADGO_TRY") {
			out = append(out, e)
		}
	}
	if try != "" {
		out = append(out, "RADGO_TRY="+try)
	}
	return out
}

type step struct {
	n    int // its number in the file, from 1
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
		steps = append(steps, step{len(steps) + 1, f[0], strings.Fields(f[1]), time.Duration(n) * time.Second, want, not, f[3][i+2:]})
	}
	return steps, nil
}

func main() {
	exe := flag.String("exe", `.\zzsr.exe`, "the window to check")
	out := flag.String("out", "reader-report.txt", "report")
	old := flag.Bool("old", false, "the controls and terminal steps of steps.txt, not the probe")
	list := flag.Bool("list", false, "only print the steps")
	flag.Parse()
	rs, err := runs(*old)
	if err == nil && *list {
		for _, r := range rs {
			for _, s := range r.steps {
				fmt.Printf("%2d %s: press %s. ", s.n, r.label, strings.Join(s.keys, " "))
				if s.want != "" {
					fmt.Printf("Should say: %s%q ", map[bool]string{true: "NOT "}[s.not], s.want)
				}
				fmt.Printf("(%s)\n", s.what)
			}
		}
		return
	}
	if err == nil {
		err = drive(*exe, *out, rs)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "zzsrrun:", err)
		os.Exit(1)
	}
}
