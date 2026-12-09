package wpt

import (
	"errors"
	"fmt"
)

// unimplemented is the panic value of every stub in this sketch.
const unimplemented = "unimplemented"

var (
	// ErrPin reports a malformed WPT.pin file, or a vendored tree whose
	// hash does not match the pin.
	ErrPin = errors.New("wpt: invalid pin file")

	// ErrManifest reports a MANIFEST.json that is not valid JSON, has a
	// version other than 8, or has an item of the wrong shape.
	ErrManifest = errors.New("wpt: invalid manifest")

	// ErrExpectations reports a malformed expectation file: an unknown
	// status, a fail or skip without a reason, a bad quoted subtest name,
	// or a duplicate entry.
	ErrExpectations = errors.New("wpt: invalid expectations")

	// ErrLimit reports input over one of the Limits.
	ErrLimit = errors.New("wpt: input over limit")

	// ErrSizeMismatch is returned by Compare when the two images have
	// different sizes. WPT treats this as "different".
	ErrSizeMismatch = errors.New("wpt: images differ in size")

	// ErrRefCycle reports a reference chain that loops or is deeper than
	// MaxRefDepth.
	ErrRefCycle = errors.New("wpt: reference chain loops or is too deep")
)

// SyntaxError locates an error in a pin, manifest or expectation file.
// Err is one of ErrPin, ErrManifest, ErrExpectations or ErrLimit, so
// errors.Is works on the sentinel.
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

// Limits bounds the input the readers accept. Pin, manifest and
// expectation files come from the repository, but a bad merge or a
// mistaken import must fail fast rather than exhaust memory. A zero field
// means the default given; a negative field is treated as the default
// too. There is no way to disable a limit.
type Limits struct {
	MaxManifestBytes int64 // default 64 MiB
	MaxItems         int   // manifest items, default 200,000
	MaxExpectBytes   int64 // expectation file, default 8 MiB
	MaxLineBytes     int   // one pin or expectation line, default 64 KiB
	MaxJSONBytes     int64 // one resource read by Suite.ReadJSON, default 64 MiB
	MaxFileBytes     int64 // one vendored file, default 16 MiB
	MaxRefDepth      int   // reference chain depth, default 8
	MaxImagePixels   int   // one rendered image, default 4096*4096
}

// DefaultLimits are the limits used for zero fields.
var DefaultLimits = Limits{
	MaxManifestBytes: 64 << 20,
	MaxItems:         200000,
	MaxExpectBytes:   8 << 20,
	MaxLineBytes:     64 << 10,
	MaxJSONBytes:     64 << 20,
	MaxFileBytes:     16 << 20,
	MaxRefDepth:      8,
	MaxImagePixels:   4096 * 4096,
}

// withDefaults returns l with zero and negative fields replaced.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits
	if l.MaxManifestBytes > 0 {
		d.MaxManifestBytes = l.MaxManifestBytes
	}
	if l.MaxItems > 0 {
		d.MaxItems = l.MaxItems
	}
	if l.MaxExpectBytes > 0 {
		d.MaxExpectBytes = l.MaxExpectBytes
	}
	if l.MaxLineBytes > 0 {
		d.MaxLineBytes = l.MaxLineBytes
	}
	if l.MaxJSONBytes > 0 {
		d.MaxJSONBytes = l.MaxJSONBytes
	}
	if l.MaxFileBytes > 0 {
		d.MaxFileBytes = l.MaxFileBytes
	}
	if l.MaxRefDepth > 0 {
		d.MaxRefDepth = l.MaxRefDepth
	}
	if l.MaxImagePixels > 0 {
		d.MaxImagePixels = l.MaxImagePixels
	}
	return d
}
