package wpt

import (
	"errors"
	"fmt"
)

// unimplemented is the panic value of every stub in this sketch.
const unimplemented = "unimplemented"

var (
	// ErrPin reports a malformed WPT.pin file, or a vendored tree whose
	// hash or size does not match the pin.
	ErrPin = errors.New("wpt: invalid pin file")

	// ErrManifest reports a MANIFEST.json that is not valid JSON, has a
	// version other than 8, or has a known item of the wrong shape.
	ErrManifest = errors.New("wpt: invalid manifest")

	// ErrExpectations reports a malformed expectation file: an unknown
	// status, a line without a required reason, a bad quoted subtest
	// name, a bad fuzzy range, or a duplicate entry.
	ErrExpectations = errors.New("wpt: invalid expectations")

	// ErrLimit reports input over one of the Limits.
	ErrLimit = errors.New("wpt: input over limit")

	// ErrSizeMismatch is returned by Compare when the two images have
	// different sizes. Renderers must return exactly the viewport size,
	// so Run records ResultError.
	ErrSizeMismatch = errors.New("wpt: images differ in size")

	// ErrNotOpaque is returned by Compare when a pixel of either image is
	// not fully opaque. Renderers must paint on opaque white; Run records
	// ResultError.
	ErrNotOpaque = errors.New("wpt: image has non-opaque pixels")

	// ErrReftestWait is returned by a Renderer for a document whose root
	// has class "reftest-wait" when it cannot run the scripts that would
	// remove it. Run records ResultNotRun, which counts as not passing.
	ErrReftestWait = errors.New("wpt: reftest-wait needs a script engine")
)

// SyntaxError locates an error in a pin, manifest or expectation file.
// Err is one of ErrPin, ErrManifest, ErrExpectations or ErrLimit, so
// errors.Is works on the sentinel. Readers return a new *SyntaxError the
// caller owns; it holds no reference to the input.
type SyntaxError struct {
	File string // file name as given to the reader, or "" if unknown
	Line int    // 1-based line; 0 for JSON input
	Msg  string // what is wrong, in a few words
	Err  error  // the sentinel
}

// Error formats the error as "file:line: msg".
func (e *SyntaxError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.File, e.Msg)
}

// Unwrap returns the sentinel.
func (e *SyntaxError) Unwrap() error { return e.Err }

// Limits bounds the input the readers accept and the memory a Run uses.
// Pin, manifest and expectation files come from the repository, but a bad
// merge or a mistaken import must fail fast rather than exhaust memory.
// A zero field means the default in DefaultLimits, and a negative field
// means no limit. No limit is for trusted input only: a bad merge or a
// mistaken import can then use up memory instead of failing with
// ErrLimit. cmd/wptimport, which reads the full upstream
// manifest, uses its own larger limits. Limits is a plain value, copied
// where it is used; sizes are in bytes, everything else is a count.
type Limits struct {
	MaxManifestBytes int64 // trimmed manifest, default 64 MiB
	MaxItems         int   // manifest items, default 200,000
	MaxExpectBytes   int64 // expectation file, default 8 MiB
	MaxLineBytes     int   // one pin or expectation line, default 64 KiB
	MaxJSONBytes     int64 // one resource read by Suite.ReadJSON, default 64 MiB
	MaxFileBytes     int64 // one vendored file, default 16 MiB
	MaxRefs          int   // references of one reftest, default 64
	MaxImagePixels   int   // one rendered image, default 4096*4096
	MaxCacheBytes    int64 // reftest pixel cache per Run, default 256 MiB
}

// DefaultLimits are the limits used for zero fields. Treat it as a
// constant: changing it affects every later reader in the process.
var DefaultLimits = Limits{
	MaxManifestBytes: 64 << 20,
	MaxItems:         200000,
	MaxExpectBytes:   8 << 20,
	MaxLineBytes:     64 << 10,
	MaxJSONBytes:     64 << 20,
	MaxFileBytes:     16 << 20,
	MaxRefs:          64,
	MaxImagePixels:   4096 * 4096,
	MaxCacheBytes:    256 << 20,
}
