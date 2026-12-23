package glob

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Default limits for patterns, which may come from untrusted input (a
// configuration file, a request). Each can be changed with the Options
// field of the same name, where zero means the default and a negative
// value no limit, except as that field says.
const (
	// DefaultMaxPatternLength is the longest pattern Compile and Expand
	// accept, in UTF-8 bytes.
	DefaultMaxPatternLength = 4096

	// DefaultMaxBraceExpansions is the largest number of alternatives a
	// pattern's braces may expand to. Compile counts them without
	// expanding ({a,b}{c,d} counts 4); Expand returns at most this many
	// strings.
	DefaultMaxBraceExpansions = 1024

	// DefaultMaxBraceDepth is the deepest brace nesting accepted
	// ({a,{b,c}} has depth 2).
	DefaultMaxBraceDepth = 16
)

// Ceilings for a negative option, which hold even for trusted patterns.
const (
	// noLimitBraceDepth is the nesting limit for a negative
	// MaxBraceDepth. The parser is recursive, and its time grows with the
	// square of the depth of braces without a comma ("{{{a}}}"): 1,000
	// levels compile in about 35 ms, 16,000 in about 15 s, and millions
	// overflow the goroutine stack, which crashes the program.
	noLimitBraceDepth = 1000

	// maxExpansions is the largest number of brace expansions accepted
	// under any options, the same on 32-bit and 64-bit platforms.
	maxExpansions = math.MaxInt32
)

// Errors returned by this package. Test for them with errors.Is.
var (
	// ErrBadPattern is path.ErrBadPattern. Every error from Compile,
	// Match, Glob and Expand matches it, and also matches
	// filepath.ErrBadPattern, so code written for path.Match,
	// filepath.Match or fs.Glob keeps working.
	ErrBadPattern = path.ErrBadPattern

	// ErrTooLarge means an input went over a limit: a pattern past one of
	// the Options limits (such errors also match ErrBadPattern), or an
	// ignore file, rule count, total rule size or file count past an
	// IgnoreOptions limit. The error's message names the limit.
	ErrTooLarge = errors.New("glob: limit exceeded")
)

// SyntaxError reports a malformed pattern. The cases are: a '[' with no
// closing ']' (also inside braces: "{a,[}" is this error), an unknown
// class name such as "[[:foo:]]", a backslash at the end of the pattern,
// a '{' with no closing '}', and a brace sequence expression such as
// "{1..3}" (a shell feature this package does not support).
//
// It matches both path.ErrBadPattern and filepath.ErrBadPattern with
// errors.Is.
type SyntaxError struct {
	// Offset is the byte offset in Pattern where the problem starts.
	// (text/regex's SyntaxError.Pos counts pattern characters instead.)
	Offset  int
	Pattern string // the pattern as given
	Msg     string // what is wrong, lower case, such as "unclosed '['"
}

// Error implements error. The message starts with "glob: " and quotes at
// most the first 60 bytes of the pattern.
func (e *SyntaxError) Error() string {
	p := e.Pattern
	if len(p) > 60 {
		p = p[:60] + "..."
	}
	return fmt.Sprintf("glob: %s at offset %d in %q", e.Msg, e.Offset, p)
}

// Unwrap returns path.ErrBadPattern and filepath.ErrBadPattern, so that
// errors.Is matches either.
func (e *SyntaxError) Unwrap() []error {
	return []error{path.ErrBadPattern, filepath.ErrBadPattern}
}

// Options changes how a pattern is read and matched. The zero value
// (or a nil *Options) gives the defaults: braces expand, matching is
// case sensitive, dot files are ordinary names, and the Default limits
// apply.
//
// A limit (MaxPatternLength, MaxBraceExpansions, MaxBraceDepth) of zero
// means its default, a negative one no limit, for trusted patterns only.
// MaxBraceExpansions and MaxBraceDepth still have ceilings, which their
// comments give.
type Options struct {
	// IgnoreCase matches letters without regard to case, using Unicode
	// simple case folding (the rule strings.EqualFold uses) for
	// literals, ranges and bracket members, so "[B]x" matches "bx" and
	// "[a-c]" matches "B". With it, [[:upper:]] and [[:lower:]] both
	// match any ASCII letter. False means exact matching on every
	// platform: the package never guesses from the operating system,
	// because a file system given as an fs.FS (embed.FS, a zip archive,
	// a case-sensitive macOS volume) need not follow the host's habit.
	// Names are not Unicode-normalized: "é" written as one code point
	// does not match "e" followed by a combining accent; normalize both
	// sides with unicode/norm when names may arrive decomposed (as older
	// macOS file systems return them).
	IgnoreCase bool

	// NoBraces makes '{', ',' and '}' ordinary characters, as in
	// path.Match. False means braces give alternatives.
	NoBraces bool

	// ExplicitDot makes a '.' at the start of a path element match only
	// a literal '.' in the pattern, the rule shells use for hidden
	// files: '*', '?', bracket expressions and '**' do not match it, so
	// "*" does not match ".git" and "a/**" does not match "a/.cache/x".
	// False means a leading dot is an ordinary character, as in
	// path.Match and gitignore.
	ExplicitDot bool

	// MaxPatternLength is the longest pattern accepted, in UTF-8 bytes.
	// Zero means DefaultMaxPatternLength.
	MaxPatternLength int

	// MaxBraceExpansions bounds the number of alternatives the braces of
	// one pattern expand to. Zero means DefaultMaxBraceExpansions. A
	// negative value, or one above math.MaxInt32, means math.MaxInt32
	// on every platform. Expand builds every string in memory, which
	// can run out long before that.
	MaxBraceExpansions int

	// MaxBraceDepth bounds brace nesting. Zero means
	// DefaultMaxBraceDepth. A negative value means 1,000 levels, not
	// unlimited: the parser is recursive, and its time can grow with the
	// square of the depth. A positive value is used as given; one far
	// above 1,000 makes nested input slow, and from millions of levels
	// it can overflow the goroutine stack, which crashes the program.
	MaxBraceDepth int
}

// Pattern is a compiled glob pattern; the package documentation gives
// the syntax. Create one with Compile or MustCompile. The zero Pattern
// is the empty pattern and matches only the empty name. Methods must not
// be called on a nil *Pattern.
//
// A Pattern is immutable and safe for concurrent use by any number of
// goroutines. It keeps no reference to the Options it was compiled
// with.
type Pattern struct {
	src   string
	nodes []node
	prog  *prog
	// literal is set when the pattern is plain text: Match compares.
	literal    bool
	litText    string
	ignoreCase bool
	pool       sync.Pool // *machine
}

// Compile parses pattern with the given options (nil means the
// defaults) and returns a Pattern for matching slash-separated names.
// In short:
//
//   - "*": any run of characters other than '/', including none
//   - "?": one character (UTF-8 rune) other than '/'
//   - "[abc]", "[a-z]", "[!a]", "[^a]", "[[:digit:]]": one character
//     from a set, never '/'
//   - "**" as a whole path element: zero or more whole elements
//   - "{a,b}": either alternative
//   - "\c": the character c itself
//
// The package documentation gives the full rules.
//
// Errors: a *SyntaxError for a malformed pattern; an error matching
// both ErrTooLarge and ErrBadPattern when the pattern is longer than
// MaxPatternLength bytes, its braces expand to more than
// MaxBraceExpansions alternatives, or they nest deeper than
// MaxBraceDepth. Compile is safe for concurrent use and does not retain
// opt.
func Compile(pattern string, opt *Options) (*Pattern, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	nodes, err := parsePattern(pattern, &o)
	if err != nil {
		return nil, err
	}
	p := &Pattern{src: pattern, nodes: nodes, ignoreCase: o.IgnoreCase}
	p.prog = compile(nodes, false, o.IgnoreCase, o.ExplicitDot)
	// strings.EqualFold reads every invalid byte as U+FFFD, so the
	// folding fast path needs valid UTF-8 on both sides (see Match).
	if text, ok := literalText(nodes); ok && !o.ExplicitDot && (!o.IgnoreCase || utf8.ValidString(text)) {
		p.literal, p.litText = true, text
	}
	return p, nil
}

// limit resolves a limit option: zero means def, a negative value no
// limit (none).
func limit[T int | int64](v, def, none T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return none
	}
	return v
}

