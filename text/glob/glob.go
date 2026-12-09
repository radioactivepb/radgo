package glob

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
)

// errUnimplemented is returned by the stubs of this sketch.
var errUnimplemented = errors.New("glob: not implemented yet")

// Default limits for patterns, which may come from untrusted input (a
// configuration file, a request). Each can be changed with the Options
// field of the same name, where zero means the default.
const (
	// DefaultMaxPatternLength is the longest pattern Compile accepts, in
	// UTF-8 bytes.
	DefaultMaxPatternLength = 4096

	// DefaultMaxBraceExpansions is the largest number of alternatives a
	// pattern's braces may expand to (counted, not expanded: {a,b}{c,d}
	// counts 4).
	DefaultMaxBraceExpansions = 1024

	// DefaultMaxBraceDepth is the deepest brace nesting Compile accepts
	// ({a,{b,c}} has depth 2).
	DefaultMaxBraceDepth = 16
)

// Errors returned by Compile, Match, Glob and Expand.
var (
	// ErrBadPattern is path.ErrBadPattern, so callers that already test
	// for the standard library's error keep working. Every *SyntaxError
	// wraps it.
	ErrBadPattern = path.ErrBadPattern

	// ErrTooLarge is wrapped by the errors for patterns past a limit in
	// Options (length, brace expansions, brace depth) and, in Ignore, for
	// ignore files, rule counts and file counts past IgnoreOptions limits.
	ErrTooLarge = errors.New("glob: pattern too large")
)

// SyntaxError reports a malformed pattern: an unclosed '[', an unknown
// character class name such as [[:foo:]], a trailing backslash, an
// unclosed '{', or a brace sequence expression ({1..3}), which is not
// supported. It wraps ErrBadPattern.
type SyntaxError struct {
	Pos     int    // byte offset in Pattern
	Pattern string // the pattern as given
	Msg     string // what is wrong, lower case
}

// Error implements error. The message starts with "glob: ".
func (e *SyntaxError) Error() string {
	p := e.Pattern
	if len(p) > 60 {
		p = p[:60] + "..."
	}
	return fmt.Sprintf("glob: %s at offset %d in %q", e.Msg, e.Pos, p)
}

// Unwrap returns ErrBadPattern.
func (e *SyntaxError) Unwrap() error { return ErrBadPattern }

// Options changes how a pattern is read and matched. The zero value
// (or a nil *Options) gives the defaults: braces expand, matching is
// case sensitive, and dot files are ordinary names, as in path.Match and
// git.
type Options struct {
	// IgnoreCase matches letters without regard to case, using Unicode
	// simple case folding (as strings.EqualFold does) for literals,
	// ranges and classes; [[:upper:]] and [[:lower:]] then both match
	// any cased ASCII letter, as in git. False means exact matching on
	// every platform: nothing is inferred from GOOS, because an fs.FS
	// (embed.FS, a zip file, a case-sensitive APFS volume) need not
	// follow the host's convention. Names are not Unicode normalized;
	// normalize both sides with unicode/norm when names may arrive in
	// NFD (older macOS file systems).
	IgnoreCase bool

	// NoBraces makes '{', ',' and '}' ordinary characters, as in
	// path.Match and gitignore. False means braces expand as in bash.
	NoBraces bool

	// ExplicitDot makes a '.' at the start of a path element match only
	// a literal '.' in the pattern, as shells do for hidden files: '*',
	// '?', bracket expressions and '**' do not match it, so "*" does not
	// match ".git" and "a/**" does not match "a/.cache/x". False means a
	// leading dot is an ordinary character, as in path.Match, git and
	// gitignore.
	ExplicitDot bool

	// MaxPatternLength is the longest pattern accepted, in UTF-8 bytes.
	// Zero means DefaultMaxPatternLength.
	MaxPatternLength int

	// MaxBraceExpansions bounds the number of alternatives the braces of
	// one pattern expand to. Zero means DefaultMaxBraceExpansions.
	MaxBraceExpansions int

	// MaxBraceDepth bounds brace nesting. Zero means
	// DefaultMaxBraceDepth.
	MaxBraceDepth int
}

// Pattern is a compiled glob pattern. Use Compile; the zero Pattern
// matches only the empty name.
//
// A Pattern is immutable and safe for concurrent use.
type Pattern struct {
	src string
	opt Options
}

