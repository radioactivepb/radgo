package fontconfig

import (
	"errors"
	"io/fs"
)

// Errors returned by Load and Parse.
var (
	// ErrSyntax reports a file that is not well-formed XML or whose root
	// element is not <fontconfig>.
	ErrSyntax = errors.New("fontconfig: malformed configuration")
	// ErrLimit reports a configuration over one of the Options limits
	// (files, bytes, include depth).
	ErrLimit = errors.New("fontconfig: configuration too large")
)

// Options control Load. The zero value reads the platform's default
// configuration with the default limits.
type Options struct {
	// File is the top-level configuration file. Empty means
	// $FONTCONFIG_FILE, else $FONTCONFIG_PATH/fonts.conf, else
	// /etc/fonts/fonts.conf.
	File string
	// FS, when set, is where every path is read from (for tests). nil
	// reads the real file system through os.DirFS("/").
	FS fs.FS
	// Getenv looks up environment variables (HOME, XDG_CONFIG_HOME,
	// XDG_DATA_HOME, FONTCONFIG_FILE, FONTCONFIG_PATH) for "~" and
	// prefix="xdg" paths. nil uses os.Getenv.
	Getenv func(string) string

	// MaxFiles caps the number of files read, includes counted
	// (default 1024). MaxBytes caps their total size (default 8 MiB).
	// MaxDepth caps <include> nesting (default 16). Past a limit Load
	// returns what it has read with ErrLimit.
	MaxFiles int
	MaxBytes int64 // bytes, summed over all files
	MaxDepth int   // levels of <include> nesting
}

// Config is a loaded configuration. It is immutable and safe for
// concurrent use; load it once per process (font/fontset does) and
// share it. It keeps no files open. The zero Config has no directories and no rules: every
// Substitute call returns its input families unchanged.
type Config struct {
	dirs    []string
	rules   []rule
	rejects []string
	accepts []string
	skipped []string
	files   []string
}

type rule struct{} // alias or match, in document order

// Load reads the configuration named by opt (nil for defaults),
// following <include> elements, including directories (conf.d: files
// named NN-*.conf, in name order) and ignore_missing. Missing optional
// files are not errors. A malformed included file is skipped and recorded
// in Skipped; a malformed top-level file is ErrSyntax. On ErrLimit the
// returned Config holds the files read before the limit.
func Load(opt *Options) (*Config, error) { panic("unimplemented") }

// Parse reads one configuration file's contents. Includes are recorded in
// Files but not followed. name is used in messages only.
func Parse(name string, data []byte) (*Config, error) { panic("unimplemented") }

// Dirs returns the font directories the configuration names (<dir>), with
// "~" and prefix="xdg" resolved, in order. They add to, not replace,
// font/sysfont.Dirs.
func (c *Config) Dirs() []string { panic("unimplemented") }

// Files returns the configuration files read, in order.
func (c *Config) Files() []string { panic("unimplemented") }

// Skipped returns one line per element or rule that was not applied
// because this package does not model it, such as
// "conf.d/10-hinting-slight.conf: <match target=\"font\">". It is for
// diagnostics and tests; nothing depends on its exact text.
func (c *Config) Skipped() []string { panic("unimplemented") }

// Pattern is the part of a fontconfig query this package evaluates.
type Pattern struct {
	// Families are the requested family names in order, such as
	// ["Helvetica", "sans-serif"]. Comparison is fontconfig's: ASCII case
	// and spaces ignored.
	Families []string
	// Lang is a BCP 47 or fontconfig language tag ("ja", "zh-tw"); empty
	// means unspecified, which makes every lang test false.
	Lang string
}

// Substitute runs the configuration's pattern rules and aliases over p, as
// FcConfigSubstitute followed by FcDefaultSubstitute would for the family
// list, and returns the resulting family list without duplicates (first
// occurrence kept). Generic names stay in the list where fontconfig keeps
// them; callers skip names that are not installed. The result is a fresh
// slice.
//
// Edits supported: mode assign, assign_replace, prepend, prepend_first,
// append, append_last, delete, delete_all on the family property.
// Tests supported: name="family" and name="lang" with compare eq,
// not_eq, contains, not_contains and qual any/all. A rule with any other
// test is skipped (see the package comment).
func (c *Config) Substitute(p Pattern) []string { panic("unimplemented") }

// Rejected reports whether a font file is excluded by <selectfont>:
// matched by a <rejectfont><glob> and not by an <acceptfont><glob>.
// Patterns in <rejectfont><pattern> (by property) are not supported and
// reject nothing.
func (c *Config) Rejected(path string) bool { panic("unimplemented") }
