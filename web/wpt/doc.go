// Package wpt is a harness for running web-platform-tests (WPT) from Go
// tests. It reads a pinned, vendored subset of WPT (a pin file, a trimmed
// MANIFEST.json and the test files), runs reftests through a Renderer
// and testharness-style tests transcribed into Go, and checks the
// outcomes against a text expectation file that lists every known
// failure and skip with a reason.
//
// The parts:
//
//   - Pin and ReadPin: the WPT.pin file that records the WPT commit, the
//     imported paths, the license and a hash of the vendored tree.
//     cmd/wptimport writes it.
//   - Manifest and ReadManifest: WPT's MANIFEST.json (version 8), as
//     trimmed by cmd/wptimport.
//   - Expectations and ParseExpectations: the expectation file format.
//   - Suite and Run: a vendored subset opened for one Go test, and one
//     run of it against one expectation file. A Run fails the Go test on
//     any outcome that differs from its expectation, including an
//     unexpected pass, and on stale entries.
//   - Renderer, Compare and Fuzzy: reftest comparison with WPT's fuzzy
//     annotations, match and mismatch references and reference chains.
//   - Subtest and Assert: testharness.js tests transcribed into Go, one
//     testing.T subtest per WPT subtest, named as in WPT.
//   - Engine: the hook a JavaScript engine implements to run real
//     testharness.js tests against the same expectation files.
//
// Subpackage server is a hermetic Go stand-in for wptserve. See DESIGN.md
// for the formats and flows.
//
// Setting RADLIB_WPT_UPDATE=1 makes a Run rewrite its expectation file
// from the observed outcomes instead of failing.
//
// # Status
//
// Experimental: an API sketch. Most functions panic with "unimplemented".
// The API will change as web/fetch, web/layout and the JavaScript engine
// start to use it.
package wpt