// parsePattern parses pattern under the limits of o.
func parsePattern(pattern string, o *Options) ([]node, error) {
	maxLen := limit(o.MaxPatternLength, DefaultMaxPatternLength, math.MaxInt)
	maxExp := min(limit(o.MaxBraceExpansions, DefaultMaxBraceExpansions, maxExpansions), maxExpansions)
	maxDepth := limit(o.MaxBraceDepth, DefaultMaxBraceDepth, noLimitBraceDepth)
	if len(pattern) > maxLen {
		return nil, &limitError{"pattern longer than " + strconv.Itoa(maxLen) + " bytes", true}
	}
	ps := &parser{src: pattern, braces: !o.NoBraces, maxDepth: maxDepth}
	nodes, err := ps.parse()
	if err != nil {
		return nil, err
	}
	if expansions(nodes, maxExp) > int64(maxExp) {
		return nil, &limitError{"braces expand to more than " + strconv.Itoa(maxExp) + " alternatives", true}
	}
	return nodes, nil
}

// literalText returns the text nodes match if they are all literal
// characters.
func literalText(nodes []node) (string, bool) {
	var b strings.Builder
	for _, nd := range nodes {
		switch {
		case nd.alt:
			return "", false
		case nd.it.kind == itemChar:
			b.WriteString(nd.it.lit)
		case nd.it.kind == itemSlash:
			b.WriteByte('/')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// machine returns a matcher for p from its pool.
func (p *Pattern) machine() *machine {
	if m, ok := p.pool.Get().(*machine); ok {
		return m
	}
	return newMachine(p.prog)
}

// MustCompile is Compile that panics with Compile's error. Use it for
// patterns written in the program, never for input.
func MustCompile(pattern string, opt *Options) *Pattern {
	p, err := Compile(pattern, opt)
	if err != nil {
		panic(err)
	}
	return p
}

// Match reports whether the whole of name matches the pattern.
//
// Name is a slash-separated path such as an fs.FS path or the result of
// filepath.ToSlash. It is matched exactly as given, without cleaning:
// "./a", "a//b" and "a/" are different names from "a" and "a/b", so the
// pattern "a" does not match "a/" and the pattern "a/" does not match
// "a". A backslash in name is an ordinary character. Characters are
// UTF-8 runes; each byte that is not valid UTF-8 counts as one
// character.
//
// Match takes O(m*n) time for a pattern of m automaton states (at most
// four per pattern byte, plus two; see Matching cost in the package
// documentation) and a name of n bytes, uses O(m) memory, and never
// backtracks. It is safe for concurrent use.
func (p *Pattern) Match(name string) bool {
	if p.prog == nil {
		return name == ""
	}
	if p.literal {
		if p.ignoreCase {
			return strings.EqualFold(p.litText, name) && utf8.ValidString(name)
		}
		return p.litText == name
	}
	m := p.machine()
	ok := m.match(name)
	p.pool.Put(m)
	return ok
}

// CouldMatchUnder reports whether some name below directory dir (dir,
// then '/', then at least one character) might match the pattern. It
// never returns false when such a name matches, so a walker may skip
// dir when it returns false; it may return true for a directory under
// which nothing matches (for example when only a name with a character
// class could match and no such name exists). Dir "" or "." asks about
// every name. Cost is that of Match(dir + "/").
func (p *Pattern) CouldMatchUnder(dir string) bool {
	if p.prog == nil {
		return false
	}
	m := p.machine()
	defer p.pool.Put(m)
	if dir == "" || dir == "." {
		m.start()
	} else if !m.run(dir + "/") {
		return false
	}
	for _, k := range m.cur {
		if p.prog.insts[int(k)/numNotes].op != opMatch {
			return true
		}
	}
	return false
}

// LiteralPrefix returns the literal text that every matching name
// starts with, and whether that text is the whole pattern (Match is then
// a string comparison). Prefix is "" when the pattern starts with a
// wildcard or a brace. With IgnoreCase the prefix stops before the
// first letter that has another case. The result is unescaped: for
// "a\*b*" the prefix is "a*b".
func (p *Pattern) LiteralPrefix() (prefix string, complete bool) {
	var b strings.Builder
	for _, nd := range p.nodes {
		switch {
		case nd.alt:
			return b.String(), false
		case nd.it.kind == itemSlash:
			b.WriteByte('/')
		case nd.it.kind == itemChar:
			if p.ignoreCase && nd.it.r <= unicode.MaxRune && unicode.SimpleFold(nd.it.r) != nd.it.r {
				return b.String(), false
			}
			b.WriteString(nd.it.lit)
		default:
			return b.String(), false
		}
	}
	return b.String(), true
}

// String returns the pattern exactly as given to Compile.
func (p *Pattern) String() string { return p.src }

// Glob returns the paths in fsys that match p, in lexical order, as a
// new slice the caller owns.
//
// It walks from the deepest directory named by the pattern's literal
// prefix, skips directories ruled out by CouldMatchUnder, and returns
// both files and directories. A pattern ending in '/' matches only
// directories, which are returned without the trailing slash. The root
// "." is never returned. Symbolic links are returned when their own
// path matches but are never followed, also not to directories; this
// differs from fs.Glob over os.DirFS, which follows them.
//
// A pattern that can never match a path of an fs.FS (one starting with
// '/', or with an empty, "." or ".." element) gives no matches and no
// error. Like fs.Glob, Glob ignores every error from fsys (a directory
// that cannot be read contributes no matches); the only errors it
// returns are Compile's, which all match ErrBadPattern. Use WalkDir to
// see file system errors.
func (p *Pattern) Glob(fsys fs.FS) ([]string, error) {
	prefix, _ := p.LiteralPrefix()
	root := "."
	if i := strings.LastIndexByte(prefix, '/'); i >= 0 {
		root = prefix[:i]
		if !fs.ValidPath(root) {
			return nil, nil
		}
	}
	var out []string
	fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return fs.SkipAll
			}
			return nil
		}
		if path == "." {
			return nil
		}
		if p.Match(path) || d.IsDir() && p.Match(path+"/") {
			out = append(out, path)
		}
		if d.IsDir() && !p.CouldMatchUnder(path) {
			return fs.SkipDir
		}
		return nil
	})
	sort.Strings(out)
	return out, nil
}

