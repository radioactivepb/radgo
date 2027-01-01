// Command apiindex makes the searchable index of radgo's public API from
// the source and its doc comments, and searches it.
//
//	go run ./internal/apiindex                   # write the index
//	go run ./internal/apiindex -check            # fail if it is out of date
//	go run ./internal/apiindex -q "play sound"   # search, writing nothing
//
// It writes llms.txt (the short entry point), docs/api/packages.md (a line
// for each package) and docs/api/symbols (names and signatures, a file for
// each folder). Platforms are those of internal/platforms. It reads syntax
// only, so methods promoted through an embedded field are not listed under
// the outer type.
package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "apiindex:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	f := flag.NewFlagSet("apiindex", flag.ContinueOnError)
	dir := f.String("dir", ".", "module root")
	check := f.Bool("check", false, "write nothing; fail if a file is out of date")
	query := f.String("q", "", "search the API for these words")
	n := f.Int("n", 15, "most results of -q")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	pkgs, err := load(*dir)
	if err != nil {
		return err
	}
	if len(pkgs) == 0 {
		return fmt.Errorf("no packages: run it at the module root, or give -dir")
	}
	if *query != "" {
		hits := search(pkgs, *query)
		if len(hits) == 0 {
			return fmt.Errorf("nothing matches %q", *query)
		}
		total := len(hits)
		if total > *n && *n >= 0 {
			hits = hits[:*n]
		}
		for _, h := range hits {
			fmt.Fprint(out, format(h))
		}
		if total > len(hits) {
			fmt.Fprintf(out, "%d more: add a word, or raise -n\n", total-len(hits))
		}
		return nil
	}
	files := render(pkgs)
	stale, err := outdated(*dir, files)
	if err != nil {
		return err
	}
	if *check {
		if len(stale) > 0 {
			return fmt.Errorf("out of date: %s\nrun: go run ./internal/apiindex", strings.Join(stale, ", "))
		}
		return nil
	}
	for _, name := range stale {
		full := filepath.Join(*dir, filepath.FromSlash(name))
		text, ok := files[name]
		if !ok {
			if err := os.Remove(full); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// outdated returns the files that differ from what is generated, and the
// symbol files that are generated no longer.
func outdated(dir string, files map[string]string) ([]string, error) {
	var stale []string
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		// A checkout may have turned the line ends into CRLF.
		if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			stale = append(stale, name)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(symbolsDir)))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		name := symbolsDir + "/" + e.Name()
		if _, ok := files[name]; !ok && e.Type()&fs.ModeType == 0 {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	return stale, nil
}
