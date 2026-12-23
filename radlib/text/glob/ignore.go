package glob

import (
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
)

// Default limits for ignore files, which are untrusted input (a cloned
// repository, an unpacked archive). Each can be changed with the
// IgnoreOptions field of the same name, where zero means the default;
// there is no way to turn a limit off.
const (
	// DefaultMaxIgnoreFileSize is the largest ignore file accepted, in
	// bytes (1 MiB).
	DefaultMaxIgnoreFileSize = 1 << 20

	// DefaultMaxRules is the most rules one Ignore holds, over all its
	// files and lines (blank and comment lines are not rules).
	DefaultMaxRules = 65536

	// DefaultMaxTotalRuleBytes bounds the sum of the lengths of all
	// rules of one Ignore, in bytes (1 MiB). Together with the length of
	// a path it bounds the work of one Match; see Ignore.
	DefaultMaxTotalRuleBytes = 1 << 20

	// DefaultMaxIgnoreFiles is the most per-directory ignore files that
	// one LoadIgnore, AddFS or WalkDir call reads.
	DefaultMaxIgnoreFiles = 4096
)

// IgnoreOptions configures an Ignore. The zero value (or a nil
// *IgnoreOptions) gives case-sensitive matching, ignore files named
// ".gitignore", directories named ".git" skipped by the walkers, and
// the Default limits.
//
// A limit (a Max field) of zero means its default, a negative one no
// limit, for trusted ignore files only.
type IgnoreOptions struct {
	// IgnoreCase matches rules without regard to the case of ASCII
	// letters (A-Z and a-z); other letters must match exactly, because
	// rules and paths are compared as bytes (see Ignore). Folding
	// applies to literal letters, to ranges ("[a-c]" matches "B") and
	// to single letters in brackets ("[B]x" matches "bx" and "Bx").
	// The last is a deliberate difference from git, whose
	// case-insensitive mode (core.ignorecase, on by default for
	// repositories on macOS and Windows) does not fold single bracket
	// letters: git 2.43 matches "[B]x" against neither "bx" nor "Bx".
	// False means exact matching on every platform; nothing is guessed
	// from the operating system.
	IgnoreCase bool

	// FileName is the name of the per-directory ignore file that
	// LoadIgnore, AddFS and WalkDir read, such as ".gitignore". Empty
	// means ".gitignore". Changing the name does not change the rules:
	// files such as .dockerignore or .npmignore use different matching
	// rules and are not supported by giving their name here.
	FileName string

	// WalkGitDir makes WalkDir, LoadIgnore and AddFS enter directories
	// named ".git". False means they skip them, as git does (that
	// directory holds the repository's own data). Match and Check never
	// treat ".git" specially.
	WalkGitDir bool

	// MaxFileSize bounds each ignore file, in bytes. Zero means
	// DefaultMaxIgnoreFileSize.
	MaxFileSize int64

	// MaxRules bounds the total number of rules. Zero means
	// DefaultMaxRules.
	MaxRules int

	// MaxTotalRuleBytes bounds the sum of the rule lengths, in bytes.
	// Zero means DefaultMaxTotalRuleBytes.
	MaxTotalRuleBytes int

	// MaxFiles bounds the number of ignore files read by one
	// LoadIgnore, AddFS or WalkDir call. Zero means
	// DefaultMaxIgnoreFiles.
	MaxFiles int

	// MaxPatternLength bounds each rule, in bytes, after trailing
	// spaces are removed. Zero means DefaultMaxPatternLength.
	MaxPatternLength int
}

// Rule is one rule read from an ignore file: a line that is neither
// blank nor a comment.
type Rule struct {
	// Pattern is the line as written, with trailing unescaped spaces,
	// a trailing "\r" and a leading byte order mark removed. A leading
	// '!' and a trailing '/' are kept ("!build/"), so Pattern reads as
	// the line did.
	Pattern string

	// Source is the name given to AddFile, or the path of the ignore
	// file read by AddFS, LoadIgnore or WalkDir ("sub/.gitignore").
	// It is "" for AddLines.
	Source string

	// Line is the 1-based line number of the rule in Source, counting
	// blank and comment lines. For AddLines it counts the lines given,
	// from 1.
	Line int

	// Dir is the directory whose ignore file the rule belongs to, as a
	// slash path relative to the root; "" for the root.
	Dir string

	// Negate is true for a line starting with '!': a path it matches
	// is not ignored (re-included), unless a parent directory is.
	Negate bool

	// DirOnly is true for a line ending with '/': it matches only
	// directories (and so, through them, everything inside).
	DirOnly bool

	// Anchored is true when the line has a '/' at its start or in its
	// middle: it then matches paths relative to Dir only. Otherwise it
	// matches the last element of a path at any depth below Dir.
	Anchored bool
}