// WalkDir walks the tree of fsys rooted at root, as fs.WalkDir does
// (lexical order, symbolic links not followed), and calls fn for every
// path that matches p and for every error reading a directory that could
// contain a match. Paths given to fn and matched against p are full fsys
// paths including root ("src/a.go" for root "src"), as in fs.WalkDir.
// Directories that cannot contain a match are not read.
//
// fn may return fs.SkipDir (for a matched directory: do not enter it;
// for a file: skip the rest of its directory), fs.SkipAll (stop the walk
// and return nil), or another error, which stops the walk and is
// returned. There is no context argument: to cancel, return fs.SkipAll
// or an error from fn. If root cannot be read, fn is called once with
// that error, as in fs.WalkDir.
func (p *Pattern) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error {
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fn(path, d, err)
		}
		if p.Match(path) || d.IsDir() && p.Match(path+"/") {
			if err := fn(path, d, nil); err != nil {
				return err
			}
		}
		if d.IsDir() && !p.CouldMatchUnder(path) {
			return fs.SkipDir
		}
		return nil
	})
}

// Match reports whether name matches pattern under the default options.
// It compiles the pattern each time; compile once with Compile when
// matching many names. It returns Compile's errors.
//
// For patterns without '**', braces, "[!", POSIX classes, reversed
// ranges, and the bracket forms path.Match rejects ("[]a]", "[a-]"),
// Match agrees with path.Match, except that a bracket expression never matches '/' here
// (path.Match("[^a]", "/") is true).
func Match(pattern, name string) (bool, error) {
	p, err := Compile(pattern, nil)
	if err != nil {
		return false, err
	}
	return p.Match(name), nil
}

