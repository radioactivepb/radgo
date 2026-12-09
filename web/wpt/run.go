package wpt

import (
	"context"
	"io/fs"
	"testing"
	"time"
)

// UpdateEnv is the environment variable that turns on update mode. With
// RADLIB_WPT_UPDATE=1, a Run does not fail the Go test on unexpected
// results; it rewrites its expectation file to match them when the test
// ends. It is an environment variable, not a flag, so that
// "go test ./..." works across packages that do not all import wpt.
const UpdateEnv = "RADLIB_WPT_UPDATE"

// ArtifactsEnv names a directory where a failing reftest writes the
// test, reference and DiffImage as PNG files. Unset means none.
const ArtifactsEnv = "RADLIB_WPT_ARTIFACTS"

// Suite is a vendored WPT subset: its pin, its manifest and its files.
// It is read-only and safe for concurrent use.
type Suite struct {
	FS       fs.FS // subset root: WPT.pin, LICENSE.md, MANIFEST.json, files
	Pin      *Pin
	Manifest *Manifest
	Limits   Limits
}

// OpenSuite opens the subset rooted at the directory dir, normally
// "testdata/wpt". It is LoadSuite(os.DirFS(dir), lim).
func OpenSuite(dir string, lim Limits) (*Suite, error) {
	panic(unimplemented)
}

// LoadSuite reads WPT.pin and MANIFEST.json from fsys. It does not hash
// the tree; call Verify for that. It returns the errors of ReadPin and
// ReadManifest, and an error wrapping fs.ErrNotExist when either file is
// missing. A zero lim means DefaultLimits.
func LoadSuite(fsys fs.FS, lim Limits) (*Suite, error) {
	panic(unimplemented)
}

// Verify checks the vendored files against the pin's tree hash (see
// Pin.Verify). A consumer calls it from one test, so that a hand edit of
// vendored WPT files fails CI.
func (s *Suite) Verify() error {
	panic(unimplemented)
}

// ReadFile reads a vendored file by its WPT path ("/url/resources/x.json"
// or "url/resources/x.json"). It returns ErrLimit for a file over
// Limits.MaxFileBytes and fs.ErrNotExist for one not vendored.
func (s *Suite) ReadFile(path string) ([]byte, error) {
	panic(unimplemented)
}

// ReadJSON decodes a vendored JSON resource such as
// "/url/resources/urltestdata.json" into v. It returns ErrLimit over
// Limits.MaxJSONBytes and the encoding/json error for bad JSON.
// Duplicate keys and unknown fields are accepted, as WPT's own loaders do.
func (s *Suite) ReadJSON(path string, v any) error {
	panic(unimplemented)
}

// RunOptions configures NewRun.
type RunOptions struct {
	// Name labels the run in messages and in the header written in update
	// mode ("web/fetch, CPU", "radui GPU").
	Name string
	// TimeoutMultiplier scales Item.Timeout for slow builds (-race);
	// values below 1 mean 1.
	TimeoutMultiplier float64
	// Parallel runs WPT tests as parallel Go subtests.
	Parallel bool
}

// Run is one Go test's pass over a Suite, judged by one expectation
// file. It records an outcome per test and subtest, compares it with the
// expectation, and at the end of the Go test (t.Cleanup) checks for stale
// entries and, in update mode, rewrites the file.
//
// Failing the Go test:
//   - result not pass, expectation pass (explicit or missing): t.Errorf
//     "unexpected FAIL"; the message includes the failure text.
//   - result pass, expectation fail: t.Errorf "unexpected pass"; the
//     entry must be removed.
//   - stale entry: an entry whose test is not in the manifest, or whose
//     subtest was not reported by a test that ran. Entries for tests the
//     run did not reach (go test -run, Filter) are left alone.
//
// Skip entries are never run and reported with t.Skip. Methods are safe
// for concurrent use by parallel subtests.
type Run struct {
	t      *testing.T
	suite  *Suite
	path   string
	expect *Expectations
	opts   RunOptions
}

// NewRun reads the expectation file at path (a missing file is an empty
// set: every test must pass) and registers a cleanup on t that reports
// stale entries and, when UpdateEnv is set, writes the file atomically
// (temporary file and rename) with tests sorted. It calls t.Fatal if the
// file is malformed. path is an OS path relative to the package, for
// example "testdata/wpt-expect.txt"; radui-go keeps its own file for the
// same subset.
func NewRun(t *testing.T, s *Suite, path string, opts RunOptions) *Run {
	panic(unimplemented)
}

// Update reports whether update mode is on (UpdateEnv is "1").
func Update() bool {
	panic(unimplemented)
}

// Reftests runs the reftest items of the manifest, one Go subtest per
// item named by its URL. A test passes when, for its references:
//   - at least one Match reference (if any) is equal to it under the
//     applicable Fuzzy, and that reference's own references pass in turn
//     (a chain); and
//   - no Mismatch reference is equal to it.
//
// Each image is rendered once per Run and cached by URL. A chain deeper
// than Limits.MaxRefDepth or looping is ResultError wrapping
// ErrRefCycle. A render over Limits.MaxImagePixels, or of the wrong size,
// is ResultError.
func (r *Run) Reftests(ctx context.Context, ren Renderer, opts ReftestOptions) {
	panic(unimplemented)
}

