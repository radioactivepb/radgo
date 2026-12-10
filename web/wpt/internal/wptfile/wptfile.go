// Package wptfile holds the writing side of the web/wpt file formats,
// for cmd/wptimport and for update mode in package wpt. Keeping it
// internal keeps the public API read-only: consumers read pins,
// manifests and expectations; only the importer and the harness write
// them.
//
// EXPERIMENTAL, WORK IN PROGRESS: part of the web/wpt sketch. Functions
// panic with "unimplemented".
package wptfile

import (
	"io"
	"io/fs"
)

const unimplemented = "unimplemented"

// ImportLimits bound what cmd/wptimport reads from an upstream checkout.
// They are larger than wpt.DefaultLimits because the full upstream
// MANIFEST.json is large; the output is still checked against the
// consumer-side limits before it is written.
type ImportLimits struct {
	MaxManifestBytes int64 // default 1 GiB
	MaxSubsetBytes   int64 // whole subset, default 32 MiB; see DESIGN.md
	MaxFileBytes     int64 // one file, default 16 MiB
}

// TrimManifest streams the upstream manifest from r and writes to w a
// version 8 manifest holding only items whose path keep accepts, plus
// the items and support files they reference. It never holds the full
// upstream manifest in memory as Go values. Output keys are sorted, with
// two-space indentation. It returns the kept file paths in byte order.
func TrimManifest(w io.Writer, r io.Reader, keep func(path string) bool, lim ImportLimits) ([]string, error) {
	panic(unimplemented)
}

// PinData is what WritePin writes. Each field has the meaning of the
// wpt.Pin field of the same name; the [3]string lists hold the parts of
// one license-extra or derived line in file order.
type PinData struct {
	Repo, Commit, Date   string
	License, LicenseFile string
	ExtraLicenses        [][3]string // dir, SPDX id, license file
	Paths, Exclude       []string
	Derived              [][3]string // path, source, extractor
	Files                int
	Bytes                int64
	Tree                 string
}

// WritePin writes p in the canonical pin format. It returns an error,
// writing nothing, if a required field is empty or any field contains a
// newline.
func WritePin(w io.Writer, p PinData) error {
	panic(unimplemented)
}

// TreeHash computes the Files, Bytes and Tree values of the pin over
// fsys, excluding WPT.pin.
func TreeHash(fsys fs.FS) (files int, bytes int64, tree string, err error) {
	panic(unimplemented)
}

// CheckPath reports whether a vendored path is acceptable in a Go module
// zip, using the rules of golang.org/x/mod/module.CheckFilePath
// (re-implemented; stdlib only): non-empty slash-separated elements, no
// "." or "..", no leading or trailing dot or space in an element, only
// letters, digits and "-+._~!#$%&'()*,;=@[]^`{}" plus non-ASCII letters,
// no Windows reserved names (CON, PRN, AUX, NUL, COM1-9, LPT1-9, with any
// extension), and no element of the form "XXXXXX~1".
func CheckPath(path string) error {
	panic(unimplemented)
}

// FoldCollisions returns pairs of paths that are equal under Unicode case
// folding (strings.EqualFold per element), which a module zip and
// case-insensitive file systems reject.
func FoldCollisions(paths []string) [][2]string {
	panic(unimplemented)
}

// ExpectLine formats one expectation line in the canonical form; status is
// "pass", "fail", "skip", "crash" or "flaky", sub is "" for a test-level
// line, "*" for all subtests, else a strconv.Quote'd name.
func ExpectLine(status, test, sub, reason string) string {
	panic(unimplemented)
}