// Result explains the outcome of Check.
type Result struct {
	// Ignored reports whether the path is ignored.
	Ignored bool

	// Matched reports whether some rule matched the path or one of its
	// parent directories; when false, no rule applied and Rule is the
	// zero Rule. When true, Rule is the rule that decided: the
	// matching rule with the highest precedence. If Rule.Negate is
	// true and Ignored is false, that rule re-included a path that an
	// earlier rule ignored.
	Matched bool
	Rule    Rule

	// ExcludedDir is the outermost (topmost) parent directory of the
	// path that is itself ignored, or "" when there is none; git stops
	// descending there, so deeper rules are never read. When it is set, Ignored
	// is true whatever rules match the path itself, because a path
	// inside an ignored directory cannot be re-included; Rule is then
	// the rule that ignored ExcludedDir.
	ExcludedDir string
}

// Ignore decides which paths of a directory tree are ignored, following
// the rules of git's .gitignore files. Each directory may have an
// ignore file whose rules apply to paths below that directory.
//
// # Rule syntax
//
// Each line of an ignore file is one rule:
//
//   - A blank line, and a line starting with '#', is not a rule. Start a
//     rule with "\#" for a literal '#'.
//   - Trailing spaces are removed unless escaped with a backslash ("a\ "
//     keeps one space). In "a\\ " the backslashes are an escaped
//     backslash, so the space after them is removed. Leading spaces and
//     tabs anywhere are kept. A "\r" before the line end (Windows line
//     ends) and a UTF-8 byte order mark at the start of the file are
//     removed.
//   - A leading '!' negates: a path the rule matches is not ignored,
//     even if an earlier rule ignored it, except that nothing inside an
//     ignored directory can be re-included. Start a rule with "\!" for
//     a literal '!'.
//   - A trailing '/' makes the rule match directories only. It still
//     ignores everything inside them, because they are ignored.
//   - A '/' at the start or in the middle anchors the rule: it matches
//     paths relative to the ignore file's directory ("/build" and
//     "doc/frotz" match only there). A rule with no '/' other than a
//     trailing one matches the last element of a path at any depth
//     ("*.o" matches "x.o" and "a/b/x.o").
//   - '*', '?', '[...]' and '\' work as in Pattern, but on bytes (below),
//     and braces are ordinary characters.
//   - A run of two or more '*' that forms a whole path element is
//     special: a leading "**/" matches in every directory ("**/foo"
//     matches "foo" and "a/b/foo"); a trailing "/**" matches everything
//     inside ("abc/**" matches "abc/x" and "abc/x/y", but not "abc"); and
//     "/**/" matches zero or more directories ("a/**/b" matches "a/b"
//     and "a/x/y/b"). An escaped slash counts as a slash ("**\/x" is
//     "**/x"). Any other run of '*' is a single '*'.
//   - A rule that is malformed as a pattern (a '[' without ']', a
//     backslash at the end, an unknown class name) never matches. It is
//     kept, counts toward the limits, and is not an error.
//
// Rules and paths are compared as bytes, not characters, as git does:
// '?' and each bracket member match one byte, so "?a" does not match
// "éa" ("é" is two bytes in UTF-8). Pattern, by contrast, works on
// UTF-8 characters.
//
// # Precedence
//
// For a given path, the rules of the ignore files in its parent
// directories apply. A rule from a deeper directory beats a rule from a
// shallower one, and among the rules of one directory the last one
// added wins. Rules added with dir "" are root rules. Git also reads two
// more files of root rules with lower precedence than the root
// .gitignore: a per-user file (by default ~/.config/git/ignore) and the
// repository's .git/info/exclude. To reproduce that, read those files
// yourself and give them to AddFile with dir "" (per-user file first),
// then call AddFS for the tree.
//
// # Cost
//
// Each rule tried costs O(m*n) time, where m is at most four times the
// rule's length plus two and n is the length of the path's last element (rules
// without '/') or of the path below the rule's directory (anchored
// rules). Match tries rules from the highest precedence down until one
// matches, for the path and each parent directory, so one Match costs
// at most (depth+1) * (4*MaxTotalRuleBytes + 2*MaxRules) * n automaton
// steps, where depth is the number of '/' in the path. Common rules
// ("*.o", "/build/", "node_modules") use fast paths that cost O(n). The
// walkers check each entry once, since its parent is known not to be
// ignored.
//
// # Zero value, nil and concurrency
//
// The zero Ignore holds no rules, ignores nothing, uses the default
// options, and is ready for AddFile, AddLines and AddFS. NewIgnore and
// LoadIgnore give options. Match, Check and Rules may be called on a
// nil *Ignore, which ignores nothing; WalkDir on a nil *Ignore starts
// with no rules and default options. The Add methods panic on a nil
// *Ignore.
//
// The Add methods must not run concurrently with each other or with any
// other method. After the last Add, Match, Check, Rules and WalkDir are
// safe for concurrent use by any number of goroutines.
type Ignore struct {
	opt        IgnoreOptions
	byDir      map[string][]*irule // rules by Dir, in the order added
	dirs       []string            // the keys of byDir, in the order first added
	nrules     int
	totalBytes int
}

