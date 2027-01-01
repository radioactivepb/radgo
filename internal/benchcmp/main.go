// Command benchcmp compares two files of "go test -bench -benchmem" output,
// one from the base tree and one from the head tree, whose runs were
// interleaved: run i of a benchmark in one file goes with run i in the other.
// scripts/bench.sh makes the files; docs/benchmarks.md explains the rules.
//
// Usage:
//
//	go run ./internal/benchcmp [flags] base.txt head.txt
//
// Allocations are the strict gate. A benchmark fails when every head run
// allocates more objects than every base run and the median grew by more than
// 0.5%. Time fails only when the median of the paired head/base ratios is
// above -fail and a Wilcoxon signed-rank test gives p < 0.01; above -warn
// with p < 0.05 it is a warning, as are more bytes per operation.
//
// It exits 1 on a failure and 2 when it cannot compare.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// minRuns is the fewest pairs with which p < 0.01 can happen.
const minRuns = 8

type series struct{ ns, bytes, allocs []float64 }

var procs = regexp.MustCompile(`-\d+$`)

// parse reads benchmark lines, keyed by "package name". order lists the keys
// as they first appear.
func parse(in io.Reader) (set map[string]*series, order []string, err error) {
	set = map[string]*series{}
	pkg := ""
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if p, ok := strings.CutPrefix(line, "pkg: "); ok {
			pkg = p[strings.LastIndex(p, "/radgo/")+1:]
			pkg = strings.TrimPrefix(pkg, "radgo/")
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasPrefix(f[0], "Benchmark") {
			continue
		}
		key := pkg + " " + procs.ReplaceAllString(strings.TrimPrefix(f[0], "Benchmark"), "")
		s := set[key]
		if s == nil {
			s = &series{}
		}
		// f[1] is the iteration count; value and unit pairs follow.
		for i := 2; i+1 < len(f); i += 2 {
			v, err := strconv.ParseFloat(f[i], 64)
			if err != nil {
				return nil, nil, fmt.Errorf("bad value in %q", line)
			}
			switch f[i+1] {
			case "ns/op":
				s.ns = append(s.ns, v)
			case "B/op":
				s.bytes = append(s.bytes, v)
			case "allocs/op":
				s.allocs = append(s.allocs, v)
			}
		}
		if set[key] == nil && len(s.ns) > 0 {
			set[key] = s
			order = append(order, key)
		}
	}
	return set, order, sc.Err()
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(v))
	return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
}

