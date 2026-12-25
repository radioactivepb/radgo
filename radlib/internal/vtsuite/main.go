package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
)

// result is how a test went.
type result string

const (
	pass result = "pass"
	fail result = "fails"
	// skipped is a test that did not run.
	skipped result = "skipped"
	// xtermFails is one that xterm itself fails, or only passes with one of
	// its options.
	xtermFails result = "fails, as in xterm"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage)
		flag.PrintDefaults()
	}
	run := flag.String("run", "", "only the tests whose names match this regular `expression`")
	verbose := flag.Bool("v", false, "say what differs in each test that isn't as in the original")
	flag.Parse()
	if err := command(flag.Args(), *run, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, "vtsuite:", err)
		os.Exit(1)
	}
}

const usage = `usage: vtsuite [flags] esctest DIR       run esctest2, checked out in DIR
       vtsuite [flags] kitty FILE        play what record_kitty.py has written
       vtsuite [flags] pages VTTEST FILE write the pages of the program VTTEST
       vtsuite [flags] vttest FILE       compare with what record_xterm.py has written
`

func command(args []string, run string, verbose bool) error {
	only, err := regexp.Compile(run)
	if err != nil {
		return err
	}
	var (
		all map[string]result
		why map[string]string
	)
	switch {
	case len(args) == 2 && args[0] == "esctest":
		all, err = runEsctest(args[1], run, verbose)
	case len(args) == 2 && args[0] == "kitty":
		all, why, err = playKitty(args[1])
	case len(args) == 3 && args[0] == "pages":
		pages, err := runVttest(args[1], only)
		if err != nil {
			return err
		}
		fmt.Println(len(pages), "pages")
		return writePages(args[2], pages)
	case len(args) == 2 && args[0] == "vttest":
		var pages []vtPage
		pages, err = readPages(args[1])
		all, why = comparePages(pages)
	default:
		flag.Usage()
		return fmt.Errorf("what to do?")
	}
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return fmt.Errorf("no test has run")
	}
	for _, name := range slices.Sorted(maps.Keys(why)) {
		if verbose && only.MatchString(name) {
			fmt.Printf("%s: %s\n", name, why[name])
		}
	}
	known, err := readResults(args[0])
	if err != nil {
		return err
	}
	same := 0
	for _, r := range all {
		if r == pass {
			same++
		}
	}
	fmt.Printf("%d of %d are as they should be\n", same, len(all))
	if changed := known.compare(all, only); len(changed) > 0 {
		for _, c := range changed {
			fmt.Println(c)
		}
		return fmt.Errorf("%d are not as in testdata/%s.txt", len(changed), args[0])
	}
	return nil
}