// NewIgnore returns an empty Ignore (which ignores nothing) with the
// given options; nil means the defaults. It does not retain opt.
func NewIgnore(opt *IgnoreOptions) *Ignore {
	ig := &Ignore{}
	if opt != nil {
		ig.opt = *opt
	}
	return ig
}

// LoadIgnore is NewIgnore(opt) followed by AddFS(fsys): it returns the
// rules of every ignore file in fsys. On error it returns nil and the
// error from AddFS.
func LoadIgnore(fsys fs.FS, opt *IgnoreOptions) (*Ignore, error) {
	ig := NewIgnore(opt)
	if err := ig.AddFS(fsys); err != nil {
		return nil, err
	}
	return ig, nil
}

// AddFS reads the ignore file (IgnoreOptions.FileName) of every
// directory of fsys that is not itself ignored, starting at the root
// ".", and adds their rules after any already present. Each rule's Dir
// is the directory of its file, so a deeper file's rules take
// precedence as described under Precedence. Directories that are
// ignored are not entered, as git does not look inside them.
//
// An ignore file is read only if the directory listing shows a regular
// file: a symbolic link (git does not follow them for ignore files), a
// directory, a named pipe or a device of that name is skipped, and a
// file that is not regular when opened is skipped too. If fsys has a
// method Lstat(name string) (fs.FileInfo, error), it is used to check
// before opening. At most MaxFileSize+1 bytes are read from a file.
//
// Errors: an error wrapping ErrTooLarge when a file is longer than
// MaxFileSize, a rule is longer than MaxPatternLength, or MaxRules,
// MaxTotalRuleBytes or MaxFiles would be exceeded; otherwise the first
// error from fsys (wrapped with the path) other than a missing ignore
// file. On error, ig keeps the rules added before the call and none of
// this call's.
func (ig *Ignore) AddFS(fsys fs.FS) error {
	st := ig.clone()
	files := 0
	if err := st.addTree(fsys, ".", &files); err != nil {
		return err
	}
	*ig = *st
	return nil
}

// AddFile parses data as the contents of the ignore file in directory dir
// and adds its rules after those already present. Dir is a slash path
// relative to the root, "" or "." for the root. Source names the file
// in each Rule (for example "sub/.gitignore" or "~/.config/git/ignore");
// it is only recorded. AddFile does not retain data.
//
// Errors: an error wrapping ErrTooLarge when data is longer than
// MaxFileSize, a rule is longer than MaxPatternLength, or the rules
// would exceed MaxRules or MaxTotalRuleBytes; an error wrapping
// fs.ErrInvalid when dir is not a valid fs.FS path (fs.ValidPath) and
// not "". Rule syntax is never an error. On error no rules are added.
func (ig *Ignore) AddFile(dir, source string, data []byte) error {
	if dir == "." {
		dir = ""
	}
	if dir != "" && !fs.ValidPath(dir) {
		return fmt.Errorf("glob: ignore directory %q: %w", dir, fs.ErrInvalid)
	}
	if max := ig.limit().maxFileSize; int64(len(data)) > max {
		return &limitError{msg: source + ": ignore file larger than " + strconv.FormatInt(max, 10) + " bytes"}
	}
	rules, n, err := ig.parseRules(dir, source, data)
	if err != nil {
		return err
	}
	if ig.byDir == nil {
		ig.byDir = make(map[string][]*irule)
	}
	if _, ok := ig.byDir[dir]; !ok && len(rules) > 0 {
		ig.dirs = append(ig.dirs, dir)
	}
	if len(rules) > 0 {
		ig.byDir[dir] = append(ig.byDir[dir], rules...)
	}
	ig.nrules += len(rules)
	ig.totalBytes += n
	return nil
}

// AddLines adds rules to directory dir as AddFile would add a file made
// of the given lines joined with "\n"; a string containing "\n" thus
// gives several lines. Rule.Source is "" and Rule.Line counts the
// resulting lines from 1. It returns AddFile's errors.
func (ig *Ignore) AddLines(dir string, lines ...string) error {
	return ig.AddFile(dir, "", []byte(strings.Join(lines, "\n")))
}

