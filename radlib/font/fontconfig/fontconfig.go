package fontconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// Errors returned by Load and Parse.
var (
	// ErrSyntax reports a file that is not well-formed XML or whose root
	// element is not <fontconfig>.
	ErrSyntax = errors.New("fontconfig: malformed configuration")
	// ErrTooLarge reports a configuration over one of the Options limits
	// (files, bytes, include depth, element nesting).
	ErrTooLarge = errors.New("fontconfig: configuration too large")
)

// Default limits, used when the Options field is zero or negative.
const (
	DefaultMaxFiles = 1024    // files read, includes counted
	DefaultMaxBytes = 8 << 20 // bytes read, summed over all files
	DefaultMaxDepth = 16      // levels of <include> nesting
)

// Internal bounds that no real configuration comes near. A distribution's
// whole configuration (fontconfig 2.15, 41 files) has about 2,300
// elements, a few globs and names under 64 bytes.
const (
	maxNesting         = 64      // XML element nesting in one file
	maxElements        = 1 << 18 // XML elements, summed over all files read
	maxDirEntries      = 10_000  // entries read from one included directory
	maxDirEntriesTotal = 100_000 // entries read from all included directories, plus one per directory
	maxSkipped         = 1000    // Skipped lines kept; the rest are counted
	maxString          = 1024    // bytes in a <string> or <family> value; longer ones are not used
	maxGlobs           = 256     // <glob>s kept, accepting and rejecting
	maxGlobBytes       = 64 << 10
	maxValues          = 1024    // values of one property while rules run
	maxWork            = 1 << 22 // work units (values, and string bytes / 8) per run of the rules
)

// Options control Load. The zero value reads the platform's default
// configuration with the default limits.
type Options struct {
	// File is the top-level configuration file. Empty means
	// $FONTCONFIG_FILE, else fonts.conf in the first $FONTCONFIG_PATH
	// directory that has one, else the system's fonts.conf
	// (/etc/fonts/fonts.conf on Linux; /usr/local/etc/fonts first on
	// FreeBSD, OpenBSD and DragonFly, /usr/pkg/etc/fonts on NetBSD). On
	// macOS and Windows, which do not use fontconfig, an empty File with
	// neither variable set gives an empty Config.
	File string
	// FS, when set, is where every path is read from (for tests): an
	// absolute path "/etc/fonts/fonts.conf" is read as
	// "etc/fonts/fonts.conf". nil reads the real file system.
	FS fs.FS
	// Getenv looks up environment variables (HOME, XDG_CONFIG_HOME,
	// XDG_DATA_HOME, FONTCONFIG_FILE, FONTCONFIG_PATH) for "~" and
	// prefix="xdg" paths. nil uses os.Getenv.
	Getenv func(string) string

	// MaxFiles caps the number of files read, includes counted
	// (DefaultMaxFiles when zero or negative). MaxBytes caps their total
	// size, so also the size of any one file (DefaultMaxBytes). MaxDepth
	// caps <include> nesting (DefaultMaxDepth). Past a limit Load returns
	// what it has read with an error wrapping ErrTooLarge.
	MaxFiles int
	MaxBytes int64 // bytes, summed over all files
	MaxDepth int   // levels of <include> nesting
}

// Config is a loaded configuration. It is immutable and safe for
// concurrent use; load it once per process and share it. It keeps no
// files open. The zero Config has no directories and no rules: Substitute
// returns its input families and Rendering returns the zero Rendering.
type Config struct {
	dirs    []string
	rules   []rule
	rejects []glob
	accepts []glob
	skipped []string
	more    int // Skipped lines past maxSkipped
	files   []string
}

// Dirs returns the font directories the configuration names (<dir>), with
// "~", prefix="xdg" and prefix="relative" resolved, in order and without
// duplicates. A <reset-dirs/> drops the directories named before it. They
// add to, not replace, font/sysfont.Dirs.
func (c *Config) Dirs() []string { return slices.Clone(c.dirs) }

// Files returns the configuration files read, in order.
func (c *Config) Files() []string { return slices.Clone(c.files) }

// Skipped returns one line per element or rule that was not applied
// because this package does not model it, and per included file that was
// missing or malformed, such as
// "/etc/fonts/conf.d/10-scale-bitmap-fonts.conf:4: <match>: test on pixelsize".
// It is for diagnostics and tests; nothing depends on its exact text.
// After 1000 lines the rest are counted in a last line
// ("... and N more").
func (c *Config) Skipped() []string {
	out := slices.Clone(c.skipped)
	if c.more > 0 {
		out = append(out, fmt.Sprintf("... and %d more", c.more))
	}
	return out
}

// Rejected reports whether a font file is excluded by <selectfont>:
// matched by a <rejectfont><glob> and not by an <acceptfont><glob>, as
// fontconfig decides (an accepting glob wins whatever the order). In a
// glob "*" matches any run of characters, "/" included, and "?" any one
// character. Patterns in <rejectfont><pattern> (by font property) are not
// supported and reject nothing. A call costs time linear in the length
// of path and of the globs, which are capped (see the package's Limits).
func (c *Config) Rejected(path string) bool {
	for i := range c.accepts {
		if c.accepts[i].match(path) {
			return false
		}
	}
	for i := range c.rejects {
		if c.rejects[i].match(path) {
			return true
		}
	}
	return false
}

// Parse reads one configuration file's contents, with the default
// options (os.Getenv for "~" and prefix="xdg"). Includes are not
// followed; each is listed in Skipped. name is used in messages and to
// resolve prefix="relative" directories. Data over DefaultMaxBytes is
// refused with ErrTooLarge.
func Parse(name string, data []byte) (*Config, error) {
	l := newLoader(nil)
	l.follow = false
	if int64(len(data)) > l.maxBytes {
		return &Config{}, fmt.Errorf("%w: %s is %d bytes", ErrTooLarge, name, len(data))
	}
	l.cfg.files = append(l.cfg.files, name)
	if err := l.parseFile(name, data, 0); err != nil {
		return &Config{}, err
	}
	return l.cfg, nil
}

// lowerASCII folds ASCII letters only, which is what fontconfig's
// comparisons do for the names configurations use.
func lowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

// getenvOr returns opt's Getenv, or os.Getenv.
func getenvOr(f func(string) string) func(string) string {
	if f != nil {
		return f
	}
	return os.Getenv
}
