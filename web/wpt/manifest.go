package wpt

import (
	"image"
	"io"
	"time"
)

// ManifestFile is the name of the trimmed manifest at the root of a
// vendored subset.
const ManifestFile = "MANIFEST.json"

// ItemType is a WPT manifest item type, spelled as in MANIFEST.json.
type ItemType string

// The item types of manifest version 8 this package models. Other known
// upstream types (test262, wdspec, conformancechecker, aamtest, spec) and
// unknown future ones are skipped by ReadManifest and counted in
// Manifest.Skipped. Support files are listed so that cmd/wptimport can
// copy them; a Run never executes them.
const (
	TypeTestharness  ItemType = "testharness"
	TypeReftest      ItemType = "reftest"
	TypePrintReftest ItemType = "print-reftest"
	TypeCrashtest    ItemType = "crashtest"
	TypeVisual       ItemType = "visual"
	TypeManual       ItemType = "manual"
	TypeSupport      ItemType = "support"
)

// Relation is a reference relation: the test must look the same as the
// reference (Match, "==") or different (Mismatch, "!="). The zero value is
// invalid; ReadManifest never produces it.
type Relation uint8

// Reference relations.
const (
	Match    Relation = iota + 1 // "==", <link rel=match>
	Mismatch                     // "!=", <link rel=mismatch>
)

// String returns "==" or "!=", or "invalid" for any other value.
func (r Relation) String() string {
	switch r {
	case Match:
		return "=="
	case Mismatch:
		return "!="
	}
	return "invalid"
}

// Ref is one reference of a reftest, as listed by the test. A reference's
// own references are not followed (wptrunner does not either).
type Ref struct {
	URL      string   // reference test URL, starting with "/"
	Relation Relation // Match or Mismatch
}

// Timeout is the WPT timeout class of a test.
type Timeout uint8

// Timeout classes. The zero value is Normal.
const (
	TimeoutNormal Timeout = iota // 10 s in wptrunner
	TimeoutLong                  // 60 s, <meta name=timeout content=long>
)

// Duration returns the wptrunner duration of the class: 10 s or 60 s.
// Runs scale it by RunOptions.TimeoutMultiplier.
func (t Timeout) Duration() time.Duration {
	if t == TimeoutLong {
		return 60 * time.Second
	}
	return 10 * time.Second
}

// Item is one test (or support file) of the manifest. A test file with
// variants (?include=..., .any.js scopes) yields one Item per URL, all
// with the same Path. Items belong to their Manifest and are shared by
// everything that reads it: treat them as read-only; they live as long
// as the Manifest.
type Item struct {
	Type ItemType // one of the Type constants once read
	Path string   // file path relative to the subset root, slash separated
	URL  string   // test URL path, starting with "/", including any query

	Timeout Timeout // from <meta name=timeout> or the META timeout line

	// Refs are the references of a reftest or print-reftest, in document
	// order. Nil for other types.
	Refs []Ref

	// Fuzzy holds the reftest's <meta name=fuzzy> annotations. Resolve
	// them with ResolveFuzzy.
	Fuzzy []FuzzyRule

	// Viewport is the reftest's <meta name=viewport-size> as width and
	// height in CSS pixels, or zero for DefaultViewport. DPR is its
	// <meta name=device-pixel-ratio>, or 0 for 1.
	Viewport image.Point // CSS pixels; zero means the default
	DPR      float64     // device pixels per CSS pixel; 0 means 1

	// Script holds the testharness META lines ("script", "title",
	// "global", "variant", "timeout") as key/value pairs in file order.
	Script [][2]string

	// JSShell, Testdriver and TestdriverFeatures mirror the manifest
	// fields of the same names. A Testdriver test is skipped (not judged)
	// unless the Engine's Capabilities claim testdriver support.
	JSShell            bool     // runs in a bare JS shell (.any.js jsshell global)
	Testdriver         bool     // uses testdriver.js automation
	TestdriverFeatures []string // optional testdriver features it needs
}

// FuzzyKey says which comparison a FuzzyRule applies to. The manifest
// only has the full key (Test, Ref, Relation all set) or the null key
// (all empty). The ref-only key (Ref set, Test empty, Relation zero)
// appears only in expectation-file overrides, as in wptrunner metadata.
type FuzzyKey struct {
	Test     string   // left URL of the comparison, or ""
	Ref      string   // right URL of the comparison, or ""
	Relation Relation // relation of the comparison, or zero
}

// FuzzyRule is one fuzzy annotation.
type FuzzyRule struct {
	Key   FuzzyKey // which comparisons it covers
	Fuzzy Fuzzy    // the allowed difference
}

// ResolveFuzzy returns the fuzzy range for comparing left with right
// under rel, as wptrunner's get_fuzzy: the sources are searched in order
// (Run passes the root test's expectation overrides, then left's own
// manifest rules); within a source the full key (left, right, rel) wins,
// then the ref-only key (right), then the null key. The first source with
// a match decides. With no match the result is the zero Fuzzy (exact).
// It is a pure function and does not retain its arguments.
func ResolveFuzzy(left, right string, rel Relation, sources ...[]FuzzyRule) Fuzzy {
	panic(unimplemented)
}

// Manifest is a parsed MANIFEST.json. It is read-only after ReadManifest
// and safe for concurrent use. The zero Manifest has no items.
type Manifest struct {
	Version int    // always 8 once read
	URLBase string // "/" for WPT

	// Skipped counts items of types this package does not model, by
	// type. They are not errors: upstream adds types over time.
	Skipped map[ItemType]int

	items []*Item          // sorted by URL
	byURL map[string]*Item // URL -> item
}

// ReadManifest parses a version 8 MANIFEST.json. Items of unmodelled
// types are skipped and counted. It returns a *SyntaxError wrapping
// ErrManifest for any other version, a reftest without references or
// with more than lim.MaxRefs, a relation other than "==" or "!=", a fuzzy
// key that is neither null nor a [test, ref, relation] triple, a fuzzy
// range that is not two ordered non-negative integers, or a malformed
// viewport_size; and one wrapping ErrLimit when the input passes
// lim.MaxManifestBytes or lim.MaxItems. A zero lim means DefaultLimits.
// It reads r to EOF or the first error and does not close it.
func ReadManifest(r io.Reader, name string, lim Limits) (*Manifest, error) {
	panic(unimplemented)
}

// Items returns the items of type t sorted by URL, or all non-support
// items when t is empty. The slice is shared: do not modify it.
func (m *Manifest) Items(t ItemType) []*Item {
	panic(unimplemented)
}

// Lookup returns the item for a test URL, or nil.
func (m *Manifest) Lookup(url string) *Item {
	panic(unimplemented)
}