// Match reports whether path is ignored.
//
// Path is a slash-separated path relative to the root, in the form
// fs.FS uses ("a/b.txt", not "./a/b.txt" or "/a/b.txt"). IsDir says
// whether path names a directory; rules ending in '/' need it. Pass
// false for a symbolic link, even one that points to a directory, as
// git does (fs.DirEntry.IsDir already reports false for links).
//
// Every parent directory of path is checked too, so a path inside an
// ignored directory is ignored. "." and paths that are not valid fs.FS
// paths are never ignored. See Ignore for cost.
func (ig *Ignore) Match(path string, isDir bool) bool {
	return ig.Check(path, isDir).Ignored
}

// Check is Match with an explanation: which rule decided, and whether a
// parent directory was the reason. Check(p, d).Ignored equals
// Match(p, d).
func (ig *Ignore) Check(path string, isDir bool) Result {
	if ig == nil || len(ig.byDir) == 0 || path == "." || !fs.ValidPath(path) {
		return Result{}
	}
	for i := 0; i < len(path); i++ {
		if path[i] != '/' {
			continue
		}
		if r := ig.decide(path[:i], true); r != nil && !r.Negate {
			return Result{Ignored: true, Matched: true, Rule: r.Rule, ExcludedDir: path[:i]}
		}
	}
	r := ig.decide(path, isDir)
	if r == nil {
		return Result{}
	}
	return Result{Ignored: !r.Negate, Matched: true, Rule: r.Rule}
}

// Rules returns a new slice with all rules in precedence order, lowest
// first (shallower directories first; within a directory, in the order
// added). A nil or empty Ignore returns nil.
func (ig *Ignore) Rules() []Rule {
	if ig == nil || ig.nrules == 0 {
		return nil
	}
	dirs := slices.Clone(ig.dirs)
	slices.SortStableFunc(dirs, func(a, b string) int { return depth(a) - depth(b) })
	out := make([]Rule, 0, ig.nrules)
	for _, d := range dirs {
		for _, r := range ig.byDir[d] {
			out = append(out, r.Rule)
		}
	}
	return out
}

// WalkDir walks the tree of fsys rooted at root as fs.WalkDir does
// (lexical order, symbolic links not followed, paths given to fn
// include root), but does not call fn for ignored paths and does not
// enter ignored directories. Directories named ".git" are skipped unless
// WalkGitDir is set.
//
// Before visiting a directory's entries, WalkDir reads that directory's
// ignore file, under the same rules as AddFS; before starting, it reads
// the ignore files of root's parent directories, so the rules in effect
// are the same as after AddFS on the whole tree. If root is itself
// ignored (for example because a parent directory is), fn is never
// called and WalkDir returns nil. The rules read apply to this walk
// only: ig is not changed.
//
// If an ignore file cannot be read, or is over a limit, fn is called
// with the directory's path and an error (wrapping ErrTooLarge for a
// limit), and the directory's entries are not visited whatever fn
// returns: without its rules, WalkDir cannot tell what is ignored
// inside it. Returning nil from fn continues with the next entry;
// fs.SkipAll stops the walk and WalkDir returns nil; any other error
// stops the walk and is returned. There is no context argument; return
// fs.SkipAll or an error from fn to cancel.
func (ig *Ignore) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error {
	return ig.walk(fsys, root, fn)
}

// QuoteIgnore returns an ignore-file line that matches the path p exactly,
// unless p has a line break (see below). p is relative to the ignore
// file's directory and slash-separated. If isDir is true, the line
// matches only when p is a directory. The line is anchored with
// a leading '/', has '*', '?', '[', '\' escaped and trailing spaces
// escaped, and ends in '/' when isDir is true. A leading '#' or '!'
// needs no escape after the anchoring '/'. Note that a line matching a
// directory ignores everything inside it too.
//
// An ignore file has no escape for a line break, so each '\n' and '\r'
// in p is written as '?' (any one character but '/'): the result stays a
// single rule that matches p, and also the few names that have another
// character in those places. Without this, "notes\nsrc" would give the
// rules "/notes" and an unanchored "src".
func QuoteIgnore(p string, isDir bool) string {
	end := len(p)
	for end > 0 && p[end-1] == ' ' {
		end--
	}
	var b strings.Builder
	b.WriteByte('/')
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\n' || c == '\r':
			b.WriteByte('?')
			continue
		case c == '*' || c == '?' || c == '[' || c == '\\' || c == ' ' && i >= end:
			b.WriteByte('\\')
		}
		b.WriteByte(p[i])
	}
	if isDir {
		b.WriteByte('/')
	}
	return b.String()
}