// Compile parses pattern with the given options (nil means defaults) and
// returns a Pattern that matches slash-separated names.
//
// Syntax (see the package documentation for the full rules):
//
//   - "*": any run of characters other than '/', including none
//   - "?": one character (UTF-8 rune) other than '/'
//   - "[abc]": one character from the set; [a-z] ranges, [!a] or [^a]
//     negation, [[:alpha:]] POSIX classes (ASCII); never '/'
//   - "**" as a whole path element: zero or more elements
//   - "{a,b}": alternatives, nested, as bash brace expansion
//   - "\c": the character c itself
//
// Compile returns a *SyntaxError (wrapping ErrBadPattern) for malformed
// patterns, and an error wrapping ErrTooLarge when the pattern is longer
// than MaxPatternLength, its braces expand to more than
// MaxBraceExpansions alternatives, or they nest deeper than
// MaxBraceDepth. Compile does not retain opt.
func Compile(pattern string, opt *Options) (*Pattern, error) {
	return nil, errUnimplemented
}

// MustCompile is Compile that panics on error. Use it for patterns
// written in the program, not for input.
func MustCompile(pattern string, opt *Options) *Pattern {
	p, err := Compile(pattern, opt)
	if err != nil {
		panic(err)
	}
	return p
}

// Match reports whether name matches the whole pattern. Name is a
// slash-separated path such as an fs.FS path or the result of
// filepath.ToSlash; it is matched as given, without cleaning, and a
// backslash in name is an ordinary character. Bytes that are not valid
// UTF-8 count as one character each.
//
// Match runs in O(m*n) time for a compiled pattern of m states and a
// name of n bytes, with O(m) memory, and never backtracks.
func (p *Pattern) Match(name string) bool {
	panic("unimplemented")
}

// CouldMatchUnder reports whether some name below directory dir (dir
// followed by '/' and at least one more character) might match. It is
// exact for the pattern's syntax: a false result means no name under dir
// matches, so a walker may skip dir. Dir "" or "." asks about every name.
func (p *Pattern) CouldMatchUnder(dir string) bool {
	panic("unimplemented")
}

// LiteralPrefix returns the literal text every match starts with, and
// whether that text is the whole pattern (so Match is a string
// comparison). It is "" when the pattern starts with a wildcard or a
// brace, or when IgnoreCase is set and the prefix contains a cased
// letter.
func (p *Pattern) LiteralPrefix() (prefix string, complete bool) {
	panic("unimplemented")
}

// String returns the pattern as given to Compile.
func (p *Pattern) String() string { return p.src }

// Glob returns the paths in fsys that match p, in lexical order, like
// fs.Glob but with this package's syntax. It walks from the deepest
// directory named by the pattern's literal prefix and skips directories
// that CouldMatchUnder rules out. Both files and directories are
// returned; a pattern ending in '/' matches only directories, which are
// returned without the slash. The root "." is never returned. Symbolic
// links are returned when their own path matches but are not followed.
//
// A pattern that cannot match a valid fs.FS path (one starting with '/',
// or with a "." or ".." element) gives no matches and no error, as
// fs.Glob does. Like fs.Glob, Glob ignores errors reading directories
// below the starting one; use WalkDir to see them.
func (p *Pattern) Glob(fsys fs.FS) ([]string, error) {
	return nil, errUnimplemented
}

// WalkDir walks fsys as fs.WalkDir does and calls fn for each path that
// matches p, and for each error reading a directory that could contain a
// match. Directories that cannot contain a match are not read. fn may
// return fs.SkipDir (for a matched directory: do not descend) or
// fs.SkipAll (stop); any other error stops the walk and is returned.
func (p *Pattern) WalkDir(fsys fs.FS, fn fs.WalkDirFunc) error {
	return errUnimplemented
}

// Match reports whether name matches pattern under default options. It
// is Compile followed by Pattern.Match, and returns Compile's errors.
// For patterns without '**' or braces it agrees with path.Match except
// where the package documentation lists a difference.
func Match(pattern, name string) (bool, error) {
	p, err := Compile(pattern, nil)
	if err != nil {
		return false, err
	}
	return p.Match(name), nil
}

// Glob is Compile under default options followed by Pattern.Glob.
func Glob(fsys fs.FS, pattern string) ([]string, error) {
	p, err := Compile(pattern, nil)
	if err != nil {
		return nil, err
	}
	return p.Glob(fsys)
}

// Expand returns the brace expansions of pattern in bash's order (left
// to right, a{b,c}d{e,f} gives abde, abdf, acde, acdf), keeping
// duplicates and leaving escapes and wildcards as written. A brace pair
// without a top-level comma, and an unmatched '}', stays literal as in
// bash; an unclosed '{' and a sequence expression are *SyntaxErrors.
// Braces inside a bracket expression are literal (bash would expand
// them). A pattern without braces expands to itself. opt.NoBraces is
// ignored; the limits in opt apply (nil means defaults).
func Expand(pattern string, opt *Options) ([]string, error) {
	return nil, errUnimplemented
}

// QuoteMeta returns s with every special character ('*', '?', '[', ']',
// '{', '}', ',', '\\') escaped by a backslash, so that the result
// matches exactly s under any Options.
func QuoteMeta(s string) string {
	panic("unimplemented")
}
