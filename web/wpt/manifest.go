package wpt

import (
	"io"
	"time"
)

// ManifestFile is the name of the trimmed manifest at the root of a
// vendored subset.
const ManifestFile = "MANIFEST.json"

// ItemType is a WPT manifest item type, spelled as in MANIFEST.json.
type ItemType string

// The item types of manifest version 8. Support files are listed so that
// cmd/wptimport can copy them; a Run never executes them.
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

// Ref is one reference of a reftest. URL is the reference's test URL,
// which may itself be a reftest item with references of its own (a
// reference chain).
type Ref struct {
	URL      string
	Relation Relation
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
// with the same Path.
type Item struct {
	Type ItemType // never empty once read
	Path string   // file path relative to the subset root, slash separated
	URL  string   // test URL path, starting with "/", including any query

	Timeout Timeout

	// Refs are the references of a reftest or print-reftest, in document
	// order. Nil for other types.
	Refs []Ref

	// Fuzzy holds the reftest's fuzzy annotations. Use FuzzyFor to get
	// the one that applies to a reference.
	Fuzzy []FuzzyRule

	// Script holds the testharness META lines ("script", "title",
	// "global", "variant", "timeout") as key/value pairs in file order.
	Script [][2]string

	// JSShell and Testdriver mirror the manifest flags of the same names.
	// A Testdriver test needs browser automation and is skipped by Run
	// unless an Engine claims to support it.
	JSShell    bool
	Testdriver bool
}

// FuzzyRule is one fuzzy annotation of a reftest. Ref and Relation are
// empty when the rule applies to every reference.
type FuzzyRule struct {
	Ref      string
	Relation Relation
	Fuzzy    Fuzzy
}

// FuzzyFor returns the fuzzy range that applies when comparing it with
// ref: the rule naming that reference and relation, else the rule with no
// reference, else the zero Fuzzy (exact match).
func (it *Item) FuzzyFor(ref Ref) Fuzzy {
	panic(unimplemented)
}

// Manifest is a parsed MANIFEST.json. It is read-only after ReadManifest
// and safe for concurrent use. The zero Manifest has no items.
type Manifest struct {
	Version int    // always 8 once read
	URLBase string // "/" for WPT

	items []*Item          // sorted by URL
	byURL map[string]*Item // URL -> item
}

// ReadManifest parses a version 8 MANIFEST.json. It returns a
// *SyntaxError wrapping ErrManifest for any other version, an unknown
// item type, a reftest without references, a relation other than "=="
// or "!=", or a fuzzy range that is not two ordered non-negative
// integers; and one wrapping ErrLimit when the input passes
// lim.MaxManifestBytes or lim.MaxItems. The "hash" field of each entry
// is kept only for cmd/wptimport. A zero lim means DefaultLimits.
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

// Trim returns a manifest holding only the items whose Path keep accepts,
// plus every item reachable from them by references. cmd/wptimport uses
// it to write the vendored manifest.
func (m *Manifest) Trim(keep func(path string) bool) *Manifest {
	panic(unimplemented)
}

// WriteTo writes m as version 8 JSON with sorted keys and two-space
// indentation, so diffs of a re-import stay readable.
func (m *Manifest) WriteTo(w io.Writer) (int64, error) {
	panic(unimplemented)
}