// Testharness runs a testharness.js test transcribed into Go. test is the
// test URL as in the manifest; if the manifest has no such item, the Go
// test fails (the transcription has gone stale). Each Subtest runs as a Go
// subtest named after it, in order, and its result is judged against the
// (test, Subtest.Name) expectation. The test-level result is ResultPass
// unless a subtest panics with something other than an Assert failure,
// which is ResultError and stops the remaining subtests (NOTRUN).
func (r *Run) Testharness(test string, subtests ...Subtest) {
	panic(unimplemented)
}

// Scripts runs real testharness.js tests through e, for the testharness
// items filter selects (nil: all whose globals e supports). Results map
// to the same expectation entries as Testharness, so a transcribed test
// can later be replaced by the real one without touching the file. Each
// test gets its Item.Timeout scaled by TimeoutMultiplier; exceeding it is
// ResultTimeout for the harness and NOTRUN for unfinished subtests.
func (r *Run) Scripts(ctx context.Context, e Engine, filter func(*Item) bool) {
	panic(unimplemented)
}

// Record reports a result computed by the caller, for tests that do not
// fit Reftests, Testharness or Scripts (crashtests, decoder checks). It
// judges the result against the expectation and returns false, after
// t.Errorf on the run's t, if they disagree. msg explains a failure and is
// used as the reason in update mode. sub is false for a test-level result.
func (r *Run) Record(test, subtest string, sub bool, res Result, msg string) bool {
	panic(unimplemented)
}

// Subtest is one testharness subtest written in Go. Name is the exact
// WPT subtest name (the first argument of test() in the .js file, or the
// generated name of a data-driven test), since it is the expectation key.
type Subtest struct {
	Name string
	Func func(a *Assert)
}

// Assert is the Go side of testharness.js asserts for one subtest. A
// failed assert records the message and stops the subtest (like
// testharness.js, unlike t.Errorf), by panicking with a private value
// that Testharness recovers. Use Assert only from the goroutine running
// the subtest.
type Assert struct {
	t   *testing.T
	msg string
	res Result
}

// T returns the testing.T of the Go subtest, for logging and t.TempDir.
// Do not call its Fail methods: the outcome must go through Assert.
func (a *Assert) T() *testing.T { return a.t }

// Equal is assert_equals: got and want must be the same value. For
// float64 and float32 that is SameValue (NaN equals NaN, +0 differs from
// -0); otherwise ==. Mismatched dynamic types fail. desc is appended to
// the failure message as testharness.js does.
func (a *Assert) Equal(got, want any, desc string) {
	panic(unimplemented)
}

// NotEqual is assert_not_equals.
func (a *Assert) NotEqual(got, notWant any, desc string) {
	panic(unimplemented)
}

// True is assert_true.
func (a *Assert) True(v bool, desc string) { panic(unimplemented) }

// False is assert_false.
func (a *Assert) False(v bool, desc string) { panic(unimplemented) }

// ApproxEqual is assert_approx_equals: |got-want| <= eps.
func (a *Assert) ApproxEqual(got, want, eps float64, desc string) {
	panic(unimplemented)
}

// ArrayEqual is assert_array_equals on slices compared element-wise with
// Equal's rules. got and want must be slices; anything else fails.
func (a *Assert) ArrayEqual(got, want any, desc string) {
	panic(unimplemented)
}

// Throws is the Go form of assert_throws_dom and assert_throws_js: f
// must return an error matching target by errors.Is. A nil error or a
// different one fails.
func (a *Assert) Throws(target error, f func() error, desc string) {
	panic(unimplemented)
}

// Unreached is assert_unreached: it always fails.
func (a *Assert) Unreached(desc string) { panic(unimplemented) }

// Precondition is assert_implements_optional: if ok is false the subtest
// stops with ResultPreconditionFailed, which counts as not passing.
func (a *Assert) Precondition(ok bool, desc string) { panic(unimplemented) }

// Engine runs real testharness.js tests. The JavaScript engine
// (script/js, not yet written) implements it; its DOM and fetch bindings
// load the test from the Suite or from a server.Target.
type Engine interface {
	// Globals reports the global scopes the engine can run: "window",
	// "dedicatedworker", "jsshell" and so on, as in .any.js META lines.
	Globals() []string
	// RunTestharness loads req.URL, runs testharness.js to completion or
	// timeout, and returns its results. An error means the engine could
	// not run the test at all (ResultError for the harness). It must
	// honour ctx, whose deadline is the test timeout.
	RunTestharness(ctx context.Context, req ScriptRequest) (HarnessResult, error)
}

// ScriptRequest asks an Engine to run one testharness test.
type ScriptRequest struct {
	Item    *Item
	URL     string // Item.URL; resolve against BaseURL when one is set
	FS      fs.FS  // subset root, for engines that load from files
	BaseURL string // "http://web-platform.test:8000" when a server is used, else ""
	Timeout time.Duration
}

// HarnessResult is what testharness.js reports at completion: the
// harness status and one result per subtest, in order.
type HarnessResult struct {
	Status   Result // ResultPass (OK), ResultError or ResultTimeout
	Message  string
	Subtests []SubtestResult
}

// SubtestResult is one subtest's result from testharness.js.
type SubtestResult struct {
	Name    string
	Result  Result
	Message string
}
