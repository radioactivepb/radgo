// Command wptimport copies a pinned subset of web-platform-tests into a
// package's testdata and writes its WPT.pin, LICENSE.md and trimmed
// MANIFEST.json.
//
// Usage:
//
//	go run git.radon.win/radon/radlib-go/web/wpt/cmd/wptimport \
//	    -wpt ~/src/wpt -manifest ~/src/wpt/MANIFEST.json \
//	    -out testdata/wpt [-exclude path]... path...
//
//	go run git.radon.win/radon/radlib-go/web/wpt/cmd/wptimport \
//	    -wpt ~/src/wpt -manifest ~/src/wpt/MANIFEST.json \
//	    -out testdata/wpt -repin
//
// -wpt is a clean git checkout of web-platform-tests at the commit to pin
// (the tool runs "git rev-parse HEAD" and "git status --porcelain" and
// refuses a dirty tree). -manifest is the MANIFEST.json for that commit,
// from "./wpt manifest" or the release asset published for the commit;
// this tool does not generate one, since that needs Python.
//
// The paths are WPT-relative files or directories. The tool copies them,
// every file the manifest says their tests reference (reference files,
// recursively), the files named by testharness META script lines and
// .headers sidecars, and LICENSE.md. It writes a manifest trimmed to the
// copied items. With -repin it re-imports the Paths and Exclude of the
// existing WPT.pin at the checkout's commit, which is how a subset is
// moved to a newer WPT. -check only verifies that -out matches its pin
// (tree hash) and exits 1 if not.
//
// It deletes files under -out that are no longer part of the subset, and
// never writes outside -out. It does not touch expectation files: run the
// tests with RADLIB_WPT_UPDATE=1 after an import.
//
// Experimental: part of the web/wpt sketch; not implemented yet.
package main

import (
	"flag"
	"fmt"
	"os"
)

type stringsFlag []string

func (s *stringsFlag) String() string     { return fmt.Sprint(*s) }
func (s *stringsFlag) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	var exclude stringsFlag
	wpt := flag.String("wpt", "", "clean web-platform-tests checkout at the commit to pin")
	manifest := flag.String("manifest", "", "MANIFEST.json for that commit")
	out := flag.String("out", "testdata/wpt", "subset root to write")
	repin := flag.Bool("repin", false, "re-import the paths of the existing WPT.pin")
	check := flag.Bool("check", false, "only verify -out against its WPT.pin")
	flag.Var(&exclude, "exclude", "WPT path to leave out (repeatable)")
	flag.Parse()
	_, _, _, _, _ = wpt, manifest, out, repin, check
	fmt.Fprintln(os.Stderr, "wptimport: unimplemented (API sketch)")
	os.Exit(2)
}
