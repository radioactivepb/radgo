// Package wpt runs web-platform-tests (WPT) from Go tests. It is for
// tests only: import it from _test.go files, never from production code.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// WPT is the shared conformance suite of the web platform
// (github.com/web-platform-tests/wpt, BSD-3-Clause). A package that
// implements part of the platform (URL parsing, fetch, CSP, DOM, layout,
// image decoding) copies the WPT files it needs into its testdata at a
// pinned upstream commit and runs them with this package. Results are
// judged against a small text file that lists every known failure with a
// reason, so the Go test fails on any change: a new failure, and also a
// test that starts passing (so the file is kept honest).
//
// # When to use it
//
// Use it when the tests you want already exist in WPT: data files
// (urltestdata.json), testharness.js tests whose logic you transcribe
// into Go, reftests you can render, and later testharness.js tests run
// by the JavaScript engine. Do not use it for your own unit tests, for
// other suites (test262, html5lib-tests outside WPT, bmpsuite), or for
// golden images that are not WPT reftests.
//
// # Quick start: a WPT-backed test in five steps
//
//  1. Import the WPT files (needs a WPT checkout and its MANIFEST.json):
//
//     go run git.radon.win/radon/radgo/radlib/internal/sketch/web/wpt/cmd/wptimport \
//     -wpt ~/src/wpt -manifest ~/src/wpt/MANIFEST.json \
//     -out testdata/wpt url/resources url/url-constructor.any.js
//
//     This writes testdata/wpt/ with WPT.pin (the commit), LICENSE.md,
//     a trimmed MANIFEST.json and the files at their WPT paths.
//
//  2. Write the test (see the package Example): open the subset with
//     OpenSuite, start a Run with NewRun naming an expectation file
//     such as "testdata/wpt-expect.txt", and call Run.Testharness with
//     one Subtest per WPT subtest (or Run.Reftests with a Renderer).
//
//  3. Run it once in update mode to record today's failures:
//
//     RADLIB_WPT_UPDATE=1 go test -run TestWPT .
//
//  4. Edit testdata/wpt-expect.txt: replace every "new: ..." reason with
//     the real one. A normal run fails while any "new:" reason remains.
//
//  5. Commit testdata/wpt and the expectation file. From now on
//     "go test" fails if any result differs from the file.
//
// # Concepts
//
//   - Test URL: a test's path in WPT with a leading "/" and any variant
//     query ("/url/url-constructor.any.html?include=file"). It is the key
//     of everything: manifest items, expectation lines, Go subtest names
//     (without the leading "/").
//   - Subtest: one test() inside a testharness.js file, named by WPT.
//   - Result and Expect: what happened (wptrunner's statuses) and what
//     the expectation file says should happen.
//   - Reftest: a test page that must render the same as (or different
//     from) a reference page, within a fuzzy tolerance.
//
// The file formats (WPT.pin, the trimmed manifest, the expectation file)
// are specified in DESIGN.md next to this file.
//
// # Status
//
// Experimental: an API sketch. Most functions panic with "unimplemented";
// Fuzzy, Range, Expect.Matches, Timeout.Duration, Assert.T,
// RendererFunc.Render, SyntaxError.Error and Unwrap, and the String
// methods work. The API will change as web/fetch, web/csp, web/dom,
// web/layout and the JavaScript engine start to use it.
package wpt