// Glob is Compile under the default options followed by Pattern.Glob.
func Glob(fsys fs.FS, pattern string) ([]string, error) {
	p, err := Compile(pattern, nil)
	if err != nil {
		return nil, err
	}
	return p.Glob(fsys)
}

// Expand returns the brace expansions of pattern, as a new slice, in
// the order bash produces them: left to right, so "a{b,c}d{e,f}" gives
// "abde", "abdf", "acde", "acdf". Duplicates are kept, and escapes,
// wildcards and bracket expressions are copied unchanged. A pattern
// without braces expands to itself.
//
// A Pattern with braces matches exactly the names that at least one of
// its expansions matches when compiled with NoBraces; this is the
// definition of brace matching, and Compile does not need to expand.
//
// Braces are as in bash: "{a,b}" is two alternatives, which may be empty
// ("x{,y}" gives "x" and "xy") and may nest. A brace pair without a
// comma at its own level ("{a}") stays literal, and so does a '}' with
// no '{' before it. Unlike bash, braces inside a bracket expression are
// literal ("[{]" is a class), and an unclosed '{' or '[' and a sequence
// expression ("{1..3}") are *SyntaxErrors. Compile and Expand reject
// exactly the same patterns.
//
// opt.NoBraces, opt.IgnoreCase and opt.ExplicitDot are ignored; the
// limits in opt apply (nil means defaults), with Compile's errors.
func Expand(pattern string, opt *Options) ([]string, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o.NoBraces = false
	nodes, err := parsePattern(pattern, &o)
	if err != nil {
		return nil, err
	}
	return expand(pattern, nodes), nil
}

// QuoteMeta returns s with a backslash before every character that has
// a meaning in a pattern ('*', '?', '[', ']', '{', '}', ',', '\'), so
// that the result, compiled with any Options, matches s itself (and,
// with IgnoreCase, its case variants). Use it to build a pattern from a
// literal file name. It is not suitable for gitignore lines; use
// QuoteIgnore.
func QuoteMeta(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '*', '?', '[', ']', '{', '}', ',', '\\':
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