// signedRank returns the exact two-sided p of the Wilcoxon signed-rank test
// for the differences d. Zeros are dropped and tied sizes share their rank.
func signedRank(d []float64) float64 {
	var v []float64
	for _, x := range d {
		if x != 0 {
			v = append(v, x)
		}
	}
	slices.SortFunc(v, func(a, b float64) int {
		switch a, b = math.Abs(a), math.Abs(b); {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	})
	// Ranks are doubled, so that shared ranks stay whole numbers.
	ranks := make([]int, len(v))
	total, plus := 0, 0
	for i := 0; i < len(v); {
		j := i + 1
		for j < len(v) && math.Abs(v[j]) == math.Abs(v[i]) {
			j++
		}
		for k := i; k < j; k++ {
			ranks[k] = i + j + 1
			total += ranks[k]
			if v[k] > 0 {
				plus += ranks[k]
			}
		}
		i = j
	}
	// ways[s] counts the sign choices whose positive ranks add up to s.
	ways := make([]float64, total+1)
	ways[0] = 1
	for _, r := range ranks {
		for s := total; s >= r; s-- {
			ways[s] += ways[s-r]
		}
	}
	low := min(plus, total-plus)
	tail := 0.0
	for s := 0; s <= low; s++ {
		tail += ways[s]
	}
	return min(1, 2*tail/math.Pow(2, float64(len(ranks))))
}

// grew reports that every head value is above every base value and that the
// median grew by more than rel of the base median.
func grew(base, head []float64, rel float64) bool {
	if len(base) == 0 || len(head) == 0 {
		return false
	}
	return slices.Min(head) > slices.Max(base) && median(head)-median(base) > rel*median(base)
}

type options struct {
	fail, warn float64
	allow      *regexp.Regexp
}

// compare writes a report to w and returns the number of failures and of
// benchmarks it could compare.
func compare(w io.Writer, base, head map[string]*series, order []string, o options) (failed, compared int) {
	for _, key := range order {
		h, b := head[key], base[key]
		if b == nil {
			fmt.Fprintf(w, "new      %s\n", key)
			continue
		}
		compared++
		n := min(len(b.ns), len(h.ns))
		ratios := make([]float64, n)
		logs := make([]float64, n)
		for i := range n {
			ratios[i] = h.ns[i] / b.ns[i]
			logs[i] = math.Log(ratios[i])
		}
		change, p := median(ratios)-1, signedRank(logs)
		var bad, odd []string
		if grew(b.allocs, h.allocs, 0.005) {
			bad = append(bad, fmt.Sprintf("allocs/op %g -> %g", median(b.allocs), median(h.allocs)))
		}
		switch {
		case change > o.fail && p < 0.01:
			bad = append(bad, fmt.Sprintf("time/op +%.0f%% (p=%.3f)", 100*change, p))
		case change > o.warn && p < 0.05:
			odd = append(odd, fmt.Sprintf("time/op +%.0f%% (p=%.3f)", 100*change, p))
		}
		if grew(b.bytes, h.bytes, 0.10) && median(h.bytes)-median(b.bytes) > 64 {
			odd = append(odd, fmt.Sprintf("B/op %g -> %g", median(b.bytes), median(h.bytes)))
		}
		state, notes := "ok", odd
		switch {
		case len(bad) > 0 && o.allow != nil && o.allow.MatchString(key):
			state, notes = "allowed", append(bad, odd...)
		case len(bad) > 0:
			state, notes = "FAIL", append(bad, odd...)
			failed++
		case len(odd) > 0:
			state = "warn"
		}
		fmt.Fprintf(w, "%-8s %-70s time %+6.1f%% p=%.3f n=%d allocs %g -> %g", state, key, 100*change, p, n, median(b.allocs), median(h.allocs))
		if len(notes) > 0 {
			fmt.Fprintf(w, "  [%s]", strings.Join(notes, "; "))
		}
		fmt.Fprintln(w)
		if n < minRuns {
			fmt.Fprintf(w, "         %s: %d runs are too few to judge time (need %d)\n", key, n, minRuns)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(base)) {
		if head[key] == nil {
			fmt.Fprintf(w, "gone     %s\n", key)
		}
	}
	return failed, compared
}

func load(path string) (map[string]*series, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	return parse(f)
}

func run(args []string, w io.Writer) int {
	fs := flag.NewFlagSet("benchcmp", flag.ContinueOnError)
	fail := fs.Float64("fail", 30, "percent of time/op growth that fails")
	warn := fs.Float64("warn", 10, "percent of time/op growth that warns")
	allow := fs.String("allow", "", "regexp of benchmarks whose regression is expected")
	if fs.Parse(args) != nil || fs.NArg() != 2 {
		fmt.Fprintln(w, "usage: benchcmp [flags] base.txt head.txt")
		return 2
	}
	o := options{fail: *fail / 100, warn: *warn / 100}
	if *allow != "" {
		re, err := regexp.Compile(*allow)
		if err != nil {
			fmt.Fprintln(w, "benchcmp:", err)
			return 2
		}
		o.allow = re
	}
	base, _, err := load(fs.Arg(0))
	var head map[string]*series
	var order []string
	if err == nil {
		head, order, err = load(fs.Arg(1))
	}
	if err != nil {
		fmt.Fprintln(w, "benchcmp:", err)
		return 2
	}
	failed, compared := compare(w, base, head, order, o)
	if len(head) == 0 || compared == 0 && len(base) > 0 {
		fmt.Fprintln(w, "benchcmp: no benchmark is in both files")
		return 2
	}
	fmt.Fprintf(w, "%d compared, %d failed\n", compared, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }
