// Command wptimport copies a pinned subset of web-platform-tests into a
// package's testdata and writes its WPT.pin, LICENSE.md and trimmed
// MANIFEST.json. It is the only supported way to add or refresh WPT
// files; never edit files under testdata/wpt by hand (Suite.Verify fails).
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// Usage:
//
//	go run git.radon.win/radon/radlib-go/v2/internal/sketch/web/wpt/cmd/wptimport \
//	    -wpt ~/src/wpt -manifest ~/src/wpt/MANIFEST.json \
//	    -out testdata/wpt [-exclude path]... [-extract name]... path...
//
//	go run git.radon.win/radon/radlib-go/v2/internal/sketch/web/wpt/cmd/wptimport \
//	    -wpt ~/src/wpt -manifest ~/src/wpt/MANIFEST.json \
//	    -out testdata/wpt -repin
//
//	go run git.radon.win/radon/radlib-go/v2/internal/sketch/web/wpt/cmd/wptimport \
//	    -out testdata/wpt -check
//
// -wpt is a clean git checkout of web-platform-tests at the commit to pin
// (the tool runs "git rev-parse HEAD" and "git status --porcelain" and
// refuses a dirty tree). -manifest is the MANIFEST.json for that commit,
// from "./wpt manifest" or the release asset published for the commit;
// this tool does not generate one, since that needs Python. The upstream
// manifest is streamed, not loaded whole.
//
// The paths are WPT-relative files or directories. The tool copies them,
// every reference file and support file their tests name (through the
// manifest, META script lines and .headers sidecars), and LICENSE.md,
// then writes a manifest trimmed to the copied items. With -repin it
// re-imports the Paths, Exclude and extractors of the existing WPT.pin at
// the checkout's commit. -check only verifies -out against its pin and
// exits 1 if they differ.
//
// It refuses, before writing anything:
//   - a path a Go module zip rejects (golang.org/x/mod/module.CheckFilePath
//     rules, re-implemented) or two paths equal under case folding;
//   - a directory with its own license (a LICENSE*, COPYING* or README
//     licence notice, and the known ones: fonts/, resources/webidl2/)
//     unless the existing pin lists it as license-extra, or
//     -license-extra dir=SPDX:file is given;
//   - a subset over 32 MiB in total (-max-bytes raises it), since every
//     user of the module downloads it.
//
// -extract name runs an extractor on the copied files and records its
// output as a "derived" pin line. "security-features" pulls the
// TestCase([...]) scenario JSON out of the generated referrer-policy,
// mixed-content, upgrade-insecure-requests and content-security-policy
// gen/ pages into <page>.scenarios.json. "js-literal" pulls a named
// JSON-compatible array literal out of a .js data file (such as
// dom/nodes/Document-createElementNS.js) into <file>.json.
//
// It deletes files under -out that are no longer part of the subset,
// never writes outside -out, and checks that the module's .gitattributes
// marks testdata/wpt/** as -text. It does not touch expectation files:
// run the tests with RADLIB_WPT_UPDATE=1 after an import.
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
	var extract, licenseExtra stringsFlag
	flag.Var(&exclude, "exclude", "WPT path to leave out (repeatable)")
	flag.Var(&extract, "extract", "extractor to run: security-features, js-literal (repeatable)")
	flag.Var(&licenseExtra, "license-extra", "dir=SPDX:file for a directory under its own license (repeatable)")
	maxBytes := flag.Int64("max-bytes", 32<<20, "largest allowed subset in bytes")
	flag.Parse()
	_, _, _, _, _, _ = wpt, manifest, out, repin, check, maxBytes
	fmt.Fprintln(os.Stderr, "wptimport: unimplemented (API sketch)")
	os.Exit(2)
}
