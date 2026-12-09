package wpt

import (
	"context"
	"io/fs"
	"testing"
	"time"
)

// UpdateEnv is the environment variable that turns on update mode. With
// RADLIB_WPT_UPDATE=1, a Run does not judge results as they come; when the
// Go test ends it rewrites its expectation file to match them and, if the
// file changed, fails the Go test once with a summary, so an update never
// passes silently. It is an environment variable, not a flag, so that
// "go test ./..." works across packages that do not all import wpt.
const UpdateEnv = "RADLIB_WPT_UPDATE"

// ArtifactsEnv names a directory where a failing reftest writes the
// test, reference and difference images as PNG files. Unset means none.
const ArtifactsEnv = "RADLIB_WPT_ARTIFACTS"

// Suite is a vendored WPT subset: its pin, its manifest and its files.
// It is read-only and safe for concurrent use; open it once per test
// binary (for example in TestMain or a sync.OnceValue) and share it. It
// holds no open files, so it needs no Close. The zero Suite has no FS and
// every method returns an error.
type Suite struct {
	FS       fs.FS     // subset root: WPT.pin, LICENSE.md, MANIFEST.json, files
	Pin      *Pin      // the parsed WPT.pin
	Manifest *Manifest // the parsed trimmed manifest
	Limits   Limits    // limits used by ReadFile, ReadJSON and Runs on this Suite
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

// Verify checks the vendored files against the pin (see Pin.Verify). A
// consumer calls it from one test, so that a hand edit of vendored WPT
// files fails CI.
func (s *Suite) Verify() error {
	panic(unimplemented)
}

// ReadFile reads a vendored file by its WPT path ("/url/resources/x.json"
// or "url/resources/x.json"). It returns an error wrapping ErrLimit for a
// file over Limits.MaxFileBytes and fs.ErrNotExist for one not vendored.
func (s *Suite) ReadFile(path string) ([]byte, error) {
	panic(unimplemented)
}

// ReadJSON decodes a vendored JSON resource such as
// "/url/resources/urltestdata.json" into v. It returns an error wrapping
// ErrLimit over Limits.MaxJSONBytes and the encoding/json error for bad
// JSON. Duplicate keys and unknown fields are accepted, as WPT's own
// loaders do.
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
// file. It records a Result per Key, compares it with the expectation,
// and at the end of the Go test (t.Cleanup) checks for stale entries and,
// in update mode, rewrites the file.
//
// Go subtests are named after the test URL without its leading "/", so
// "go test -run 'TestWPT/fetch/api/basic/'" selects a directory (each
// "/" is a -run level). WPT subtests are nested one level further under
// their WPT names; the testing package rewrites spaces to "_".
//
// Failing the Go test (outside update mode):
//   - a result that does not match its expectation (Expect.Matches),
//     including an unexpected pass of a fail entry (remove the entry) and
//     any CRASH not listed as crash;
//   - ResultNone, whatever the expectation;
//   - a stale entry: its test is not in the manifest, or its subtest was
//     not reported by a test that ran. Entries for tests the run did not
//     reach (go test -run, Filter) are not judged;
//   - a reason starting "new:" on an entry the run reached (left by
//     update mode, to be replaced by a person).
//
// Skip entries are not run and reported with t.Skip. Methods are safe for
// concurrent use by parallel subtests. A Run lives as long as its Go test:
// calling a method after the test's cleanup has run panics. Use one Run
// per expectation file; two Runs on the same file in one process would
// race in update mode, so NewRun refuses the second.
type Run struct {
	t      *testing.T
	suite  *Suite
	path   string
	expect *Expectations
	opts   RunOptions
}

// NewRun reads the expectation file at path (a missing file is an empty
// set: every test must pass) and registers the cleanup described on Run.
// In update mode the cleanup writes the file atomically (temporary file
// and rename) in canonical order. It calls t.Fatal if the file is
// malformed. path is an OS path relative to the package, for example
// "testdata/wpt-expect.txt"; radui-go keeps its own file for the same
// subset.
func NewRun(t *testing.T, s *Suite, path string, opts RunOptions) *Run {
	panic(unimplemented)
}

// Reftests runs the reftest items of the manifest, one Go subtest per
// item. It follows wptrunner (ReftestTest.from_manifest and the
// RefTestImplementation depth-first search, checked at commit
// 864e30c49c13):
//
//   - Each "==" reference is an alternative. Under each alternative, and
//     directly under the test when there is no "==" reference, hangs the
//     chain of all "!=" references: X != m1, m1 != test, test != m2, and
//     so on, where X is that "==" reference or the test.
//   - The test passes if any path from the root to a leaf has every
//     comparison passing. References' own references are not followed.
//   - Each comparison uses ResolveFuzzy(left, right, rel, the test's
//     expectation-file fuzzy overrides, and the item's manifest rules
//     for edges leaving the root test only), widened by
//     ReftestOptions.Slack, then Fuzzy.Equal.
//
// Screenshots are hashed (SHA-256 of the pixels) and cached by URL and
// viewport for the Run; equal hashes compare as identical without
// touching pixels. Pixels are kept only for URLs that more than one
// remaining test references, within Limits.MaxCacheBytes (least recently
// used first out); anything evicted is rendered again when needed.
//
// Each Render gets the test's timeout in its ctx. Compare errors
// (size, opacity) and a render over Limits.MaxImagePixels are
// ResultError.
func (r *Run) Reftests(ctx context.Context, ren Renderer, opts ReftestOptions) {
	panic(unimplemented)
}

// Testharness runs a testharness.js test transcribed into Go. test is the
// test URL as in the manifest; if the manifest has no such item, the Go
// test fails (the transcription has gone stale). Each Subtest runs as a Go
// subtest, in order, judged against Key{test, Subtest.Name, KeySubtest}.
// The harness status (KeyTest) is ResultPass (OK) unless a subtest panics
// with something other than an Assert stop: that is ResultError, and the
// remaining subtests are ResultNotRun.
func (r *Run) Testharness(test string, subtests ...Subtest) {
	panic(unimplemented)
}

// Scripts runs real testharness.js tests through e, for the testharness
// items filter selects among those e's Capabilities can run (nil filter:
// all of them; the rest are not run and not judged). Results map to the
// same keys as Testharness, so a transcribed test can later be replaced
// by the real one without touching the file. Each test gets its
// Item.Timeout scaled by TimeoutMultiplier in ctx. net, when non-nil, is
// passed on in ScriptRequest.
func (r *Run) Scripts(ctx context.Context, e Engine, net Network, baseURL string, filter func(*Item) bool) {
	panic(unimplemented)
}

// Record reports a result computed by the caller, for tests that do not
// fit Reftests, Testharness or Scripts (crashtests, decoder checks). The
// Key's test must be in the manifest, else Record fails the Go test. It
// judges res against the expectation and returns false, after t.Errorf
// on the run's t, if they disagree. msg explains a failure and becomes
// the "new:" reason in update mode.
func (r *Run) Record(k Key, res Result, msg string) bool {
	panic(unimplemented)
}

// Subtest is one testharness subtest written in Go. Name is the exact
// WPT subtest name (the first argument of test() in the .js file, or the
// generated name of a data-driven test), since it is the expectation key.
type Subtest struct {
	Name string          // exact WPT subtest name
	Func func(a *Assert) // the subtest body; a is valid only during the call
}

// Assert is the Go side of testharness.js asserts for one subtest. A
// failed assert records ResultFail with the message and stops the
// subtest (like testharness.js, unlike t.Errorf) by panicking with a
// private value that Testharness recovers. No assert panics on its
// inputs: values it cannot compare are a FAIL with a message. Use Assert
// only from the goroutine running the subtest, and only while
// Subtest.Func runs; Testharness creates it and it is invalid afterwards.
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
// -0); for other comparable values ==. Different dynamic types, and
// non-comparable values (slices, maps, funcs), fail with a message; use
// ArrayEqual for slices. desc is appended to the failure message as
// testharness.js does.
func (a *Assert) Equal(got, want any, desc string) {
	panic(unimplemented)
}

// NotEqual is assert_not_equals, with Equal's rules; non-comparable
// values fail.
func (a *Assert) NotEqual(got, notWant any, desc string) {
	panic(unimplemented)
}

// True is assert_true.
func (a *Assert) True(v bool, desc string) { panic(unimplemented) }

// False is assert_false.
func (a *Assert) False(v bool, desc string) { panic(unimplemented) }

// ApproxEqual is assert_approx_equals: |got-want| <= eps. NaN fails.
func (a *Assert) ApproxEqual(got, want, eps float64, desc string) {
	panic(unimplemented)
}

// ArrayEqual is assert_array_equals on slices or arrays compared
// element-wise with Equal's rules. Anything else fails.
func (a *Assert) ArrayEqual(got, want any, desc string) {
	panic(unimplemented)
}

// Throws is the Go form of assert_throws_dom and assert_throws_js: f
// must return an error matching target by errors.Is. A nil error or a
// different one fails; a panic in f is recovered and fails.
func (a *Assert) Throws(target error, f func() error, desc string) {
	panic(unimplemented)
}

// Unreached is assert_unreached: it always fails.
func (a *Assert) Unreached(desc string) { panic(unimplemented) }

// Precondition is assert_implements_optional: if ok is false the subtest
// stops with ResultPreconditionFailed, which counts as not passing.
func (a *Assert) Precondition(ok bool, desc string) { panic(unimplemented) }

// Capabilities says which testharness tests an Engine can run.
type Capabilities struct {
	// Globals are the scopes the engine provides: "window",
	// "dedicatedworker", "sharedworker", "serviceworker", "shadowrealm",
	// "jsshell", as in .any.js META global lines.
	Globals []string
	// Testdriver reports support for testdriver.js automation;
	// TestdriverFeatures lists the optional features (as in the manifest's
	// testdriver_features) it supports. Without it, Testdriver items are
	// not run.
	Testdriver         bool     // testdriver.js supported
	TestdriverFeatures []string // optional testdriver features supported
}

// Engine runs real testharness.js tests. It is implemented where the
// JavaScript engine (script/js) meets the DOM and fetch bindings (web/dom,
// web/fetch), which load the test from the Suite or through
// ScriptRequest.Net. With RunOptions.Parallel, RunTestharness is called
// from several goroutines at once and must be safe for that; otherwise it
// is called from one goroutine at a time.
type Engine interface {
	// Capabilities is called once per Run.
	Capabilities() Capabilities
	// RunTestharness loads req.URL, runs testharness.js to completion or
	// timeout, and returns its results. An error means the engine could
	// not run the test at all (ResultError for the harness). It must
	// honour ctx, whose deadline is the test timeout.
	RunTestharness(ctx context.Context, req ScriptRequest) (HarnessResult, error)
}

// ScriptRequest asks an Engine to run one testharness test. Item and FS
// are shared with the Run: read-only. Timeout is the deadline already set
// on ctx, given for logging.
type ScriptRequest struct {
	Item    *Item         // the manifest item; read-only
	URL     string        // Item.URL; resolve against BaseURL when one is set
	FS      fs.FS         // subset root, for engines that load from files
	BaseURL string        // e.g. "http://web-platform.test:8000", or "" for files
	Net     Network       // nil for files only
	Timeout time.Duration // the test timeout, already applied to ctx
}

// HarnessResult is what testharness.js reports at completion: the
// harness status and one result per subtest, in order. The Run takes
// ownership of the slices once RunTestharness returns.
type HarnessResult struct {
	Status   Result          // ResultPass (OK), ResultError, ResultTimeout or ResultPreconditionFailed
	Message  string          // harness message, or ""
	Subtests []SubtestResult // in the order they completed
}

// SubtestResult is one subtest's result from testharness.js.
type SubtestResult struct {
	Name    string // WPT subtest name
	Result  Result // its status
	Message string // failure message, or ""
}
