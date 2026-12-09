package wpt

import (
	"io"
	"io/fs"
)

// PinFile is the name of the pin file at the root of a vendored subset.
const PinFile = "WPT.pin"

// Pin is the parsed WPT.pin file. It says where a vendored subset came
// from so that it can be reproduced and audited. The zero Pin is not
// valid: WriteTo and Verify reject it.
type Pin struct {
	// Repo is the upstream repository URL, normally
	// https://github.com/web-platform-tests/wpt.
	Repo string

	// Commit is the full 40-hex-digit commit the files were copied from.
	// Abbreviated or symbolic names (branches, tags) are rejected.
	Commit string

	// Date is the commit date as YYYY-MM-DD, for humans only.
	Date string

	// License is the SPDX identifier of the upstream license
	// ("BSD-3-Clause" for WPT) and LicenseFile the vendored copy of its
	// text, relative to the subset root ("LICENSE.md").
	License     string
	LicenseFile string

	// Paths are the WPT-relative paths that were requested, in order,
	// each a file or a directory ("fetch/api/basic", "url/resources").
	// Exclude are paths removed from that set. Files pulled in as
	// dependencies (reference files, support files) are not listed here;
	// they are in the manifest or the tree hash.
	Paths   []string
	Exclude []string

	// Tree is the lowercase hex SHA-256 over the vendored files: for each
	// regular file in byte order of its slash path, the path, a NUL, the
	// decimal length, a NUL, then the content. WPT.pin itself is
	// excluded. Verify recomputes it.
	Tree string
}

// ReadPin parses a pin file. name is used in errors only. It returns a
// *SyntaxError wrapping ErrPin for an unknown key, a missing commit, repo,
// license or tree line, a commit that is not 40 hex digits, or an absolute
// or ".."-containing path; and one wrapping ErrLimit for a line over
// lim.MaxLineBytes. A zero lim means DefaultLimits.
func ReadPin(r io.Reader, name string, lim Limits) (*Pin, error) {
	panic(unimplemented)
}

// WriteTo writes the pin in the canonical format: a comment header, then
// one "key value" line per field, Paths and Exclude in their order. It
// returns ErrPin, writing nothing, if a required field is empty or a
// field contains a newline.
func (p *Pin) WriteTo(w io.Writer) (int64, error) {
	panic(unimplemented)
}

// Verify recomputes the tree hash of fsys (a subset root) and reports
// ErrPin if it differs from p.Tree, or if the license file is missing.
// It reads every file, bounded by lim.MaxFileBytes each, so it costs one
// pass over the subset; Suite.Verify calls it once per test binary.
func (p *Pin) Verify(fsys fs.FS, lim Limits) error {
	panic(unimplemented)
}
