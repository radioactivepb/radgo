package wpt

import (
	"io"
	"io/fs"
)

// PinFile is the name of the pin file at the root of a vendored subset.
const PinFile = "WPT.pin"

// Pin is the parsed WPT.pin file. It says where a vendored subset came
// from so that it can be reproduced and audited. It is read-only here;
// cmd/wptimport writes it. The zero Pin is not valid: Verify rejects it.
// A Pin is plain data: safe for concurrent reads, owned by whoever
// called ReadPin (or the Suite that holds it).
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
	License     string // SPDX identifier
	LicenseFile string // path of the licence text

	// ExtraLicenses lists directories under their own license (fonts/,
	// resources/webidl2/). cmd/wptimport refuses to copy such a directory
	// unless it is listed here.
	ExtraLicenses []ExtraLicense

	// Paths are the WPT-relative paths that were requested, in order,
	// each a file or a directory. Exclude are paths removed from that
	// set. Files pulled in as dependencies are not listed.
	Paths   []string // requested files and directories
	Exclude []string // removed from Paths

	// Derived lists files cmd/wptimport generated rather than copied,
	// such as scenario JSON extracted from generated referrer-policy
	// tests.
	Derived []Derived

	// Files and Bytes are the number and total size of the vendored files
	// (WPT.pin excluded). They are checked by Verify and show the cost of
	// the subset in the module download.
	Files int   // number of vendored files
	Bytes int64 // their total size in bytes

	// Tree is the lowercase hex SHA-256 over the vendored files: for each
	// regular file in byte order of its slash path, the path, a NUL, the
	// decimal length, a NUL, then the content. WPT.pin is excluded.
	Tree string
}

// ExtraLicense is a "license-extra" line: Dir (slash path, relative to the
// subset root) is under License (an SPDX identifier) whose text is File.
type ExtraLicense struct {
	Dir     string // directory covered
	License string // SPDX identifier
	File    string // licence text
}

// Derived is a "derived" line: Path was generated from Source (both
// relative to the subset root) by the named extractor of cmd/wptimport.
type Derived struct {
	Path      string // generated file
	Source    string // file it was generated from
	Extractor string // extractor name, such as "security-features"
}

// ReadPin parses a pin file. name is used in errors only. It returns a
// *SyntaxError wrapping ErrPin for an unknown key, a missing repo,
// commit, license, files, bytes or tree line, a commit that is not 40 hex
// digits, or an absolute or ".."-containing path; and one wrapping
// ErrLimit for a line over lim.MaxLineBytes. A zero lim means
// DefaultLimits. It reads r to EOF or the first error and does not close
// it.
func ReadPin(r io.Reader, name string, lim Limits) (*Pin, error) {
	panic(unimplemented)
}

// Verify recomputes Files, Bytes and Tree over fsys (a subset root) and
// returns an error wrapping ErrPin if any differs from p, or if the
// license file or an extra license file is missing. It reads every file,
// bounded by lim.MaxFileBytes each. A CRLF conversion on checkout shows
// up here, which is why the subset is marked -text in .gitattributes.
// Verify does not modify p and is safe to call concurrently.
func (p *Pin) Verify(fsys fs.FS, lim Limits) error {
	panic(unimplemented)
}
